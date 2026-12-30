package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"
)

// EventsExtension is the identifier of the MCP Events extension (SEP-3415) in
// capabilities.extensions. A server declares it when it offers at least one
// event type.
const EventsExtension = "io.modelcontextprotocol/events"

// EventDef is one event type a client can subscribe to: something that
// happens in the API, such as "a run finished", which the client's SDK watches
// for so the model is invoked only when it occurs.
//
// The server delivers events by poll: the client calls events/poll with the
// name, the arguments and the cursor of its last poll, and Poll answers with
// what happened since. Nothing about a subscription is kept between polls, so
// any replica can answer any poll.
type EventDef struct {
	// Name identifies the event type, e.g. "run.completed". It uses the tool
	// name grammar, which is also safe in the Mcp-Name routing header.
	Name string
	// Title is an optional display name.
	Title string
	// Description says what the event is and when it fires. Required.
	Description string
	// Group is the --groups filter key, as on a tool.
	Group string
	// InputSchema is the JSON Schema of the subscription arguments: filters
	// that narrow the stream. It must have type "object"; empty means the
	// event type takes no arguments.
	InputSchema json.RawMessage
	// PayloadSchema is the JSON Schema of each event's Data. Empty means any
	// object.
	PayloadSchema json.RawMessage
	// Meta is the descriptor's optional _meta.
	Meta map[string]any
	// Poll answers one events/poll request. Required.
	Poll EventPollFunc
}

// EventPollFunc answers one poll of an event type. It must not rely on an
// earlier poll having reached this process.
//
// Return an *EventError to refuse the poll with one of the extension's error
// codes. A *cli.HTTPError from the API is mapped for you: 401 and 403 become
// Forbidden, other 4xx become InvalidParams. Any other error is reported as an
// internal error.
type EventPollFunc func(ctx context.Context, poll *EventPoll) (*EventBatch, error)

// EventPoll is one validated events/poll request.
type EventPoll struct {
	// Name is the event type polled.
	Name string
	// Arguments are the subscription arguments, valid against InputSchema.
	// Never nil.
	Arguments map[string]any
	// Cursor is the position the previous poll returned, or "" to start from
	// now: return no events and a cursor for the current position.
	Cursor string
	// MaxAge, when positive, bounds replay: do not return events older than
	// this, and set Truncated when that skips any. Zero means no bound; a
	// client that asks for no replay at all (maxAgeMs 0) arrives as one
	// nanosecond. It never applies when Cursor is "".
	MaxAge time.Duration
	// MaxEvents caps the events to return, always at least 1. When more are
	// available, return the oldest MaxEvents, a cursor just after them, and
	// HasMore.
	MaxEvents int
}

// EventBatch is the answer to one poll.
type EventBatch struct {
	// Events are what happened after the poll's cursor, oldest first.
	Events []Event
	// Cursor is the position after Events, to be sent with the next poll. It
	// must be set even when Events is empty, so the client's position advances
	// through quiet periods. Leave it "" only for an event type with no
	// history to replay; clients then always start from now.
	Cursor string
	// Truncated reports that delivery starts later than the poll's cursor:
	// events were skipped because the cursor was too old, MaxAge passed it, or
	// it could not be used. It is the only gap signal clients get.
	Truncated bool
	// HasMore reports that more events are waiting, so the client should poll
	// again at once.
	HasMore bool
	// NextPoll is how long the client should wait before the next poll. Zero
	// means the default, 30 seconds. Raise it to back off when the API rate
	// limits.
	NextPoll time.Duration
}

// Event is one occurrence of an event type.
type Event struct {
	// ID identifies the upstream event, so a client can drop a duplicate.
	// Use the API's own identifier when it has one. Required.
	ID string
	// Timestamp is when the event occurred. Zero means the time of the poll.
	Timestamp time.Time
	// Data is the payload. It must encode as a JSON object that fits the
	// event type's PayloadSchema.
	Data any
	// Meta is the occurrence's optional _meta.
	Meta map[string]any
}

// Error codes of the Events extension (SEP-3415). Use them in an EventError.
const (
	// EventNotFound: the event name is unknown.
	EventNotFound = -32023
	// EventForbidden: the caller may not subscribe to this event with these
	// arguments.
	EventForbidden = -32024
	// EventResourceExhausted: a limit or quota was reached. Data names it in
	// "limit" and may give the ceiling in "max".
	EventResourceExhausted = -32025
	// EventUnsupported: the request is well-formed but asks for something not
	// offered here. Data names it in "feature".
	EventUnsupported = -32026
	// EventInvalidParams is the standard JSON-RPC code for arguments that do
	// not match the event type's InputSchema.
	EventInvalidParams = -32602
)

// EventError refuses a poll with a protocol error the client's SDK can act on.
type EventError struct {
	// Code is one of the Event* codes.
	Code int
	// Message is a short explanation.
	Message string
	// Data is the error's optional structured detail.
	Data map[string]any
}

func (e *EventError) Error() string { return e.Message }

// eventPatch is one PatchEvent registration.
type eventPatch struct {
	name string
	fn   func(*EventDef)
}

// WithEvents sets the server's event types from a function called when the mcp
// command runs. The generator uses it for the event types x-bartolo-events
// declares; cli/custom adjusts them with AddEvents, RemoveEvents, PatchEvent
// and WrapEvents.
func WithEvents(events func() []EventDef) Option {
	return func(c *config) { c.events = events }
}

// AddEvents adds event types to the server. A name already in use fails
// serve.
func AddEvents(events ...EventDef) Option {
	return func(c *config) { c.extraEvents = append(c.extraEvents, events...) }
}

// RemoveEvents drops generated event types by exact name. Missing names are
// ignored.
func RemoveEvents(names ...string) Option {
	return func(c *config) { c.removeEvents = append(c.removeEvents, names...) }
}

// PatchEvent mutates a generated event type by name. The name must exist
// after RemoveEvents; otherwise serve fails.
func PatchEvent(name string, fn func(*EventDef)) Option {
	return func(c *config) { c.eventPatches = append(c.eventPatches, eventPatch{name: name, fn: fn}) }
}

// WrapEvents wraps the Poll of every event type after add, remove and patch.
// Wrappers run after the arguments are validated.
func WrapEvents(wrap func(EventPollFunc) EventPollFunc) Option {
	return func(c *config) { c.eventWraps = append(c.eventWraps, wrap) }
}

// loadEvents applies RemoveEvents, then PatchEvent, then AddEvents, validates
// the result, and applies WrapEvents.
func (c *config) loadEvents() ([]EventDef, error) {
	var defs []EventDef
	if c.events != nil {
		defs = slices.Clone(c.events())
	}
	defs = slices.DeleteFunc(defs, func(d EventDef) bool { return slices.Contains(c.removeEvents, d.Name) })
	for _, p := range c.eventPatches {
		i := indexEvent(defs, p.name)
		if i < 0 {
			return nil, fmt.Errorf("patch event %q: no such event", p.name)
		}
		event := defs[i]
		if p.fn != nil {
			p.fn(&event)
		}
		if j := indexEvent(defs, event.Name); j >= 0 && j != i {
			return nil, fmt.Errorf("patch event %q: renamed to %q which already exists", p.name, event.Name)
		}
		defs[i] = event
	}
	for _, event := range c.extraEvents {
		if indexEvent(defs, event.Name) >= 0 {
			return nil, fmt.Errorf("add event %q: name already exists", event.Name)
		}
		defs = append(defs, event)
	}
	if err := validateEvents(defs); err != nil {
		return nil, err
	}
	for i := range defs {
		for j, wrap := range c.eventWraps {
			if wrap == nil {
				return nil, fmt.Errorf("event wrapper %d is nil", j)
			}
			if defs[i].Poll = wrap(defs[i].Poll); defs[i].Poll == nil {
				return nil, fmt.Errorf("event wrapper %d returned a nil poll func", j)
			}
		}
	}
	return defs, nil
}

func indexEvent(defs []EventDef, name string) int {
	return slices.IndexFunc(defs, func(d EventDef) bool { return d.Name == name })
}

// validateEvents rejects event types the server could not offer.
func validateEvents(defs []EventDef) error {
	seen := map[string]bool{}
	for _, d := range defs {
		if seen[d.Name] {
			return fmt.Errorf("event %q: name already exists", d.Name)
		}
		seen[d.Name] = true
		if _, err := newEventType(d); err != nil {
			return fmt.Errorf("event %q: %w", d.Name, err)
		}
	}
	return nil
}

// selectEvents narrows the event types per the runtime flags. --no-events
// offers none; --events selects by exact name; --groups selects by group.
// --tools narrows the server to the tools it names, so it also drops every
// event type that --events does not name.
func selectEvents(defs []EventDef, f filterOptions) []EventDef {
	if f.noEvents || (len(nameSet(f.tools)) > 0 && len(nameSet(f.events)) == 0) {
		return nil
	}
	eventSet, groupSet := nameSet(f.events), nameSet(f.groups)
	out := make([]EventDef, 0, len(defs))
	for _, d := range defs {
		if matchesSet(eventSet, d.Name) && matchesSet(groupSet, d.Group) {
			out = append(out, d)
		}
	}
	return out
}

// prepareEvents loads the customized event types and applies the runtime
// filters. mcp events, stdio and HTTP all use it.
func (c *config) prepareEvents(f filterOptions) ([]EventDef, error) {
	defs, err := c.loadEvents()
	if err != nil {
		return nil, err
	}
	if f.noEvents && len(nameSet(f.events)) > 0 {
		return nil, errors.New("choose either --events or --no-events")
	}
	return selectEvents(defs, f), nil
}

// writeEventManifest prints the event types as a JSON array, in the shape
// events/list returns them.
func writeEventManifest(w io.Writer, defs []EventDef) error {
	manifest := make([]eventDescriptor, 0, len(defs))
	for _, d := range defs {
		event, err := newEventType(d)
		if err != nil {
			return fmt.Errorf("event %q: %w", d.Name, err)
		}
		manifest = append(manifest, event.descriptor)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(manifest)
}
