package codemode

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	for _, test := range []struct {
		name, code, want, err string
	}{
		{"chain", `const one = await call("echo", {id: 42}); return (await call("echo", one)).id;`, `42`, ""},
		{"null", `return null;`, "null", ""},
		{"no return", `const x = 1;`, "", "use return"},
		{"no environment", `return [typeof require, typeof process, typeof fetch, typeof setTimeout, typeof WebAssembly];`, `["undefined","undefined","undefined","undefined","undefined"]`, ""},
		{"no eval", `return eval("1 + 1");`, "", "JavaScript"},
		{"no modules", `return await import("fs");`, "", "JavaScript"},
		{"no block", `return Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0);`, "", "JavaScript"},
		{"no forgotten arguments", `return call("echo")`, `{}`, ""},
		{"invalid arguments", `return call("echo",null)`, "", "JSON object"},
		{"not an object", `return call("echo",[])`, "", "JSON object"},
		{"bad name", `return call(4)`, "", "operation name"},
		{"invalid source", `return 4+;`, "", "JavaScript"},
		{"input cap", `return call("echo",{x:"a".repeat(262145)})`, "", "arguments exceed"},
		{"operation cap", `return call("huge")`, "", "operation result exceeds"},
		{"output cap", `return "a".repeat(262145)`, "", "script result exceeds"},
		{"memory cap", `return new ArrayBuffer(32 * 1024 * 1024)`, "", "memory budget"},
		{"error", `return call("fail")`, "", "permission denied"},
		{"isolation", `globalThis.secret = 42; return true`, "true", ""},
		{"fresh runtime", `return typeof globalThis.secret`, `"undefined"`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			out, err := Run(ctx, test.code, func(name string, args map[string]any) (any, error) {
				switch name {
				case "huge":
					return strings.Repeat("x", maxJSONBytes+1), nil
				case "fail":
					return nil, errors.New("permission denied")
				}
				return args, nil
			})
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Fatalf("got %s, %v; want error containing %q", out, err, test.err)
				}
			} else if err != nil || string(out) != test.want {
				t.Fatalf("got %s, %v; want %s", out, err, test.want)
			}
		})
	}
}

func TestRunRequiresAndHonorsDeadline(t *testing.T) {
	if _, err := Run(context.Background(), "return 1", nil); err == nil {
		t.Error("accepted a missing deadline")
	}
	for _, code := range []string{
		`while (true) {}`,
		`await Promise.resolve(); while (true) {}`,
		`return {toJSON(){while(true){}}}`,
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		_, err := Run(ctx, code, nil)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: got %v, want deadline", code, err)
		}
	}
}
