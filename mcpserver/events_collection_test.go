package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/orq-ai/bartolo/cli"
)

// fakeList is a list operation that returns its newest items first.
type fakeList struct {
	// items are newest first.
	items []map[string]any
	// wrap names the envelope key, or "" to answer with a bare array.
	wrap string
	err  error
	// params are the optional parameters of the last call.
	params map[string]any
	// arg is the last "project" path argument.
	arg   string
	calls int
}

func (f *fakeList) call(req *APIRequest) (any, error) {
	f.calls++
	f.params = cli.RequestParams(req.Params)
	f.arg = req.Arg("path", "project")
	if f.err != nil {
		return nil, f.err
	}
	page := f.items
	if limit := req.Params.GetInt("limit"); limit > 0 && len(page) > limit {
		page = page[:limit]
	}
	items := make([]any, len(page))
	for i, item := range page {
		items[i] = item
	}
	if f.wrap == "" {
		return items, nil
	}
	return map[string]any{f.wrap: items, "has_more": false}, nil
}

// add puts new items on top, the last one given ending up newest.
func (f *fakeList) add(ids ...string) {
	for _, id := range ids {
		f.items = append([]map[string]any{{"id": id}}, f.items...)
	}
}

func (f *fakeList) remove(id string) {
	kept := f.items[:0]
	for _, item := range f.items {
		if item["id"] != id {
			kept = append(kept, item)
		}
	}
	f.items = kept
}

func collectionEvent(list *fakeList, source EventCollection) EventDef {
	return CollectionEvent(EventDef{Name: "run.created", Description: "Fires when a run is created."}, source, list.call)
}

// pollOnce polls an event type and fails the test on an error.
func pollOnce(t *testing.T, def EventDef, poll EventPoll) *EventBatch {
	t.Helper()
	if poll.Name == "" {
		poll.Name = def.Name
	}
	if poll.Arguments == nil {
		poll.Arguments = map[string]any{}
	}
	if poll.MaxEvents == 0 {
		poll.MaxEvents = defaultMaxEvents
	}
	batch, err := def.Poll(context.Background(), &poll)
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if batch.Cursor == "" {
		t.Fatalf("poll returned no cursor: %+v", batch)
	}
	return batch
}

func eventIDs(batch *EventBatch) string {
	ids := make([]string, len(batch.Events))
	for i, e := range batch.Events {
		ids[i] = e.ID
	}
	return strings.Join(ids, ",")
}

func TestCollectionStartsFromNowAndReportsNewItems(t *testing.T) {
	list := &fakeList{wrap: "data"}
	list.add("r1", "r2")
	def := collectionEvent(list, EventCollection{Interval: 45 * time.Second})

	start := pollOnce(t, def, EventPoll{})
	if len(start.Events) != 0 || start.Truncated || start.NextPoll != 45*time.Second {
		t.Fatalf("first poll = %+v, want no events, no gap and the configured interval", start)
	}

	// Nothing happened: nothing reported, and the position still advances.
	quiet := pollOnce(t, def, EventPoll{Cursor: start.Cursor})
	if len(quiet.Events) != 0 || quiet.Truncated {
		t.Fatalf("quiet poll = %+v", quiet)
	}

	list.add("r3", "r4")
	batch := pollOnce(t, def, EventPoll{Cursor: quiet.Cursor})
	if got := eventIDs(batch); got != "r3,r4" {
		t.Errorf("events = %s, want r3,r4 oldest first", got)
	}
	if batch.Truncated || batch.HasMore {
		t.Errorf("batch = %+v, want no gap and nothing more", batch)
	}
	if again := pollOnce(t, def, EventPoll{Cursor: batch.Cursor}); len(again.Events) != 0 {
		t.Errorf("the same items were reported twice: %s", eventIDs(again))
	}
	// A client that crashed before saving the new cursor polls with the old
	// one and gets the same events, with the same IDs to drop them by.
	if replay := pollOnce(t, def, EventPoll{Cursor: quiet.Cursor}); eventIDs(replay) != "r3,r4" {
		t.Errorf("replay from the old cursor = %s, want r3,r4", eventIDs(replay))
	}
}

func TestCollectionStartsFromAnEmptyList(t *testing.T) {
	list := &fakeList{}
	def := collectionEvent(list, EventCollection{})
	start := pollOnce(t, def, EventPoll{})
	list.add("r1")
	if batch := pollOnce(t, def, EventPoll{Cursor: start.Cursor}); eventIDs(batch) != "r1" || batch.Truncated {
		t.Errorf("batch = %+v, want r1 and no gap", batch)
	}
}

// Deleting the newest item must not replay the ones below it, and deleting
// every remembered item must not report old items as new.
func TestCollectionSurvivesDeletedItems(t *testing.T) {
	list := &fakeList{}
	list.add("r1", "r2", "r3")
	def := collectionEvent(list, EventCollection{})
	start := pollOnce(t, def, EventPoll{})

	list.remove("r3")
	list.add("r4")
	batch := pollOnce(t, def, EventPoll{Cursor: start.Cursor})
	if got := eventIDs(batch); got != "r4" || batch.Truncated {
		t.Errorf("after deleting the newest item: events = %s, truncated = %t; want r4 and no gap", got, batch.Truncated)
	}

	// With no timestamps there is no way to order a page that shares no item
	// with the cursor: report a gap, send nothing, and start from the head.
	list.items = nil
	list.add("x1", "x2")
	reset := pollOnce(t, def, EventPoll{Cursor: batch.Cursor})
	if len(reset.Events) != 0 || !reset.Truncated {
		t.Fatalf("after losing the position: %+v, want no events and a gap", reset)
	}
	list.add("x3")
	if next := pollOnce(t, def, EventPoll{Cursor: reset.Cursor}); eventIDs(next) != "x3" || next.Truncated {
		t.Errorf("after the reset: %+v, want x3", next)
	}
}

func timedItem(id string, at time.Time) map[string]any {
	return map[string]any{"id": id, "created_at": at.Format(time.RFC3339), "noise": strings.Repeat("n", 8)}
}

func TestCollectionUsesTimestampsWhenThePositionIsLost(t *testing.T) {
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	list := &fakeList{wrap: "items", items: []map[string]any{timedItem("r2", base.Add(2*time.Minute)), timedItem("r1", base.Add(time.Minute))}}
	def := collectionEvent(list, EventCollection{Timestamp: "created_at", LimitFlag: "limit", PageSize: 3, Fields: []string{"id", "created_at"}})
	start := pollOnce(t, def, EventPoll{})
	if list.params["limit"] != 3 {
		t.Errorf("params = %v, want the page size sent as limit", list.params)
	}

	// Both remembered items are deleted and one new one arrives: the new one
	// is newer than the cursor's time, so it is reported, with no gap because
	// the page is not full.
	list.items = []map[string]any{timedItem("r3", base.Add(3*time.Minute))}
	batch := pollOnce(t, def, EventPoll{Cursor: start.Cursor})
	if eventIDs(batch) != "r3" || batch.Truncated {
		t.Fatalf("batch = %+v, want r3 and no gap", batch)
	}
	event := batch.Events[0]
	if !event.Timestamp.Equal(base.Add(3 * time.Minute)) {
		t.Errorf("timestamp = %v, want the item's created_at", event.Timestamp)
	}
	if data, _ := json.Marshal(event.Data); string(data) != `{"created_at":"2026-12-30T12:03:00Z","id":"r3"}` {
		t.Errorf("payload = %s, want only the projected fields", data)
	}

	// A burst larger than the page: the whole page is new and none of it is
	// remembered, so more may have been missed.
	list.items = []map[string]any{
		timedItem("r9", base.Add(9*time.Minute)), timedItem("r8", base.Add(8*time.Minute)),
		timedItem("r7", base.Add(7*time.Minute)), timedItem("r6", base.Add(6*time.Minute)),
	}
	burst := pollOnce(t, def, EventPoll{Cursor: batch.Cursor})
	if eventIDs(burst) != "r7,r8,r9" || !burst.Truncated {
		t.Errorf("burst = %s, truncated %t; want the page r7,r8,r9 and a gap", eventIDs(burst), burst.Truncated)
	}
}

func TestCollectionOrdersAPageByTime(t *testing.T) {
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	list := &fakeList{items: []map[string]any{timedItem("r1", base)}}
	def := collectionEvent(list, EventCollection{Timestamp: "created_at"})
	start := pollOnce(t, def, EventPoll{})
	// The API answers oldest first.
	list.items = []map[string]any{timedItem("r1", base), timedItem("r2", base.Add(time.Minute)), timedItem("r3", base.Add(2*time.Minute))}
	if batch := pollOnce(t, def, EventPoll{Cursor: start.Cursor}); eventIDs(batch) != "r2,r3" {
		t.Errorf("events = %s, want r2,r3", eventIDs(batch))
	}
}

func TestCollectionDrainsABacklogInBatches(t *testing.T) {
	list := &fakeList{}
	list.add("r0")
	def := collectionEvent(list, EventCollection{})
	cursor := pollOnce(t, def, EventPoll{}).Cursor
	list.add("r1", "r2", "r3", "r4", "r5")

	var got []string
	for i := 0; ; i++ {
		batch := pollOnce(t, def, EventPoll{Cursor: cursor, MaxEvents: 2})
		got = append(got, eventIDs(batch))
		cursor = batch.Cursor
		if !batch.HasMore {
			break
		}
		if i > 5 {
			t.Fatal("the backlog never drained")
		}
	}
	if joined := strings.Join(got, " | "); joined != "r1,r2 | r3,r4 | r5" {
		t.Errorf("batches = %s, want r1,r2 | r3,r4 | r5", joined)
	}
	if after := pollOnce(t, def, EventPoll{Cursor: cursor}); len(after.Events) != 0 {
		t.Errorf("events after draining: %s", eventIDs(after))
	}
}

func TestCollectionHonorsMaxAge(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	list := &fakeList{items: []map[string]any{timedItem("r0", now.Add(-2*time.Hour))}}
	def := collectionEvent(list, EventCollection{Timestamp: "created_at"})
	start := pollOnce(t, def, EventPoll{})

	list.items = append([]map[string]any{timedItem("fresh", now.Add(-time.Minute)), timedItem("stale", now.Add(-time.Hour))}, list.items...)
	// The engine reads the clock through the collection; pin it.
	pinned := CollectionEvent(EventDef{Name: "run.created", Description: "d"}, EventCollection{Timestamp: "created_at"}, list.call)
	pinned.Poll = (&collection{name: "run.created", source: EventCollection{Timestamp: "created_at", ID: []string{"id"}, PageSize: defaultCollectionPage}, call: list.call, now: func() time.Time { return now }}).poll

	bounded := pollOnce(t, pinned, EventPoll{Cursor: start.Cursor, MaxAge: 5 * time.Minute})
	if eventIDs(bounded) != "fresh" || !bounded.Truncated {
		t.Errorf("bounded = %s, truncated %t; want fresh and a gap for the skipped item", eventIDs(bounded), bounded.Truncated)
	}
	if all := pollOnce(t, pinned, EventPoll{Cursor: start.Cursor}); eventIDs(all) != "stale,fresh" || all.Truncated {
		t.Errorf("unbounded = %s, truncated %t; want stale,fresh", eventIDs(all), all.Truncated)
	}
}

// A cursor belongs to one subscription. Sent with other arguments it cannot
// be used, which the client learns as a gap; a cursor that was never issued
// is a client error.
func TestCollectionCursorScope(t *testing.T) {
	list := &fakeList{}
	list.add("r1")
	def := collectionEvent(list, EventCollection{Routes: []ArgRoute{{Prop: "project", WireName: "project", In: "path", Required: true}, {Prop: "status", WireName: "status", In: "query", Flag: "status"}}})

	start := pollOnce(t, def, EventPoll{Arguments: map[string]any{"project": "p1", "status": "done"}})
	if list.arg != "p1" || list.params["status"] != "done" {
		t.Errorf("the list was called with project %q and params %v; want the routed arguments", list.arg, list.params)
	}
	list.add("r2")
	other := pollOnce(t, def, EventPoll{Arguments: map[string]any{"project": "p2"}, Cursor: start.Cursor})
	if len(other.Events) != 0 || !other.Truncated {
		t.Errorf("a cursor from another subscription: %+v, want a gap and no events", other)
	}
	same := pollOnce(t, def, EventPoll{Arguments: map[string]any{"status": "done", "project": "p1"}, Cursor: start.Cursor})
	if eventIDs(same) != "r2" {
		t.Errorf("the same arguments in another order: %s, want r2", eventIDs(same))
	}

	for _, cursor := range []string{"not-a-cursor", "e30", "!!!"} {
		_, err := def.Poll(context.Background(), &EventPoll{Name: def.Name, Arguments: map[string]any{"project": "p1"}, Cursor: cursor, MaxEvents: 10})
		var refused *EventError
		if !asEventError(err, &refused) || refused.Code != EventInvalidParams {
			t.Errorf("cursor %q: error = %v, want InvalidParams", cursor, err)
		}
	}
}

func asEventError(err error, target **EventError) bool {
	refused, ok := err.(*EventError)
	if ok {
		*target = refused
	}
	return ok
}

func TestCollectionBacksOffWhenRateLimited(t *testing.T) {
	list := &fakeList{}
	list.add("r1")
	def := collectionEvent(list, EventCollection{Interval: time.Minute})
	start := pollOnce(t, def, EventPoll{})

	list.err = &cli.HTTPError{StatusCode: http.StatusTooManyRequests, Headers: http.Header{"Retry-After": {"120"}}}
	limited := pollOnce(t, def, EventPoll{Cursor: start.Cursor})
	if limited.Cursor != start.Cursor || len(limited.Events) != 0 || limited.NextPoll != 2*time.Minute {
		t.Errorf("rate limited = %+v, want the same cursor and the Retry-After wait", limited)
	}
	list.err = &cli.HTTPError{StatusCode: http.StatusTooManyRequests}
	if limited := pollOnce(t, def, EventPoll{Cursor: start.Cursor}); limited.NextPoll != 2*time.Minute {
		t.Errorf("without Retry-After: next poll %v, want twice the interval", limited.NextPoll)
	}
	// With no cursor there is no position to hand back; the error is the
	// server's to map.
	if _, err := def.Poll(context.Background(), &EventPoll{Name: def.Name, Arguments: map[string]any{}, MaxEvents: 10}); err != list.err {
		t.Errorf("rate limited with no cursor: err = %v, want the API error", err)
	}
	list.err = &cli.HTTPError{StatusCode: http.StatusForbidden}
	if _, err := def.Poll(context.Background(), &EventPoll{Name: def.Name, Arguments: map[string]any{}, Cursor: start.Cursor, MaxEvents: 10}); err != list.err {
		t.Errorf("forbidden: err = %v, want the API error", err)
	}
}

func TestCollectionReadsItemsAndIdentity(t *testing.T) {
	respond := func(response any) func(*APIRequest) (any, error) {
		return func(*APIRequest) (any, error) { return response, nil }
	}
	ids := func(t *testing.T, source EventCollection, before, after any) string {
		t.Helper()
		response := before
		def := CollectionEvent(EventDef{Name: "e", Description: "d"}, source, func(req *APIRequest) (any, error) { return respond(response)(req) })
		start := pollOnce(t, def, EventPoll{})
		response = after
		return eventIDs(pollOnce(t, def, EventPoll{Cursor: start.Cursor}))
	}
	item := func(id any, version int) map[string]any {
		return map[string]any{"id": id, "meta": map[string]any{"version": version}}
	}

	if got := ids(t, EventCollection{Items: "page.rows"},
		map[string]any{"page": map[string]any{"rows": []any{item("a", 1)}}},
		map[string]any{"page": map[string]any{"rows": []any{item("b", 1), item("a", 1)}}}); got != "b" {
		t.Errorf("items at a dotted path: %s, want b", got)
	}
	if got := ids(t, EventCollection{},
		map[string]any{"runs": []any{item("a", 1)}, "total": 1},
		map[string]any{"runs": []any{item("b", 1), item("a", 1)}, "total": 2}); got != "b" {
		t.Errorf("the only array of the response: %s, want b", got)
	}
	// A composite ID fires again when the item changes.
	if got := ids(t, EventCollection{ID: []string{"id", "meta.version"}},
		[]any{item("a", 1)},
		[]any{item("a", 2), item("a", 1)}); got != "a:2" {
		t.Errorf("composite id: %s, want a:2", got)
	}
	// A numeric ID keeps every digit.
	big := json.Number("9007199254740993")
	if got := ids(t, EventCollection{}, []any{}, []any{map[string]any{"id": big}}); got != "9007199254740993" {
		t.Errorf("numeric id: %s, want 9007199254740993", got)
	}
	// Items with no ID are identified by their content.
	if got := ids(t, EventCollection{}, []any{}, []any{map[string]any{"name": "x"}}); !strings.HasPrefix(got, "sha256:") {
		t.Errorf("item without id: %s, want a content hash", got)
	}
	// A list of scalars becomes objects, as a payload must be.
	def := CollectionEvent(EventDef{Name: "e", Description: "d"}, EventCollection{}, respond([]any{"alpha"}))
	start := pollOnce(t, CollectionEvent(EventDef{Name: "e", Description: "d"}, EventCollection{}, respond([]any{})), EventPoll{})
	batch := pollOnce(t, def, EventPoll{Cursor: start.Cursor})
	if data, _ := json.Marshal(batch.Events[0].Data); string(data) != `{"value":"alpha"}` {
		t.Errorf("scalar payload = %s", data)
	}

	ambiguous := CollectionEvent(EventDef{Name: "e", Description: "d"}, EventCollection{}, respond(map[string]any{"a": []any{}, "b": []any{}}))
	if _, err := ambiguous.Poll(context.Background(), &EventPoll{Arguments: map[string]any{}, MaxEvents: 1}); err == nil {
		t.Error("a response with two arrays and no items setting: no error")
	}
}

func TestParseEventTime(t *testing.T) {
	want := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, value := range []any{"2026-12-30T12:00:00Z", "2026-12-30T13:00:00+01:00", "2026-12-30T12:00:00", "2026-12-30 12:00:00", json.Number("1798632000"), json.Number("1798632000000")} {
		if got := parseEventTime(value); !got.Equal(want) {
			t.Errorf("parseEventTime(%v) = %v, want %v", value, got, want)
		}
	}
	for _, value := range []any{"yesterday", nil, true, json.Number("-5"), fmt.Sprint()} {
		if got := parseEventTime(value); !got.IsZero() {
			t.Errorf("parseEventTime(%v) = %v, want the zero time", value, got)
		}
	}
}

// The fixed parameters put the newest items first on every poll, whatever
// the arguments say.
func TestCollectionSendsFixedParams(t *testing.T) {
	list := &fakeList{}
	def := collectionEvent(list, EventCollection{Params: map[string]any{"sort": "created_at", "order": "desc"}})
	pollOnce(t, def, EventPoll{})
	if list.params["sort"] != "created_at" || list.params["order"] != "desc" {
		t.Errorf("params = %v, want the fixed sort and order", list.params)
	}
}

// End to end over HTTP: a collection event type polled through events/poll.
func TestCollectionEventOverHTTP(t *testing.T) {
	list := &fakeList{wrap: "data"}
	list.add("r1")
	srv := eventServerFor(t, serverInfo{events: []EventDef{collectionEvent(list, EventCollection{})}}, httpServeOptions{})

	first := eventRPC(t, srv.URL, "events/poll", pollParams("run.created", ""), "run.created", nil)
	cursor, _ := first.result["cursor"].(string)
	if first.err != nil || cursor == "" {
		t.Fatalf("first poll: %v, result %v", first.err, first.result)
	}
	list.add("r2")
	second := eventRPC(t, srv.URL, "events/poll", pollParams("run.created", fmt.Sprintf(`"cursor":%q`, cursor)), "run.created", nil)
	events, _ := second.result["events"].([]any)
	if len(events) != 1 || events[0].(map[string]any)["eventId"] != "r2" {
		t.Fatalf("second poll = %v, want r2", second.result)
	}
	if bad := eventRPC(t, srv.URL, "events/poll", pollParams("run.created", `"cursor":"garbage"`), "run.created", nil); bad.code() != -32602 {
		t.Errorf("a garbage cursor: error = %v, want -32602", bad.err)
	}
	list.err = &cli.HTTPError{StatusCode: http.StatusForbidden}
	if refused := eventRPC(t, srv.URL, "events/poll", pollParams("run.created", fmt.Sprintf(`"cursor":%q`, cursor)), "run.created", nil); refused.code() != EventForbidden {
		t.Errorf("an API 403: error = %v, want Forbidden", refused.err)
	}
}
