package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGenerateNestedGroupsBuildsAndRegistersParents generates a CLI from a spec
// with list-valued groups and runs it: the parent that has operations of its
// own, the implicit parent that has none, and a string group with spaces that
// must stay a single top-level command.
func TestGenerateNestedGroupsBuildsAndRegistersParents(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping build test in short mode")
	}

	repoRoot, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}

	spec := `openapi: 3.0.3
info: {title: Nested Groups API, version: "1"}
servers: [{url: "https://api.example.com"}]
paths:
  /insights:
    get:
      operationId: listInsights
      x-bartolo-group: insights
      responses: {"200": {description: ok}}
  /insights/runs:
    get:
      operationId: listInsightRuns
      x-bartolo-group: [insights, runs]
      responses: {"200": {description: ok}}
  /reports/exports:
    get:
      operationId: listReportExports
      x-bartolo-group: [reports, exports]
      responses: {"200": {description: ok}}
  /human:
    get:
      operationId: listHumanEvals
      x-bartolo-group: Human Evals
      responses: {"200": {description: ok}}
`
	specPath := filepath.Join(t.TempDir(), "openapi.yaml")
	if err := os.WriteFile(specPath, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir tempdir: %v", err)
	}
	defer os.Chdir(repoRoot)

	config := &ProjectConfig{
		AppName:             "nestedgroups",
		AppVersion:          "0.1.0",
		ModulePath:          "github.com/acme/nestedgroups",
		BartoloReplacePath:  repoRoot,
		BartoloVersion:      bartoloVersion,
		EnvPrefix:           "NESTEDGROUPS",
		SerializationFormat: "json",
		Targets:             []string{targetCLI},
	}
	if err := writeProjectScaffold(config, false); err != nil {
		t.Fatalf("writeProjectScaffold: %v", err)
	}
	if err := generateFromSpec(specPath); err != nil {
		t.Fatalf("generateFromSpec: %v", err)
	}

	for _, file := range []string{"insights_commands.go", "insights-runs_commands.go", "reports_commands.go", "reports-exports_commands.go", "human-evals_commands.go"} {
		if _, err := os.Stat(filepath.Join(tmp, "cli", "generated", file)); err != nil {
			t.Errorf("expected generated %s: %v", file, err)
		}
	}

	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = tmp
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s", err, out)
	}

	cliPath := filepath.Join(tmp, "nestedgroups")
	build := exec.Command("go", "build", "-o", cliPath, "./cmd/nestedgroups")
	build.Dir = tmp
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build generated CLI: %v\n%s", err, out)
	}

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--help"}, "human-evals"},
		{[]string{"insights", "--help"}, "runs"},
		{[]string{"reports", "--help"}, "exports"},
		{[]string{"insights", "runs", "--help"}, "insights runs"},
	} {
		run := exec.Command(cliPath, tt.args...)
		run.Dir = tmp
		out, err := run.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(tt.args, " "), err, out)
		}
		if !strings.Contains(string(out), tt.want) {
			t.Errorf("%s: output does not mention %q:\n%s", strings.Join(tt.args, " "), tt.want, out)
		}
	}
}
