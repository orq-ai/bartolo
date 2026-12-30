package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	bartolocli "github.com/orq-ai/bartolo/cli"
)

// extEvents is the operation extension that declares MCP event types. It has
// no x-cli-* alias: events exist on the MCP surface only.
const extEvents = "x-bartolo-events"

// eventNameFormat is the MCP tool-name grammar, which the runtime also applies
// to event names: it keeps a name safe in the Mcp-Name routing header.
var eventNameFormat = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

// eventSpec is one x-bartolo-events entry: an event type that fires for every
// new item of the list operation it is declared on.
type eventSpec struct {
	// Name and Description are required.
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Arguments names the optional parameters a subscriber may set, as
	// filters. Required parameters are always arguments.
	Arguments []string `json:"arguments"`
	// Params are fixed optional parameters sent with every poll, typically the
	// sort order that returns the newest items first.
	Params map[string]any `json:"params"`
	// LimitParam is the page-size parameter; PageSize is what to ask it for.
	LimitParam string `json:"limit_param"`
	PageSize   int    `json:"page_size"`
	// Items is the dotted path to the array of items in the response.
	Items string `json:"items"`
	// ID is the item field, or fields, that identify one event. Default "id".
	ID eventPaths `json:"id"`
	// Timestamp is the item field that says when it happened.
	Timestamp string `json:"timestamp"`
	// Fields keeps only these top-level item fields in the payload.
	Fields []string `json:"fields"`
	// IntervalSeconds is how often clients are told to poll.
	IntervalSeconds int `json:"interval_seconds"`
}

// eventPaths is one field path or a list of them.
type eventPaths []string

func (p *eventPaths) UnmarshalJSON(data []byte) error {
	var one string
	if err := json.Unmarshal(data, &one); err == nil {
		*p = eventPaths{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return fmt.Errorf("id is a field path or a list of field paths")
	}
	*p = many
	return nil
}

// MCPEvent is the generator-side model of one event type, attached to the
// Operation it polls and rendered by templates/generated_mcp.tmpl.
type MCPEvent struct {
	Name          string
	Title         string
	Description   string
	InputSchema   string // compact JSON object schema of the subscription arguments
	PayloadSchema string // compact JSON schema of one item
	Routes        []MCPArgRoute
	Params        []MCPEventParam
	LimitFlag     string
	PageSize      int
	Items         string
	ID            []string
	Timestamp     string
	Fields        []string
	// IntervalSeconds is 0 for the server default.
	IntervalSeconds int
}

// MCPEventParam is one fixed parameter: the CLI flag the generated client
// func reads it from, and its value as a Go literal.
type MCPEventParam struct {
	Flag  string
	Value string
}

// buildMCPEvents reads x-bartolo-events from an operation. A mistake in the
// extension fails generate, naming the operation: an event type that silently
// polls the wrong thing would only show as events that never arrive.
func buildMCPEvents(o *Operation, ext map[string]interface{}) []*MCPEvent {
	raw, ok := ext[extEvents]
	if !ok || raw == nil {
		return nil
	}
	where := strings.ToUpper(o.Method) + " " + o.Path
	fail := func(format string, args ...any) {
		panic(fmt.Errorf("%s: %s: %s", where, extEvents, fmt.Sprintf(format, args...)))
	}

	specs, err := decodeEventSpecs(raw)
	if err != nil {
		fail("%v", err)
	}
	if !strings.EqualFold(o.Method, "get") {
		fail("an event type polls a list, so it needs a GET operation")
	}
	if o.EventStream || o.AlwaysFile {
		fail("the operation must answer with JSON")
	}

	events := make([]*MCPEvent, 0, len(specs))
	for _, spec := range specs {
		event, err := newMCPEvent(o, spec)
		if err != nil {
			name := spec.Name
			if name == "" {
				name = "an entry"
			}
			fail("%s: %v", name, err)
		}
		events = append(events, event)
	}
	return events
}

// decodeEventSpecs accepts one entry or a list of them, and rejects a key it
// does not know: a misspelled setting would otherwise be ignored.
func decodeEventSpecs(raw any) ([]eventSpec, error) {
	data, ok := raw.(json.RawMessage)
	if !ok {
		encoded, err := json.Marshal(raw)
		if err != nil {
			return nil, err
		}
		data = encoded
	}
	decode := func(target any) error {
		decoder := json.NewDecoder(strings.NewReader(string(data)))
		decoder.DisallowUnknownFields()
		return decoder.Decode(target)
	}
	var many []eventSpec
	if strings.HasPrefix(strings.TrimSpace(string(data)), "[") {
		if err := decode(&many); err != nil {
			return nil, err
		}
		return many, nil
	}
	var one eventSpec
	if err := decode(&one); err != nil {
		return nil, err
	}
	return []eventSpec{one}, nil
}

func newMCPEvent(o *Operation, spec eventSpec) (*MCPEvent, error) {
	switch {
	case !eventNameFormat.MatchString(spec.Name):
		return nil, fmt.Errorf("name must match %s", eventNameFormat)
	case strings.TrimSpace(spec.Description) == "":
		return nil, fmt.Errorf("a description is required: say what the event is and when it fires")
	case spec.PageSize < 0 || spec.IntervalSeconds < 0:
		return nil, fmt.Errorf("page_size and interval_seconds cannot be negative")
	case spec.PageSize > 0 && spec.LimitParam == "":
		return nil, fmt.Errorf("page_size needs limit_param, the parameter that takes it")
	}
	event := &MCPEvent{
		Name:            spec.Name,
		Title:           spec.Title,
		Description:     spec.Description,
		PageSize:        spec.PageSize,
		Items:           spec.Items,
		ID:              spec.ID,
		Timestamp:       spec.Timestamp,
		Fields:          spec.Fields,
		IntervalSeconds: spec.IntervalSeconds,
	}
	if len(event.ID) == 0 {
		event.ID = []string{"id"}
	}
	for _, path := range append(slices.Clone(event.ID), event.Fields...) {
		if strings.TrimSpace(path) == "" {
			return nil, fmt.Errorf("id and fields entries cannot be empty")
		}
	}

	// Optional parameters are named as the API names them. One a subscriber
	// may set cannot also be fixed.
	optional := map[string]MCPArgRoute{}
	for _, route := range o.MCP.Routes {
		if route.In != "body" && !route.Required && route.Flag != "" {
			optional[route.WireName] = route
		}
	}
	pick := func(setting, name string) (MCPArgRoute, error) {
		route, ok := optional[name]
		if !ok {
			return MCPArgRoute{}, fmt.Errorf("%s names %q, which is not an optional parameter of the operation (have: %s)",
				setting, name, strings.Join(slices.Sorted(maps.Keys(optional)), ", "))
		}
		delete(optional, name)
		return route, nil
	}

	if spec.LimitParam != "" {
		route, err := pick("limit_param", spec.LimitParam)
		if err != nil {
			return nil, err
		}
		event.LimitFlag = route.Flag
	}
	for _, name := range slices.Sorted(maps.Keys(spec.Params)) {
		route, err := pick("params", name)
		if err != nil {
			return nil, err
		}
		literal, err := goScalarLiteral(spec.Params[name])
		if err != nil {
			return nil, fmt.Errorf("params.%s: %w", name, err)
		}
		event.Params = append(event.Params, MCPEventParam{Flag: route.Flag, Value: literal})
	}
	arguments := map[string]bool{}
	for _, name := range spec.Arguments {
		route, err := pick("arguments", name)
		if err != nil {
			return nil, err
		}
		arguments[route.Prop] = true
	}

	for _, route := range o.MCP.Routes {
		if route.In != "body" && (route.Required || arguments[route.Prop]) {
			event.Routes = append(event.Routes, route)
		}
	}
	input, err := eventInputSchema(o.MCP.InputSchema, event.Routes)
	if err != nil {
		return nil, err
	}
	event.InputSchema = input
	payload, err := eventPayloadSchema(o.MCP, event)
	if err != nil {
		return nil, err
	}
	event.PayloadSchema = payload
	return event, nil
}

// goScalarLiteral renders a fixed parameter value as Go source.
func goScalarLiteral(value any) (string, error) {
	switch v := value.(type) {
	case string:
		return strconv.Quote(v), nil
	case bool:
		return strconv.FormatBool(v), nil
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < 1e15 {
			return strconv.FormatInt(int64(v), 10), nil
		}
		return strconv.FormatFloat(v, 'g', -1, 64), nil
	case int:
		return strconv.Itoa(v), nil
	}
	return "", fmt.Errorf("a fixed parameter is a string, a number or a boolean")
}

// eventInputSchema keeps the routed properties of the tool's input schema.
// x-mcp-header is dropped: the server cannot check Mcp-Param-* headers on an
// events request, so it must not ask clients to send them.
func eventInputSchema(toolSchema string, routes []MCPArgRoute) (string, error) {
	var tool struct {
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal([]byte(toolSchema), &tool); err != nil {
		return "", fmt.Errorf("reading the operation's input schema: %w", err)
	}
	properties := map[string]any{}
	var required []string
	for _, route := range routes {
		property := tool.Properties[route.Prop]
		if property == nil {
			property = map[string]any{}
		}
		delete(property, "x-mcp-header")
		properties[route.Prop] = property
		if route.Required {
			required = append(required, route.Prop)
		}
	}
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		sort.Strings(required)
		schema["required"] = required
	}
	return mustCompactJSON(schema), nil
}

// eventPayloadSchema derives the schema of one item from the operation's
// response schema, and checks the event's field names against it where the
// schema lists the item's properties. An operation with no usable response
// schema gives "any object", and the names go unchecked.
func eventPayloadSchema(tool *MCPTool, event *MCPEvent) (string, error) {
	anyObject := `{"type":"object"}`
	if tool.OutputSchema == "" {
		return anyObject, nil
	}
	var response map[string]any
	if err := json.Unmarshal([]byte(tool.OutputSchema), &response); err != nil {
		return "", fmt.Errorf("reading the operation's output schema: %w", err)
	}
	if tool.WrapResult {
		// A non-object body was wrapped as {"result": S} for the tool.
		response, _ = schemaProperties(response)["result"].(map[string]any)
	}
	item, found := eventItemSchema(response, event.Items)
	if !found {
		if event.Items != "" {
			return "", fmt.Errorf("items names %q, which is not an array in the operation's response schema", event.Items)
		}
		return anyObject, nil
	}

	properties := schemaProperties(item)
	if !schemaHasType(item, "object") || len(properties) == 0 {
		if schemaHasType(item, "object") || len(item) == 0 {
			return anyObject, nil
		}
		// A list of scalars: the runtime wraps each value as {"value": ...}.
		return mustCompactJSON(map[string]any{"type": "object", "properties": map[string]any{"value": item}}), nil
	}

	known := strings.Join(slices.Sorted(maps.Keys(properties)), ", ")
	check := func(setting, path string) error {
		first, _, _ := strings.Cut(path, ".")
		if _, ok := properties[first]; !ok {
			return fmt.Errorf("%s names %q, which the item schema does not have (have: %s)", setting, path, known)
		}
		return nil
	}
	for _, path := range event.ID {
		if err := check("id", path); err != nil {
			return "", err
		}
	}
	if event.Timestamp != "" {
		if err := check("timestamp", event.Timestamp); err != nil {
			return "", err
		}
	}
	if len(event.Fields) == 0 {
		return mustCompactJSON(item), nil
	}
	kept := map[string]any{}
	for _, field := range event.Fields {
		if _, ok := properties[field]; !ok {
			return "", fmt.Errorf("fields names %q, which is not a top-level field of the item schema (have: %s)", field, known)
		}
		kept[field] = properties[field]
	}
	projected := map[string]any{"type": "object", "properties": kept}
	if description, ok := item["description"]; ok {
		projected["description"] = description
	}
	return mustCompactJSON(projected), nil
}

// eventItemSchema finds the schema of one item in a response schema, the way
// the runtime finds the items in a response: at the named path, else the
// response itself when it is an array, else its conventional collection key
// or its only array.
func eventItemSchema(response map[string]any, path string) (map[string]any, bool) {
	arrayItems := func(schema map[string]any) (map[string]any, bool) {
		if !schemaHasType(schema, "array") {
			return nil, false
		}
		items, _ := schema["items"].(map[string]any)
		if items == nil {
			items = map[string]any{}
		}
		return items, true
	}
	if path != "" {
		at := response
		for _, key := range strings.Split(path, ".") {
			next, ok := schemaProperties(at)[key].(map[string]any)
			if !ok {
				return nil, false
			}
			at = next
		}
		return arrayItems(at)
	}
	if items, ok := arrayItems(response); ok {
		return items, true
	}
	properties := schemaProperties(response)
	for _, key := range bartolocli.ConventionalCollectionKeys {
		if schema, ok := properties[key].(map[string]any); ok {
			if items, ok := arrayItems(schema); ok {
				return items, true
			}
		}
	}
	var only map[string]any
	arrays := 0
	for _, value := range properties {
		if schema, ok := value.(map[string]any); ok {
			if items, ok := arrayItems(schema); ok {
				only, arrays = items, arrays+1
			}
		}
	}
	return only, arrays == 1
}

func schemaProperties(schema map[string]any) map[string]any {
	properties, _ := schema["properties"].(map[string]any)
	return properties
}

// schemaHasType reports whether a schema's type is, or includes, want. An
// output schema marks a nullable value as ["array", "null"].
func schemaHasType(schema map[string]any, want string) bool {
	switch t := schema["type"].(type) {
	case string:
		return t == want
	case []any:
		return slices.Contains(t, any(want))
	}
	return false
}

// MCPEventTemplate is one event type plus the operation it polls.
type MCPEventTemplate struct {
	Event *MCPEvent
	Op    *Operation
	Group string
}

// includedMCPEvents collects every declared event type, root operations first,
// then groups in order, and rejects a name declared twice. An operation
// hidden from the tool list with x-bartolo-mcp-ignore can still carry events:
// declaring them is the explicit choice.
func (o *OpenAPI) includedMCPEvents() []*MCPEventTemplate {
	var out []*MCPEventTemplate
	seen := map[string]string{}
	add := func(op *Operation) {
		group := ""
		if op.Group != nil {
			group = slug(op.Group.CLIName)
		}
		for _, event := range op.Events {
			where := strings.ToUpper(op.Method) + " " + op.Path
			if other, ok := seen[event.Name]; ok {
				panic(fmt.Errorf("%s: event %q is declared on %s and on %s", extEvents, event.Name, other, where))
			}
			seen[event.Name] = where
			out = append(out, &MCPEventTemplate{Event: event, Op: op, Group: group})
		}
	}
	for _, op := range o.Operations {
		add(op)
	}
	for _, g := range o.Groups {
		for _, op := range g.Operations {
			add(op)
		}
	}
	return out
}

// HasMCPEvents reports whether the generated server offers event types.
func (o *OpenAPI) HasMCPEvents() bool {
	return o.TargetMCP && len(o.includedMCPEvents()) > 0
}

// mcpEventsNeedTime reports whether an event type sets a poll interval, which
// the generated code writes as a time.Duration.
func (o *OpenAPI) mcpEventsNeedTime() bool {
	return slices.ContainsFunc(o.includedMCPEvents(), func(e *MCPEventTemplate) bool { return e.Event.IntervalSeconds > 0 })
}
