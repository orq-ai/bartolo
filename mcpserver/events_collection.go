package mcpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/orq-ai/bartolo/cli"
)

// EventCollection describes a list operation an event type watches: every
// item that appears in the list is one event.
//
// The operation must return its newest items first, by default or through
// Params. Each poll reads one page and reports the items above the ones the
// previous poll saw. The position lives in the cursor the client sends back,
// so the server keeps nothing between polls.
type EventCollection struct {
	// Routes send the subscription arguments to the operation's parameters,
	// as on a tool.
	Routes []ArgRoute
	// Params are fixed optional parameters sent with every poll, keyed by CLI
	// flag name: typically the sort order that puts the newest items first.
	Params map[string]any
	// LimitFlag is the flag name of the operation's page-size parameter. When
	// set, each poll asks for PageSize items, and a full page of unseen items
	// is reported as a possible gap.
	LimitFlag string
	// PageSize is the page size requested through LimitFlag. Default 50.
	PageSize int
	// Items is the dotted path to the array of items in the response. Empty
	// means the response itself when it is an array, else its conventional
	// collection key (items, data, results, ...) or its only array.
	Items string
	// ID is the dotted paths, inside an item, that together identify one
	// event. Default "id". Add a version or an update time to fire again when
	// an item changes.
	ID []string
	// Timestamp is the dotted path, inside an item, to when it happened: an
	// RFC 3339 string or a Unix time in seconds or milliseconds. Optional,
	// but with it a poll survives the deletion of every item it last saw, and
	// maxAgeMs is honored.
	Timestamp string
	// Fields keeps only these top-level fields of an item in the payload.
	// Empty keeps the whole item.
	Fields []string
	// Interval is how often clients are told to poll. Zero means the server
	// default.
	Interval time.Duration
}

const (
	defaultCollectionPage = 50
	// collectionMarkers is how many of the newest item IDs a cursor
	// remembers. More than one, so deleting the newest item does not lose the
	// position.
	collectionMarkers = 25
	collectionCursorV = 1
	// maxCollectionBackoff caps the wait asked of a client when the API rate
	// limits.
	maxCollectionBackoff = 15 * time.Minute
)

// CollectionEvent completes a generated event type with a Poll that watches a
// list operation. call invokes the operation's generated client func.
func CollectionEvent(def EventDef, source EventCollection, call func(*APIRequest) (any, error)) EventDef {
	c := &collection{name: def.Name, source: source, call: call, now: time.Now}
	if len(c.source.ID) == 0 {
		c.source.ID = []string{"id"}
	}
	if c.source.PageSize <= 0 {
		c.source.PageSize = defaultCollectionPage
	}
	def.Poll = c.poll
	return def
}

type collection struct {
	name   string
	source EventCollection
	call   func(*APIRequest) (any, error)
	now    func() time.Time
}

// collectionCursor is the position of one subscription in a collection. It
// is opaque to clients and carries nothing secret: the API's own
// authorization decides what a poll may read, whatever the cursor says.
type collectionCursor struct {
	V int `json:"v"`
	// Scope ties the cursor to the event type and arguments it was issued
	// for.
	Scope string `json:"s"`
	// Seen are short hashes of the newest item IDs at the last poll, newest
	// first.
	Seen []string `json:"i,omitempty"`
	// At is the time of the newest item at the last poll, in Unix
	// milliseconds, when the collection has timestamps.
	At int64 `json:"t,omitempty"`
}

// entry is one item of a page.
type entry struct {
	id   string
	mark string
	at   time.Time
	data any
}

func (c *collection) poll(ctx context.Context, poll *EventPoll) (*EventBatch, error) {
	scope := collectionScope(c.name, poll.Arguments)
	var last *collectionCursor
	if poll.Cursor != "" {
		decoded, err := decodeCollectionCursor(poll.Cursor)
		if err != nil {
			return nil, &EventError{Code: EventInvalidParams, Message: "unrecognized cursor: send back the cursor of the last poll unchanged, or none to start from now"}
		}
		last = decoded
	}

	entries, err := c.fetch(ctx, poll.Arguments)
	if err != nil {
		if batch := c.backoff(poll, err); batch != nil {
			return batch, nil
		}
		return nil, err
	}
	batch := &EventBatch{NextPoll: c.source.Interval}

	// Starting from now, or from a cursor issued for another subscription or
	// by another version of this server: the current head is the position.
	if last == nil || last.V != collectionCursorV || last.Scope != scope {
		batch.Cursor = encodeCollectionCursor(scope, entries, nil)
		batch.Truncated = last != nil
		return batch, nil
	}

	fresh, gap, positioned := c.unseen(entries, last)
	if !positioned {
		// Every item the last poll saw is gone and nothing orders the page
		// against them, so the new items cannot be told from the old.
		batch.Cursor = encodeCollectionCursor(scope, entries, nil)
		batch.Truncated = true
		return batch, nil
	}
	batch.Truncated = gap

	// Deliver oldest first.
	slices.Reverse(fresh)
	if poll.MaxAge > 0 && c.source.Timestamp != "" {
		floor := c.now().Add(-poll.MaxAge)
		kept := fresh[:0]
		for _, e := range fresh {
			if !e.at.IsZero() && e.at.Before(floor) {
				batch.Truncated = true
				continue
			}
			kept = append(kept, e)
		}
		fresh = kept
	}

	if len(fresh) > poll.MaxEvents {
		// A partial batch: the cursor sits just after the last event sent, so
		// the next poll continues from there.
		fresh = fresh[:poll.MaxEvents]
		batch.HasMore = true
		delivered := slices.Clone(fresh)
		slices.Reverse(delivered)
		batch.Cursor = encodeCollectionCursor(scope, delivered, last)
	} else {
		batch.Cursor = encodeCollectionCursor(scope, entries, last)
	}
	for _, e := range fresh {
		batch.Events = append(batch.Events, Event{ID: e.id, Timestamp: e.at, Data: e.data})
	}
	return batch, nil
}

// unseen returns the entries newer than the last poll's position, newest
// first. gap reports that there may be more of them beyond the page.
// positioned is false when the page cannot be placed against the cursor.
func (c *collection) unseen(entries []entry, last *collectionCursor) (fresh []entry, gap, positioned bool) {
	full := c.source.LimitFlag == "" || len(entries) >= c.source.PageSize
	for i, e := range entries {
		if slices.Contains(last.Seen, e.mark) {
			return slices.Clone(entries[:i]), false, true
		}
	}
	// None of the remembered items is on the page.
	switch {
	case len(last.Seen) == 0:
		// The collection was empty at the last poll, so everything is new.
		return slices.Clone(entries), len(entries) > 0 && full && c.source.LimitFlag != "", true
	case c.source.Timestamp != "" && last.At != 0:
		for _, e := range entries {
			if e.at.IsZero() || e.at.UnixMilli() <= last.At {
				break
			}
			fresh = append(fresh, e)
		}
		return fresh, len(fresh) == len(entries) && len(entries) > 0 && full, true
	}
	return nil, false, false
}

// backoff answers a rate-limited poll with an empty batch at the same
// position and a longer wait, which is how the extension has a server slow
// its clients down. A poll with no cursor has no position to hand back, so it
// is refused instead.
func (c *collection) backoff(poll *EventPoll, err error) *EventBatch {
	var httpErr *cli.HTTPError
	if poll.Cursor == "" || !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTooManyRequests {
		return nil
	}
	wait := 2 * c.source.Interval
	if wait <= 0 {
		wait = 2 * defaultEventPollInterval
	}
	if seconds, convErr := strconv.Atoi(strings.TrimSpace(httpErr.Headers.Get("Retry-After"))); convErr == nil && seconds > 0 {
		wait = time.Duration(seconds) * time.Second
	}
	return &EventBatch{Cursor: poll.Cursor, NextPoll: min(wait, maxCollectionBackoff)}
}

// fetch reads one page of the collection, newest first.
func (c *collection) fetch(ctx context.Context, arguments map[string]any) ([]entry, error) {
	args := make(map[string]any, len(arguments)+len(c.source.Params)+1)
	for key, value := range arguments {
		args[key] = value
	}
	routes := slices.Clone(c.source.Routes)
	fixed := func(flag string, value any) {
		// A fixed parameter never shares a name with an argument: arguments
		// come from a schema whose property names carry no NUL.
		prop := "\x00" + flag
		args[prop] = value
		routes = append(routes, ArgRoute{Prop: prop, Flag: flag})
	}
	for _, flag := range sortedKeys(c.source.Params) {
		fixed(flag, c.source.Params[flag])
	}
	if c.source.LimitFlag != "" {
		fixed(c.source.LimitFlag, c.source.PageSize)
	}

	req, err := newAPIRequest(ctx, args, routes)
	if err != nil {
		return nil, err
	}
	out, err := c.call(req)
	if err != nil {
		return nil, err
	}
	items, err := c.items(out)
	if err != nil {
		return nil, err
	}

	entries := make([]entry, 0, len(items))
	for _, item := range items {
		entries = append(entries, c.entry(item))
	}
	if c.source.Timestamp != "" && !slices.ContainsFunc(entries, func(e entry) bool { return e.at.IsZero() }) {
		// Order by time when every item has one, so a tie or an unsorted
		// page cannot hide a new item below an old one.
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].at.After(entries[j].at) })
	}
	return entries, nil
}

// items finds the array of items in a decoded response.
func (c *collection) items(out any) ([]any, error) {
	// Normalize whatever the generated client decoded, keeping numbers exact
	// so a large numeric ID is not rounded.
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("the %s response does not encode as JSON: %w", c.name, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var response any
	if err := decoder.Decode(&response); err != nil {
		return nil, fmt.Errorf("the %s response is not JSON: %w", c.name, err)
	}

	if c.source.Items != "" {
		found, _ := lookupPath(response, c.source.Items)
		if found == nil {
			// An API may omit an empty collection.
			return nil, nil
		}
		if items, ok := found.([]any); ok {
			return items, nil
		}
		return nil, fmt.Errorf("the %s response has no array at %q", c.name, c.source.Items)
	}
	switch v := response.(type) {
	case nil:
		return nil, nil
	case []any:
		return v, nil
	case map[string]any:
		for _, key := range cli.ConventionalCollectionKeys {
			if items, ok := v[key].([]any); ok {
				return items, nil
			}
		}
		var only []any
		arrays := 0
		for _, value := range v {
			if items, ok := value.([]any); ok {
				only, arrays = items, arrays+1
			}
		}
		if arrays == 1 {
			return only, nil
		}
	}
	return nil, fmt.Errorf("cannot find the items of the %s response: name the array with the event's items setting", c.name)
}

// entry reads one item's identity, time and payload.
func (c *collection) entry(item any) entry {
	e := entry{data: item}
	object, isObject := item.(map[string]any)
	if !isObject {
		// A list of scalars: the value is the payload and its own identity.
		e.data = map[string]any{"value": item}
	}

	parts := make([]string, 0, len(c.source.ID))
	for _, path := range c.source.ID {
		if value, ok := lookupPath(item, path); ok && value != nil {
			parts = append(parts, scalarString(value))
		}
	}
	if len(parts) == len(c.source.ID) {
		e.id = strings.Join(parts, ":")
	} else {
		// No usable ID: the item's content identifies it.
		encoded, _ := json.Marshal(item)
		sum := sha256.Sum256(encoded)
		e.id = "sha256:" + hex.EncodeToString(sum[:16])
	}
	e.mark = shortHash(e.id)

	if c.source.Timestamp != "" {
		if value, ok := lookupPath(item, c.source.Timestamp); ok {
			e.at = parseEventTime(value)
		}
	}
	if isObject && len(c.source.Fields) > 0 {
		projected := make(map[string]any, len(c.source.Fields))
		for _, field := range c.source.Fields {
			if value, ok := object[field]; ok {
				projected[field] = value
			}
		}
		e.data = projected
	}
	return e
}

// lookupPath follows a dotted path of object keys.
func lookupPath(value any, path string) (any, bool) {
	for _, key := range strings.Split(path, ".") {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		if value, ok = object[key]; !ok {
			return nil, false
		}
	}
	return value, true
}

func scalarString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

// parseEventTime reads an RFC 3339 string or a Unix time in seconds or
// milliseconds. It returns the zero time for anything else.
func parseEventTime(value any) time.Time {
	switch v := value.(type) {
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999"} {
			if at, err := time.Parse(layout, v); err == nil {
				return at
			}
		}
	case json.Number:
		n, err := v.Float64()
		if err != nil || n <= 0 {
			return time.Time{}
		}
		// Unix seconds stay below 1e11 until the year 5138; anything larger
		// is milliseconds.
		if n < 1e11 {
			return time.UnixMilli(int64(n * 1000))
		}
		return time.UnixMilli(int64(n))
	}
	return time.Time{}
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

// collectionScope identifies a subscription: the event type and its
// arguments. encoding/json writes map keys sorted, so equal arguments always
// give the same scope.
func collectionScope(name string, arguments map[string]any) string {
	encoded, _ := json.Marshal(arguments)
	return shortHash(name + "\x00" + string(encoded))
}

// encodeCollectionCursor records the newest entries as the position. Entries
// are newest first. previous supplies markers when there are fewer entries
// than a cursor remembers, and the time when the entries carry none.
func encodeCollectionCursor(scope string, entries []entry, previous *collectionCursor) string {
	cursor := collectionCursor{V: collectionCursorV, Scope: scope}
	for _, e := range entries {
		if len(cursor.Seen) == collectionMarkers {
			break
		}
		cursor.Seen = append(cursor.Seen, e.mark)
		if at := e.at.UnixMilli(); !e.at.IsZero() && at > cursor.At {
			cursor.At = at
		}
	}
	if previous != nil {
		for _, mark := range previous.Seen {
			if len(cursor.Seen) == collectionMarkers {
				break
			}
			if !slices.Contains(cursor.Seen, mark) {
				cursor.Seen = append(cursor.Seen, mark)
			}
		}
		cursor.At = max(cursor.At, previous.At)
	}
	encoded, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(encoded)
}

func decodeCollectionCursor(raw string) (*collectionCursor, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	var cursor collectionCursor
	if err := json.Unmarshal(decoded, &cursor); err != nil {
		return nil, err
	}
	if cursor.V == 0 || len(cursor.Seen) > collectionMarkers {
		return nil, errors.New("not a collection cursor")
	}
	return &cursor, nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
