package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the actual entry point. Returning a Cobra error alone does not set
// the process exit code used by CI.
func TestSDKDiffExitCode(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bartolo")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	spec := `openapi: 3.1.0
info: {title: Test, version: "1"}
paths:
  /things:
    get: {operationId: list, responses: {"200": {description: OK}}}
`
	old, updated := filepath.Join(dir, "old.yaml"), filepath.Join(dir, "new.yaml")
	if err := os.WriteFile(old, []byte(spec), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(updated, []byte(strings.Replace(spec, "list", "all", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		exit int
		want string
	}{
		{name: "report only", args: []string{old, updated}, want: "version bump: major"},
		{name: "breaking", args: []string{old, updated, "--fail-on-breaking"}, exit: 1, want: "version bump: major"},
		{name: "unchanged", args: []string{old, old, "--fail-on-breaking"}, want: "version bump: none"},
		{name: "missing", args: []string{old, filepath.Join(dir, "missing.yaml")}, exit: 1, want: "missing.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"sdk", "diff"}, tc.args...)
			out, err := exec.Command(bin, args...).CombinedOutput()
			var exit *exec.ExitError
			code := 0
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if code != tc.exit || !strings.Contains(string(out), tc.want) {
				t.Fatalf("exit %d, output %q, want exit %d and %q", code, out, tc.exit, tc.want)
			}
		})
	}
}
