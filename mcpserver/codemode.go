package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// CodeExecutor evaluates a JavaScript function body with a request-scoped
// operation callback. Only JSON values cross the interpreter boundary.
type CodeExecutor func(ctx context.Context, code string, call func(string, map[string]any) (any, error)) (json.RawMessage, error)

// WithCodeMode adds --mode and --code-mode to Command. Generated servers pass
// codemode.Run when mcp.code_mode is enabled or mcp.mode selects code or both.
func WithCodeMode(run CodeExecutor) Option {
	return func(cfg *config) { cfg.executor = run }
}

const codeInstructions = "Code mode is active. Only search and execute are listed. Search by keyword, then by exact name for the input schema and side effects. Run JavaScript with execute and return only the data you need."

const (
	maxCodeCalls    = 8
	maxCodeRuntimes = 4
	codeTimeout     = 15 * time.Second
	maxCodeBytes    = 16 << 10
)

var codeSearchInput = json.RawMessage(`{
	"type":"object","additionalProperties":false,
	"properties":{
		"name":{"type":"string","minLength":1,"maxLength":128,"description":"Use a name from operations on its own to fetch argument and result schemas and behavior flags."},
		"query":{"type":"string","maxLength":256,"description":"Words to match in operation names, groups or documentation. Combine with group to narrow results."},
		"group":{"type":"string","maxLength":128,"description":"Restrict matches to an API group returned by an empty search."},
		"limit":{"type":"integer","minimum":1,"maximum":50,"default":20,"description":"Page size for operation summaries. Group counts are unpaged."},
		"offset":{"type":"integer","minimum":0,"description":"Skip this many matches. Use next_offset from the previous page."}
	}
}`)

var codeSearchOutput = json.RawMessage(`{"type":"object","anyOf":[` + string(searchOutputSchema) + "," + string(describeOutputSchema) + "]}")

func codeTools(defs []ToolDef, run CodeExecutor) ([]ToolDef, error) {
	if run == nil {
		return nil, errors.New("code mode needs a JavaScript executor")
	}
	c := newOperationCatalog(defs)
	if len(c.ops) == 0 {
		return nil, errors.New("no operations available for code mode; check --tools, --groups and --read-only, and that not every remaining tool is app-only")
	}
	readOnly := !slices.ContainsFunc(c.ops, func(op ToolDef) bool { return !op.ReadOnly })
	properties := map[string]any{
		"code": map[string]any{
			"type": "string", "minLength": 1, "maxLength": maxCodeBytes,
			"description": `Async JavaScript function body, up to 16 KiB of UTF-8. Use a name and arguments from search, e.g. return await call("operation_name", {}). Return a JSON value explicitly. Limit each call's arguments, its response and the final result to 256 KiB each.`,
		},
	}
	description := fmt.Sprintf("Combine or filter API results in JavaScript with up to %d sequential calls in %s. "+
		"Use await call(name, arguments) for each operation found with search. The return value appears under result. "+
		"Scripts have no direct network, filesystem, imports or credentials.", maxCodeCalls, codeTimeout)
	if readOnly {
		description += " Only read-only operations are available."
	} else {
		properties["write_operations"] = map[string]any{
			"type": "array", "items": map[string]any{"type": "string", "minLength": 1, "maxLength": 128},
			"maxItems":    maxCodeCalls,
			"description": "Omit for reads. For each approved operation with read_only false, list its exact name from search once. A loop can run the same write more than once. Confirm all iterations first.",
		}
		description += " Writes require explicit write_operations. They may change or delete data, incur charges or contact external services. Earlier calls cannot be rolled back on error. Do not retry writes automatically."
	}
	input, err := json.Marshal(map[string]any{
		"type": "object", "properties": properties, "required": []string{"code"}, "additionalProperties": false,
	})
	if err != nil {
		return nil, err
	}
	return []ToolDef{
		{
			Name: "search", Title: "Search API operations",
			Description: fmt.Sprintf("Find API operations before calling execute. Search across %d operations by keyword or group for paginated summaries. "+
				"Omit arguments for group counts. Pass name alone for one operation's schemas and side effects. This lookup runs no API calls.", len(c.ops)),
			ReadOnly: true, Idempotent: true, InputSchema: codeSearchInput, OutputSchema: codeSearchOutput,
			Handler: func(ctx context.Context, args map[string]any) (any, error) {
				if _, ok := args["name"]; ok {
					if len(args) != 1 {
						return nil, errors.New("use name alone for an exact lookup, or query and group to search")
					}
					return c.describe(ctx, args)
				}
				return c.search(ctx, args)
			},
		},
		{
			Name: "execute", Title: "Run JavaScript against API operations",
			Description: description,
			ReadOnly:    readOnly,
			Destructive: slices.ContainsFunc(c.ops, func(op ToolDef) bool { return op.Destructive }),
			OpenWorld:   slices.ContainsFunc(c.ops, func(op ToolDef) bool { return op.OpenWorld }),
			InputSchema: input,
			OutputSchema: json.RawMessage(`{"type":"object","properties":{"result":{
				"type":["object","array","string","number","boolean","null"],
				"description":"The script's return value. For example, return {count: 3} produces a result object with count equal to 3. Returning a call directly preserves that operation's output shape from search."}},
				"required":["result"],"additionalProperties":false}`),
			Handler: c.executeCode(run),
		},
	}, nil
}

func (c *operationCatalog) executeCode(run CodeExecutor) ToolHandler {
	// Bound simultaneous runtimes independently of the size of the API.
	slots := make(chan struct{}, maxCodeRuntimes)
	return func(ctx context.Context, args map[string]any) (any, error) {
		code, _ := args["code"].(string)
		if strings.TrimSpace(code) == "" || len(code) > maxCodeBytes {
			return nil, errors.New("provide a non-empty JavaScript function body of at most 16 KiB")
		}
		writes := make(map[string]bool)
		names, _ := args["write_operations"].([]any)
		for _, raw := range names {
			name, _ := raw.(string)
			// Some clients accept uniqueItems without enforcing it. Check the
			// whole declaration here before starting JavaScript or making calls.
			if writes[name] {
				return nil, errors.New("duplicate name in write_operations, list each approved operation only once")
			}
			op, ok := c.find(name)
			if !ok || op.ReadOnly {
				return nil, fmt.Errorf("%q is not an available write operation; check search before listing writes", name)
			}
			writes[name] = true
		}

		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			return nil, errors.New("all code execution slots are busy; no operations ran")
		}
		ctx, cancel := context.WithTimeout(ctx, codeTimeout)
		defer cancel()
		calls := 0
		result, err := run(ctx, code, func(name string, arguments map[string]any) (any, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			calls++
			if calls > maxCodeCalls {
				return nil, fmt.Errorf("a script can call at most %d operations", maxCodeCalls)
			}
			op, ok := c.find(name)
			if !ok {
				return nil, fmt.Errorf("operation %q is unavailable; use search to find a permitted name", name)
			}
			if !op.ReadOnly && !writes[name] {
				return nil, fmt.Errorf("%s is a write; confirm the action with the user and include its name in write_operations", name)
			}
			return c.invoke(ctx, op, arguments)
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"result": result}, nil
	}
}
