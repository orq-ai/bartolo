package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
)

// Discovery meta-tool names.
const (
	searchOperationsTool  = "search_operations"
	describeOperationTool = "describe_operation"
	callReadOperationTool = "call_read_operation"
	callOperationTool     = "call_operation"
)

const (
	defaultSearchLimit = 20
	maxSearchLimit     = 50
	// maxSummaryLength bounds an operation's description in search results.
	maxSummaryLength = 200
)

// DiscoverTools keeps the generated tools that KeepTools leaves out reachable
// instead of dropping them. Four listed meta-tools let a model find any
// model-usable operation (search_operations), read its input schema
// (describe_operation), and run it (call_read_operation for read-only
// operations, call_operation for any). App-only tools (ToolDef.Visibility
// without VisibleToModel) are excluded. A large API stays fully usable while
// the tool list, which the model reads on every turn, stays short. The --groups
// and --read-only filters apply to what the meta-tools can reach.
func DiscoverTools() Option {
	return func(c *config) { c.discover = true }
}

// operationCatalog is the set of operations the meta-tools search and call.
type operationCatalog struct {
	ops []ToolDef // sorted by name

	mu       sync.Mutex
	resolved map[string]*jsonschema.Resolved
}

func newOperationCatalog(defs []ToolDef) *operationCatalog {
	ops := slices.DeleteFunc(slices.Clone(defs), func(d ToolDef) bool { return !d.modelMayUse() })
	sort.Slice(ops, func(i, j int) bool { return ops[i].Name < ops[j].Name })
	return &operationCatalog{ops: ops, resolved: map[string]*jsonschema.Resolved{}}
}

func (c *operationCatalog) find(name string) (ToolDef, bool) {
	i, ok := slices.BinarySearchFunc(c.ops, name, func(d ToolDef, name string) int { return strings.Compare(d.Name, name) })
	if !ok {
		return ToolDef{}, false
	}
	return c.ops[i], true
}

// schema resolves an operation's input schema on first use, so a large catalog
// costs nothing at startup.
func (c *operationCatalog) schema(op ToolDef) (*jsonschema.Resolved, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r, ok := c.resolved[op.Name]; ok {
		return r, nil
	}
	raw := op.InputSchema
	if len(raw) == 0 {
		raw = emptyObjectSchema
	}
	r, err := resolveInputSchema(raw)
	if err != nil {
		return nil, err
	}
	c.resolved[op.Name] = r
	return r, nil
}

func (c *operationCatalog) groups() []string {
	var groups []string
	for _, op := range c.ops {
		if op.Group != "" && !slices.Contains(groups, op.Group) {
			groups = append(groups, op.Group)
		}
	}
	sort.Strings(groups)
	return groups
}

// discoveryTools builds the meta-tools over catalog.
func discoveryTools(defs []ToolDef) []ToolDef {
	c := newOperationCatalog(defs)
	scope := fmt.Sprintf("this API's %d operations", len(c.ops))
	if groups := c.groups(); len(groups) > 0 {
		if names := strings.Join(groups, ", "); len(names) <= 1024 {
			scope += " (groups: " + names + ")"
		}
	}
	return []ToolDef{
		{
			Name:  searchOperationsTool,
			Title: "Search API operations",
			Description: "Search " + scope + ". Only the most common operations are listed as tools; " +
				"the rest are found here. Matches query words against operation names, titles, and " +
				"descriptions. With no query or group, lists the groups. Then call describe_operation " +
				"for an operation's arguments.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"query":{"type":"string","description":"Words to match, e.g. \"list datasets\"."},` +
				`"group":{"type":"string","description":"Group name from a search with no arguments. Combine with query to narrow the matches."},` +
				`"limit":{"type":"integer","minimum":1,"maximum":50,"default":20,"description":"Page size for matching operations. Group counts are unpaged."},` +
				`"offset":{"type":"integer","minimum":0,"description":"Skip this many matches. Use next_offset from the previous page."}},` +
				`"additionalProperties":false}`),
			ReadOnly:     true,
			Idempotent:   true,
			OutputSchema: searchOutputSchema,
			Handler:      c.search,
		},
		{
			Name:  describeOperationTool,
			Title: "Describe an API operation",
			Description: "Return an operation's description, annotations, and the JSON Schema of the " +
				"arguments to pass to call_read_operation or call_operation.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"name":{"type":"string","description":"Operation name from search_operations."}},` +
				`"required":["name"],"additionalProperties":false}`),
			ReadOnly:     true,
			Idempotent:   true,
			OutputSchema: describeOutputSchema,
			Handler:      c.describe,
		},
		{
			Name:  callReadOperationTool,
			Title: "Call a read-only API operation",
			Description: "Fetch data with an operation marked read_only by search_operations. " +
				"Check describe_operation for its input and result fields. This tool refuses writes.",
			InputSchema:   callOperationSchema,
			OutputSchema:  callOutputSchema,
			dynamicResult: true,
			ReadOnly:      true,
			OpenWorld:     slices.ContainsFunc(c.ops, func(op ToolDef) bool { return op.ReadOnly && op.OpenWorld }),
			Handler:       c.callReadOnly,
		},
		{
			Name:  callOperationTool,
			Title: "Call an API operation",
			Description: "Run an operation and return its result as documented by describe_operation. " +
				"Check the operation's side effects first. It may change or delete data, incur charges or " +
				"contact external services. Prefer call_read_operation for reads. Do not retry writes automatically.",
			InputSchema:   callOperationSchema,
			OutputSchema:  callOutputSchema,
			dynamicResult: true,
			Destructive:   true,
			OpenWorld:     slices.ContainsFunc(c.ops, func(op ToolDef) bool { return op.OpenWorld }),
			Handler:       c.call,
		},
	}
}

const operationFields = `
	"name":{"type":"string","description":"Exact API operation name to look up or invoke."},
	"title":{"type":"string","description":"Human-readable operation label."},
	"group":{"type":"string","description":"API group for narrowing future searches."},
	"description":{"type":"string","description":"Purpose and usage guidance. Search summaries may be shortened."},
	"read_only":{"type":"boolean","description":"Whether the operation leaves stored data unchanged."},
	"destructive":{"type":"boolean","description":"Whether the operation can overwrite data or have irreversible effects."},
	"open_world":{"type":"boolean","description":"Whether the operation can interact with external systems."},
	"idempotent":{"type":"boolean","description":"Whether repeating the request has the same effect as one call."}`

var searchOutputSchema = json.RawMessage(`{
	"type":"object","required":["total"],
	"properties":{
		"groups":{"type":"array","description":"Available groups when no query or group is provided.",
			"items":{"type":"object","required":["group","operations"],"properties":{
				"group":{"type":"string","description":"Exact group name for a filtered search."},
				"operations":{"type":"integer","description":"Number of visible operations in this group."}
			}}},
		"operations":{"type":"array","description":"Matching summaries in relevance order.",
			"items":{"type":"object","required":["name","read_only","destructive","open_world","idempotent"],
			"properties":{` + operationFields + `}}},
		"total":{"type":"integer","description":"Number of matches across all pages."},
		"hint":{"type":"string","description":"How to narrow the search."},
		"next_offset":{"type":"integer","description":"Offset of the next page, when more matches exist."}
	}
}`)

var describeOutputSchema = json.RawMessage(`{
	"type":"object","required":["name","input_schema","read_only","destructive","open_world","idempotent"],
	"properties":{
		` + operationFields + `,
		"input_schema":{"type":"object","description":"JSON Schema of the operation arguments."},
		"output_schema":{"type":"object","description":"JSON Schema of the operation result when the API declares one."}
	}
}`)

var callOperationSchema = json.RawMessage(`{"type":"object","properties":{` +
	`"name":{"type":"string","description":"Use the exact name from search_operations. Inspect its behavior with describe_operation first."},` +
	`"arguments":{"type":"object","description":"Supply the fields in describe_operation's input_schema. Omit for a call without parameters."}},` +
	`"required":["name"],"additionalProperties":false}`)

var callOutputSchema = json.RawMessage(`{
	"type":"object",
	"description":"Fields depend on the selected operation. Use describe_operation for its output_schema. Success without a response body produces an empty object.",
	"properties":{"result":{"description":"The returned value for an array or scalar response. Object responses keep their original fields."}},
	"additionalProperties":true
}`)

// operationSummary is one search result.
type operationSummary struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Group       string `json:"group,omitempty"`
	Description string `json:"description,omitempty"`
	ReadOnly    bool   `json:"read_only"`
	Destructive bool   `json:"destructive"`
	OpenWorld   bool   `json:"open_world"`
	Idempotent  bool   `json:"idempotent"`
}

func summarize(op ToolDef) operationSummary {
	desc := strings.TrimSpace(strings.TrimPrefix(op.Description, op.Title+"\n\n"))
	if i := strings.Index(desc, "\n"); i >= 0 {
		desc = desc[:i]
	}
	if r := []rune(desc); len(r) > maxSummaryLength {
		desc = string(r[:maxSummaryLength]) + "…"
	}
	return operationSummary{
		Name:        op.Name,
		Title:       op.Title,
		Group:       op.Group,
		Description: desc,
		ReadOnly:    op.ReadOnly,
		Destructive: op.Destructive,
		OpenWorld:   op.OpenWorld,
		Idempotent:  op.Idempotent,
	}
}

func (c *operationCatalog) search(_ context.Context, args map[string]any) (any, error) {
	query, _ := args["query"].(string)
	group, _ := args["group"].(string)
	limit := defaultSearchLimit
	if n, ok := args["limit"].(float64); ok {
		limit = min(max(int(n), 1), maxSearchLimit)
	}

	if strings.TrimSpace(query) == "" && group == "" {
		return c.groupCounts(), nil
	}

	matches := c.match(strings.Fields(strings.ToLower(query)), group)
	total := len(matches)
	start := 0
	if offset, ok := args["offset"].(float64); ok {
		start = int(min(max(offset, 0), float64(total)))
	}
	end := min(start+limit, total)
	matches = matches[start:end]
	results := make([]operationSummary, len(matches))
	for i, op := range matches {
		results[i] = summarize(op)
	}
	out := map[string]any{"operations": results, "total": total}
	if end < total {
		out["next_offset"] = end
	}
	return out, nil
}

func (c *operationCatalog) groupCounts() map[string]any {
	counts := map[string]int{}
	for _, op := range c.ops {
		counts[op.Group]++
	}
	groups := make([]map[string]any, 0, len(counts))
	for _, name := range c.groups() {
		groups = append(groups, map[string]any{"group": name, "operations": counts[name]})
	}
	return map[string]any{
		"groups": groups,
		"total":  len(c.ops),
		"hint":   "Search with a query or a group to list operations.",
	}
}

// match ranks operations by how many query words they contain, a word in the
// name counting double; ties keep name order.
func (c *operationCatalog) match(words []string, group string) []ToolDef {
	type scored struct {
		op    ToolDef
		score int
	}
	var hits []scored
	for _, op := range c.ops {
		if group != "" && op.Group != group {
			continue
		}
		score := matchScore(op, words)
		if len(words) == 0 || score > 0 {
			hits = append(hits, scored{op, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]ToolDef, len(hits))
	for i, h := range hits {
		out[i] = h.op
	}
	return out
}

func matchScore(op ToolDef, words []string) int {
	name := strings.ToLower(op.Name)
	text := strings.ToLower(op.Title + " " + op.Description + " " + op.Group)
	score := 0
	for _, w := range words {
		switch {
		case strings.Contains(name, w):
			score += 2
		case strings.Contains(text, w):
			score++
		}
	}
	return score
}

func (c *operationCatalog) describe(_ context.Context, args map[string]any) (any, error) {
	op, err := c.lookup(args)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"name":        op.Name,
		"title":       op.Title,
		"group":       op.Group,
		"description": op.Description,
		"read_only":   op.ReadOnly,
		"destructive": op.Destructive,
		"idempotent":  op.Idempotent,
		"open_world":  op.OpenWorld,
		"input_schema": func() json.RawMessage {
			if len(op.InputSchema) == 0 {
				return emptyObjectSchema
			}
			return op.InputSchema
		}(),
	}
	if len(op.OutputSchema) > 0 {
		out["output_schema"] = op.OutputSchema
	}
	return out, nil
}

func (c *operationCatalog) callReadOnly(ctx context.Context, args map[string]any) (any, error) {
	op, err := c.lookup(args)
	if err != nil {
		return nil, err
	}
	if !op.ReadOnly {
		return nil, fmt.Errorf("%s is not read-only; use %s", op.Name, callOperationTool)
	}
	opArgs, _ := args["arguments"].(map[string]any)
	return c.invoke(ctx, op, opArgs)
}

func (c *operationCatalog) call(ctx context.Context, args map[string]any) (any, error) {
	op, err := c.lookup(args)
	if err != nil {
		return nil, err
	}
	opArgs, _ := args["arguments"].(map[string]any)
	return c.invoke(ctx, op, opArgs)
}

// invoke validates the arguments against the operation's own schema, as a
// listed tool would, before running it.
func (c *operationCatalog) invoke(ctx context.Context, op ToolDef, opArgs map[string]any) (any, error) {
	if opArgs == nil {
		opArgs = map[string]any{}
	}
	schema, err := c.schema(op)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op.Name, err)
	}
	if err := validateArguments(op.Name, schema, opArgs); err != nil {
		return nil, err
	}
	out, err := op.Handler(ctx, opArgs)
	// Apps are not reachable this way, so a ToolResult's metadata has no reader.
	value, _ := splitResult(out)
	return value, err
}

func (c *operationCatalog) lookup(args map[string]any) (ToolDef, error) {
	name, _ := args["name"].(string)
	if name == "" {
		return ToolDef{}, errors.New("name is required")
	}
	op, ok := c.find(name)
	if !ok {
		return ToolDef{}, fmt.Errorf("no operation named %q; search the available operations first", name)
	}
	return op, nil
}
