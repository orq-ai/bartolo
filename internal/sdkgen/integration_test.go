//go:build integration

package sdkgen

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestGeneratedModules compiles self-contained output outside the Bartolo
// module. No dependency or network access should be needed by a generated SDK.
func TestGeneratedModules(t *testing.T) {
	type testModule struct {
		name, spec string
		files      []string
	}
	tests := []testModule{
		{name: "fixture", spec: fixture, files: []string{"custom.go", "client_test.go"}},
		{name: "orq", spec: "../../testdata/orq/openapi.json", files: []string{"orq_test.go"}},
		{name: "formats", spec: "testdata/formats.yaml", files: []string{"formats_test.go"}},
	}
	if path := os.Getenv("BARTOLO_SDK_SPEC"); path != "" {
		tests = append(tests, testModule{name: "external", spec: path})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			c := DefaultConfig("demo")
			c.Languages.Go.Module = "example.com/" + tc.name
			c.Languages.Go.Output = dir
			plan := prepare(t, c, tc.spec)
			if err := plan.Write(); err != nil {
				t.Fatal(err)
			}
			manual := map[string][]byte{}
			for _, file := range tc.files {
				data, err := os.ReadFile(filepath.Join("testdata", file))
				if err != nil {
					t.Fatal(err)
				}
				manual[file] = data
				if err := os.WriteFile(filepath.Join(dir, file), data, 0644); err != nil {
					t.Fatal(err)
				}
			}
			// A second render must remain deterministic, and a handwritten
			// extension must still build after regenerating its service.
			again := prepare(t, c, tc.spec)
			for name, expected := range plan.files {
				if !bytes.Equal(again.files[name], expected) {
					t.Fatalf("%s changed between renders", name)
				}
			}
			if err := again.Write(); err != nil {
				t.Fatal(err)
			}
			for name, want := range manual {
				if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(got, want) {
					t.Fatalf("changed hand-written file %s: %v", name, err)
				}
			}
			args := []string{"test", "-count=1", "-timeout=60s", "./..."}
			if len(tc.files) > 0 && os.Getenv("BARTOLO_SDK_RACE") == "1" {
				args = append([]string{"test", "-race"}, args[1:]...)
			}
			for _, params := range [][]string{args, {"vet", "./..."}} {
				cmd := exec.CommandContext(t.Context(), "go", params...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("go %v: %v\n%s", params, err, out)
				}
			}
		})
	}
}
