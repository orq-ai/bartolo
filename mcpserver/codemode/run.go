// Package codemode supplies the optional JavaScript executor for generated
// MCP servers. It deliberately imports only the interpreter, not its standard
// library, module loaders, debugger or JIT.
package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	quickjs "github.com/go-quickjs/go-quickjs"
)

const maxJSONBytes = 256 << 10

// Run evaluates a function body in a fresh runtime. The host supplies the
// deadline and the only capability, a synchronous operation dispatcher.
// JSON strings keep Go objects and credentials out of the JavaScript realm.
func Run(ctx context.Context, code string, call func(string, map[string]any) (any, error)) (json.RawMessage, error) {
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("code execution requires a deadline")
	}
	rt := quickjs.New(
		quickjs.WithoutCodeGeneration(),
		quickjs.WithMemoryLimit(16<<20),
		quickjs.WithMaxCallDepth(256),
		quickjs.WithStackSize(1<<15),
		quickjs.WithLocale("en-US"),
	)
	defer rt.Close()
	rt.SetCanBlock(false)
	rt.SetTimeZone(time.UTC)

	// Capture the original JSON functions before any script runs. Even if a
	// script calls the bridge directly, the Go side checks every argument.
	run, err := rt.EvalContext(ctx, `(() => {
		"use strict";
		const {parse, stringify} = JSON;
		return async (fn, dispatch) => {
			const call = (name, args = {}) => parse(dispatch(name, stringify(args)));
			return stringify(await fn(call));
		};
	})()`)
	if err != nil {
		return nil, scriptError(ctx, err)
	}
	fn, err := rt.EvalContext(ctx, "(async function(call) {\n\"use strict\";\n"+code+"\n})")
	if err != nil {
		return nil, scriptError(ctx, err)
	}
	promise, err := run.CallContext(ctx, fn, func(name, raw quickjs.Value) (string, error) {
		if !name.IsString() || len(name.String()) > 128 || !raw.IsString() {
			return "", errors.New("use call(name, arguments) with an operation name and a JSON object")
		}
		input := raw.String()
		if len(input) > maxJSONBytes {
			return "", errors.New("operation arguments exceed 256 KiB; pass fewer items")
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(input), &args); err != nil || args == nil {
			return "", errors.New("operation arguments must be a JSON object")
		}
		out, err := call(name.String(), args)
		if err != nil {
			return "", err
		}
		data, err := json.Marshal(out)
		if err != nil {
			return "", errors.New("the operation did not return JSON")
		}
		if len(data) > maxJSONBytes {
			return "", errors.New("operation result exceeds 256 KiB; narrow the request")
		}
		return string(data), nil
	})
	if err != nil {
		return nil, scriptError(ctx, err)
	}
	v, err := promise.Await(ctx)
	if err != nil {
		return nil, scriptError(ctx, err)
	}
	if !v.IsString() {
		return nil, errors.New("use return to provide a JSON value from the script")
	}
	out := v.String()
	if len(out) > maxJSONBytes {
		return nil, errors.New("script result exceeds 256 KiB; return fewer fields or rows")
	}
	if !json.Valid([]byte(out)) {
		return nil, errors.New("the script must return a JSON value")
	}
	return json.RawMessage(out), nil
}

func scriptError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("script stopped: %w", ctx.Err())
	}
	if errors.Is(err, quickjs.ErrMemoryLimit) {
		return errors.New("script exceeded its memory budget; process less data at once")
	}
	if errors.Is(err, quickjs.ErrNeverSettles) {
		return errors.New("script did not finish; check for unresolved promises or reduce the data to fit the memory budget")
	}
	if errors.Is(err, quickjs.ErrInternal) {
		return errors.New("the JavaScript runtime could not complete the script")
	}
	message, _, _ := strings.Cut(err.Error(), "\n")
	return fmt.Errorf("JavaScript: %.512s", message)
}
