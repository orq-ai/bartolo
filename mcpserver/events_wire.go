package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/orq-ai/bartolo/cli"
)

// The wire types and codes below follow the Beta text of the Events extension
// (modelcontextprotocol/ext-events, specification/beta/events). They are kept
// in this one file so a change to the Beta schema is a change here only.

const (
	methodEventsList = "events/list"
	methodEventsPoll = "events/poll"

	// eventsMinProtocol is the first protocol revision the extension is
	// defined for.
	eventsMinProtocol = "2026-07-28"

	// deliveryPoll is the one delivery mode offered. Push (events/stream)
	// needs custom notifications on a request's own stream, which the pinned
	// Go SDK cannot send.
	deliveryPoll = "poll"

	defaultEventPollInterval = 30 * time.Second
	// minEventPollInterval is the floor clients are told to apply themselves;
	// never recommend less.
	minEventPollInterval = time.Second

	defaultMaxEvents = 100
	maxMaxEvents     = 1000

	// maxEventCursorBytes bounds a cursor a client sends back.
	maxEventCursorBytes = 8 << 10
	// maxEventRequestBytes bounds the body the Mcp-Name check buffers. A poll
	// carries a name, a few filters and a cursor.
	maxEventRequestBytes = 1 << 20

	resultTypeComplete = "complete"
)

// eventDescriptor is the EventType shape of events/list.
type eventDescriptor struct {
	Name          string          `json:"name"`
	Title         string          `json:"title,omitempty"`
	Description   string          `json:"description"`
	Delivery      []string        `json:"delivery"`
	InputSchema   json.RawMessage `json:"inputSchema"`
	PayloadSchema json.RawMessage `json:"payloadSchema"`
	Meta          map[string]any  `json:"_meta,omitempty"`
}

// eventOccurrence is the EventOccurrence shape of a poll result. Poll carries
// the cursor on the result, never per occurrence.
type eventOccurrence struct {
	EventID   string          `json:"eventId"`
	Name      string          `json:"name"`
	Timestamp string          `json:"timestamp"`
	Data      json.RawMessage `json:"data"`
	Meta      map[string]any  `json:"_meta,omitempty"`
}

type listEventsParams struct {
	mcp.ParamsBase
	Cursor string `json:"cursor,omitempty"`
}

// listEventsResult carries the caching hints of the other list results
// (SEP-2549). The SDK sets them, and resultType, only on its own result types.
type listEventsResult struct {
	mcp.ResultBase
	ResultType string            `json:"resultType"`
	Events     []eventDescriptor `json:"events"`
	TTLMs      int               `json:"ttlMs"`
	CacheScope string            `json:"cacheScope"`
}

type pollEventsParams struct {
	mcp.ParamsBase
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Cursor    *string         `json:"cursor,omitempty"`
	MaxAgeMs  *float64        `json:"maxAgeMs,omitempty"`
	MaxEvents *float64        `json:"maxEvents,omitempty"`
}

type pollEventsResult struct {
	mcp.ResultBase
	ResultType string            `json:"resultType"`
	Events     []eventOccurrence `json:"events"`
	// Cursor is null for an event type with no history to replay.
	Cursor     *string `json:"cursor"`
	Truncated  bool    `json:"truncated"`
	HasMore    bool    `json:"hasMore"`
	NextPollMs int64   `json:"nextPollMs"`
}

// eventType is a validated EventDef, ready to list and to poll.
type eventType struct {
	def        EventDef
	descriptor eventDescriptor
	arguments  *jsonschema.Resolved
}

// newEventType validates an event type and prepares its descriptor.
func newEventType(d EventDef) (*eventType, error) {
	switch {
	case !validToolName.MatchString(d.Name):
		return nil, fmt.Errorf("name must match %s", validToolName)
	case strings.TrimSpace(d.Description) == "":
		return nil, errors.New("a description is required")
	case d.Poll == nil:
		return nil, errors.New("no poll func")
	}
	input := d.InputSchema
	if len(input) == 0 {
		input = emptyObjectSchema
	}
	resolved, err := resolveInputSchema(input)
	if err != nil {
		return nil, err
	}
	if name := headerAnnotatedProperty(input); name != "" {
		// The SDK validates Mcp-Param-* headers for tools only, so an
		// annotation here would advertise a check the server cannot make.
		return nil, fmt.Errorf("argument %q carries x-mcp-header, which is not supported on event arguments yet", name)
	}
	payload := d.PayloadSchema
	if len(payload) == 0 {
		payload = emptyObjectSchema
	}
	if !isJSONObject(payload) {
		return nil, errors.New("payload schema must be a JSON object")
	}
	return &eventType{
		def: d,
		descriptor: eventDescriptor{
			Name:          d.Name,
			Title:         d.Title,
			Description:   d.Description,
			Delivery:      []string{deliveryPoll},
			InputSchema:   input,
			PayloadSchema: payload,
			Meta:          d.Meta,
		},
		arguments: resolved,
	}, nil
}

// headerAnnotatedProperty returns the first top-level property of an object
// schema that carries x-mcp-header, or "".
func headerAnnotatedProperty(schema json.RawMessage) string {
	var doc struct {
		Properties map[string]map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(schema, &doc) != nil {
		return ""
	}
	for name, property := range doc.Properties {
		if _, ok := property["x-mcp-header"]; ok {
			return name
		}
	}
	return ""
}

func isJSONObject(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}

// eventServer answers events/list and events/poll for one server.
type eventServer struct {
	types      []*eventType
	byName     map[string]*eventType
	ttlMs      int
	cacheScope string
	forward    bool
	trace      bool
	now        func() time.Time
}

func newEventServer(info serverInfo) (*eventServer, error) {
	s := &eventServer{
		byName:     map[string]*eventType{},
		ttlMs:      int(info.settings.ttl() / time.Millisecond),
		cacheScope: info.cacheScope,
		forward:    info.forwardCredentials,
		trace:      info.settings.traceContextEnabled(),
		now:        time.Now,
	}
	if s.cacheScope == "" {
		s.cacheScope = "public"
	}
	for _, def := range info.events {
		event, err := newEventType(def)
		if err != nil {
			return nil, fmt.Errorf("event %q: %w", def.Name, err)
		}
		if s.byName[def.Name] != nil {
			return nil, fmt.Errorf("event %q: name already exists", def.Name)
		}
		s.byName[def.Name] = event
		s.types = append(s.types, event)
	}
	return s, nil
}

// registerEvents declares nothing and registers nothing for a server without
// event types, so events/* stays Method not found there, as the extension
// requires of a server that does not offer it.
func registerEvents(server *mcp.Server, info serverInfo) error {
	if len(info.events) == 0 {
		return nil
	}
	s, err := newEventServer(info)
	if err != nil {
		return err
	}
	server.AddReceivingMiddleware(s.middleware)
	if err := mcp.AddReceivingCustomMethod(server, methodEventsList, s.list); err != nil {
		return err
	}
	return mcp.AddReceivingCustomMethod(server, methodEventsPoll, s.poll)
}

// middleware prepares every events/* request. The extension is defined for
// 2026-07-28 and later, so an older client gets Method not found. The SDK
// hands a custom method neither the HTTP headers nor _meta, so the caller's
// credential (forward mode) and W3C trace context are put on the context
// here, as makeHandler does for a tool call.
func (s *eventServer) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if !strings.HasPrefix(method, "events/") {
			return next(ctx, method, req)
		}
		versioned, ok := req.(interface{ ProtocolVersion() string })
		if !ok || versioned.ProtocolVersion() < eventsMinProtocol {
			return nil, &jsonrpc.Error{
				Code:    jsonrpc.CodeMethodNotFound,
				Message: fmt.Sprintf("%s requires protocol version %s or later", method, eventsMinProtocol),
			}
		}
		extra := req.GetExtra()
		if s.forward {
			authorization := ""
			if extra != nil {
				authorization = extra.Header.Get("Authorization")
			}
			ctx = cli.WithRequestCredential(ctx, authorization)
		}
		if s.trace {
			var meta map[string]any
			if mcp.HasParams(req) {
				meta = req.GetParams().GetMeta()
			}
			if trace := traceFields(meta, extra); trace != nil {
				ctx = cli.WithRequestHeaders(ctx, trace)
			}
		}
		return next(ctx, method, req)
	}
}

func (s *eventServer) list(_ context.Context, _ *mcp.ServerSession, params *listEventsParams) (*listEventsResult, error) {
	// The whole list is one page, so no cursor was ever handed out.
	if params != nil && params.Cursor != "" {
		return nil, eventError(EventInvalidParams, "unknown cursor: events/list returns every event type in one page", nil)
	}
	res := &listEventsResult{
		ResultType: resultTypeComplete,
		Events:     make([]eventDescriptor, 0, len(s.types)),
		TTLMs:      s.ttlMs,
		CacheScope: s.cacheScope,
	}
	for _, event := range s.types {
		res.Events = append(res.Events, event.descriptor)
	}
	return res, nil
}

// poll validates one events/poll request in the order the extension sets
// (unknown name, then arguments), runs the event type's Poll, and shapes its
// answer. Unlike a tool call, every failure is a protocol error: the caller is
// the client's SDK, not the model.
func (s *eventServer) poll(ctx context.Context, _ *mcp.ServerSession, params *pollEventsParams) (res *pollEventsResult, err error) {
	if params == nil || params.Name == "" {
		return nil, eventError(EventInvalidParams, "name is required", nil)
	}
	event := s.byName[params.Name]
	if event == nil {
		return nil, eventError(EventNotFound, fmt.Sprintf("unknown event %.128q", params.Name), map[string]any{"kind": "event"})
	}
	poll, err := s.pollRequest(event, params)
	if err != nil {
		return nil, err
	}

	defer func() {
		if r := recover(); r != nil {
			res, err = nil, eventError(jsonrpc.CodeInternalError, fmt.Sprintf("polling %s panicked: %v", event.def.Name, r), nil)
		}
	}()
	batch, err := event.def.Poll(ctx, poll)
	if err != nil {
		return nil, pollFailure(event.def.Name, err)
	}
	return s.pollResult(event, poll, batch)
}

// pollRequest turns the wire params into an EventPoll, or an InvalidParams
// error.
func (s *eventServer) pollRequest(event *eventType, params *pollEventsParams) (*EventPoll, error) {
	args := map[string]any{}
	if raw := params.Arguments; len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, eventError(EventInvalidParams, "arguments must be a JSON object", nil)
		}
		// An omitted arguments member may arrive as null.
		if args == nil {
			args = map[string]any{}
		}
	}
	if err := validateArguments(event.def.Name, event.arguments, args); err != nil {
		return nil, eventError(EventInvalidParams, err.Error(), nil)
	}

	poll := &EventPoll{Name: event.def.Name, Arguments: args, MaxEvents: defaultMaxEvents}
	if params.Cursor != nil {
		if len(*params.Cursor) > maxEventCursorBytes {
			return nil, eventError(EventInvalidParams, "cursor is too long: send back the cursor of the last poll unchanged", nil)
		}
		poll.Cursor = *params.Cursor
	}
	if v := params.MaxAgeMs; v != nil {
		if *v < 0 || *v != math.Trunc(*v) {
			return nil, eventError(EventInvalidParams, "maxAgeMs must be a whole number of milliseconds, 0 or more", nil)
		}
		// maxAgeMs is ignored when the poll starts from now.
		if poll.Cursor != "" {
			poll.MaxAge = time.Duration(math.Min(*v, float64(math.MaxInt64/int64(time.Millisecond)))) * time.Millisecond
			// maxAgeMs 0 asks for no replay at all, while a zero MaxAge means
			// no bound, so it is passed on as the smallest bound there is.
			poll.MaxAge = max(poll.MaxAge, time.Nanosecond)
		}
	}
	if v := params.MaxEvents; v != nil {
		if *v < 1 || *v != math.Trunc(*v) {
			return nil, eventError(EventInvalidParams, "maxEvents must be a whole number, 1 or more", nil)
		}
		poll.MaxEvents = int(math.Min(*v, maxMaxEvents))
	}
	return poll, nil
}

// pollResult shapes a batch for the wire. A batch the wire cannot carry is the
// event type's own bug, reported as an internal error instead of sent on.
func (s *eventServer) pollResult(event *eventType, poll *EventPoll, batch *EventBatch) (*pollEventsResult, error) {
	name := event.def.Name
	broken := func(format string, args ...any) error {
		return eventError(jsonrpc.CodeInternalError, fmt.Sprintf("event %s: ", name)+fmt.Sprintf(format, args...), nil)
	}
	if batch == nil {
		return nil, broken("poll returned no batch")
	}
	if len(batch.Events) > poll.MaxEvents {
		return nil, broken("poll returned %d events, more than the %d asked for", len(batch.Events), poll.MaxEvents)
	}
	now := s.now().UTC()
	res := &pollEventsResult{
		ResultType: resultTypeComplete,
		Events:     make([]eventOccurrence, 0, len(batch.Events)),
		Truncated:  batch.Truncated,
		HasMore:    batch.HasMore,
		NextPollMs: nextPollMs(batch.NextPoll),
	}
	if batch.Cursor != "" {
		res.Cursor = &batch.Cursor
	}
	for i, e := range batch.Events {
		if e.ID == "" {
			return nil, broken("event %d has no ID", i)
		}
		data, err := json.Marshal(e.Data)
		if err != nil {
			return nil, broken("event %q: payload does not encode as JSON: %v", e.ID, err)
		}
		if !isJSONObject(data) {
			return nil, broken("event %q: payload must be a JSON object", e.ID)
		}
		at := e.Timestamp.UTC()
		if e.Timestamp.IsZero() {
			at = now
		}
		res.Events = append(res.Events, eventOccurrence{
			EventID:   e.ID,
			Name:      name,
			Timestamp: at.Format(time.RFC3339Nano),
			Data:      data,
			Meta:      e.Meta,
		})
	}
	return res, nil
}

func nextPollMs(next time.Duration) int64 {
	switch {
	case next <= 0:
		next = defaultEventPollInterval
	case next < minEventPollInterval:
		next = minEventPollInterval
	}
	return next.Milliseconds()
}

// eventError builds the JSON-RPC error of a refused events/* request.
func eventError(code int, message string, data map[string]any) error {
	err := &jsonrpc.Error{Code: int64(code), Message: message}
	if len(data) > 0 {
		if encoded, marshalErr := json.Marshal(data); marshalErr == nil {
			err.Data = encoded
		}
	}
	return err
}

// maxEventErrorBody bounds the API response body quoted in an error.
const maxEventErrorBody = 2000

// pollFailure maps what a Poll returned to a protocol error. An EventError
// passes through. An API error is classified by status: the API is the
// authority on whether the caller may read what the event type watches.
func pollFailure(name string, err error) error {
	var refused *EventError
	if errors.As(err, &refused) {
		return eventError(refused.Code, refused.Message, refused.Data)
	}
	var httpErr *cli.HTTPError
	if !errors.As(err, &httpErr) {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return eventError(jsonrpc.CodeInternalError, fmt.Sprintf("polling %s failed: %v", name, err), nil)
	}
	body := string(httpErr.Body)
	if len(body) > maxEventErrorBody {
		body = body[:maxEventErrorBody]
	}
	data := map[string]any{"status": httpErr.StatusCode, "body": body}
	switch status := httpErr.StatusCode; {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return eventError(EventForbidden, fmt.Sprintf("the API refused this subscription (HTTP %d)", status), data)
	case status == http.StatusTooManyRequests:
		data["limit"] = "upstream_rate_limit"
		return eventError(EventResourceExhausted, "the API is rate limiting this server", data)
	case status >= 400 && status < 500 && status != http.StatusRequestTimeout:
		return eventError(EventInvalidParams, fmt.Sprintf("the API rejected this subscription (HTTP %d)", status), data)
	}
	return eventError(jsonrpc.CodeInternalError, fmt.Sprintf("polling %s failed: the API answered HTTP %d", name, httpErr.StatusCode), data)
}

// namedEventMethods are the events/* methods whose params.name the client
// must mirror in the Mcp-Name header on Streamable HTTP.
var namedEventMethods = map[string]bool{
	methodEventsPoll:     true,
	"events/stream":      true,
	"events/subscribe":   true,
	"events/unsubscribe": true,
}

// eventNameGuard rejects an events/* request whose Mcp-Name header is missing
// or differs from params.name with HTTP 400 and HeaderMismatch, as the
// extension requires. The SDK makes this check for tools/call, resources/read
// and prompts/get only, and an error a method handler returns is sent with
// HTTP 200, so the check has to sit in front of the transport.
//
// Everything else passes through untouched: the SDK already rejects a missing
// or mismatched Mcp-Method header, a malformed body, and an unknown method.
func eventNameGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.Header.Get("Mcp-Method")
		if r.Method != http.MethodPost || !namedEventMethods[method] || r.Header.Get("Mcp-Protocol-Version") < eventsMinProtocol {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEventRequestBytes))
		if err != nil {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))

		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name *string `json:"name"`
			} `json:"params"`
		}
		if json.Unmarshal(body, &msg) != nil || msg.Method != method || msg.Params.Name == nil {
			next.ServeHTTP(w, r)
			return
		}
		if problem := checkNameHeader(r.Header.Values("Mcp-Name"), *msg.Params.Name); problem != "" {
			writeHeaderMismatch(w, msg.ID, problem)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// checkNameHeader compares the Mcp-Name header values with the event name of
// the body and returns what is wrong, or "".
func checkNameHeader(values []string, name string) string {
	switch len(values) {
	case 0:
		return "missing required Mcp-Name header: set it to params.name"
	case 1:
	default:
		return "header mismatch: Mcp-Name header must not be repeated"
	}
	decoded, ok := decodeHeaderValue(values[0])
	if !ok {
		return "header mismatch: Mcp-Name header contains invalid Base64 encoding"
	}
	if decoded != name {
		return fmt.Sprintf("header mismatch: Mcp-Name header value %.128q does not match body value %.128q", decoded, name)
	}
	return ""
}

// decodeHeaderValue undoes the Base64 sentinel form (=?base64?...?=) a client
// uses for a value that is not a plain ASCII header value (SEP-2243).
func decodeHeaderValue(value string) (string, bool) {
	encoded, ok := strings.CutPrefix(value, "=?base64?")
	if !ok {
		return value, true
	}
	if encoded, ok = strings.CutSuffix(encoded, "?="); !ok {
		return value, true
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", false
	}
	return string(decoded), true
}

func writeHeaderMismatch(w http.ResponseWriter, id json.RawMessage, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": mcp.CodeHeaderMismatch, "message": message},
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write(body)
}
