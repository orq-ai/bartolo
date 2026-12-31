package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func skillMD(name string) string {
	return "---\nname: " + name + "\ndescription: Use when testing " + name + ".\n---\n\n# " + name + "\n"
}

// skillsProject moves the test into a project with the given files and an mcp
// block that takes its skills from dir.
func skillsProject(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	config, err := json.Marshal(map[string]any{
		"app_name": "acme", "cli": map[string]any{},
		"mcp": map[string]any{"skills": map[string]any{"dir": dir}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFiles(t, map[string]string{projectConfigFilename: string(config), "api.json": targetsMatrixSpec})
	writeTestFiles(t, files)
}

func writeTestFiles(t *testing.T, files map[string]string) {
	t.Helper()
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMCPSkillsGenerate(t *testing.T) {
	skillsProject(t, "agent/skills", map[string]string{
		"agent/skills/orders/SKILL.md":         skillMD("orders"),
		"agent/skills/orders/scripts/check.go": "package main // import \"nowhere.example/missing\"\n",
		"agent/skills/orders/_notes.md":        "kept",
		"agent/skills/orders/.env":             "TOKEN=secret",
		"agent/skills/.git/HEAD":               "x",
		"agent/skills/README.md":               "belongs to no skill",
		"agent/skills/go.mod":                  "module example.com/skills",
		"agent/skills/refunds/SKILL.md":        skillMD("refunds"),
	})
	if err := generateFromSpec("api.json"); err != nil {
		t.Fatal(err)
	}
	generated := filepath.Join("cli", "generated", embeddedSkillsDir)
	assertFileContains(t, filepath.Join(generated, "orders", "SKILL.md"), "name: orders")
	assertFileContains(t, filepath.Join(generated, "orders", "scripts", "check.go"), "nowhere.example")
	assertFileContains(t, filepath.Join(generated, "orders", "_notes.md"), "kept")
	for _, unserved := range []string{"orders/.env", ".git", "README.md", "go.mod"} {
		if fileExists(t, filepath.Join(generated, unserved)) {
			t.Errorf("%s was copied", unserved)
		}
	}
	assertFileContains(t, "cli/generated/mcp_tools.go", "//go:embed all:"+embeddedSkillsDir+"\n")
	assertFileContains(t, "cli/generated/mcp_tools.go", "mcpskills.Add(mcpSkills()),")

	// The rewritten config keeps the block and gains none of the content.
	config, err := loadProjectConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.MCP.Skills == nil || config.MCP.Skills.Dir != "agent/skills" {
		t.Fatalf("skills block after generate = %+v", config.MCP.Skills)
	}
	data, err := json.Marshal(config.MCP)
	if err != nil || string(data) != `{"skills":{"dir":"agent/skills"}}` {
		t.Errorf("mcp block = %s, %v", data, err)
	}

	// A removed skill disappears from the copy on the next generate.
	if err := os.RemoveAll("agent/skills/refunds"); err != nil {
		t.Fatal(err)
	}
	if err := generateFromSpec("api.json"); err != nil {
		t.Fatal(err)
	}
	if fileExists(t, filepath.Join(generated, "refunds")) || !fileExists(t, filepath.Join(generated, "orders", "SKILL.md")) {
		t.Error("the copy does not match the directory after removing a skill")
	}
}

// A path outside the project is allowed, as for every other path in the file.
func TestMCPSkillsDirOutsideProject(t *testing.T) {
	outside := t.TempDir()
	skillsProject(t, outside, map[string]string{filepath.Join(outside, "orders", "SKILL.md"): skillMD("orders")})
	if err := generateFromSpec("api.json"); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, filepath.Join("cli", "generated", embeddedSkillsDir, "orders", "SKILL.md"), "name: orders")
}

// needsCaseSensitivity skips a case whose files are one file on this disk.
func needsCaseSensitivity(t *testing.T) {
	if fileExists(t, "SKILLS") {
		t.Skip("the file system ignores case")
	}
}

func TestMCPSkillsErrors(t *testing.T) {
	good := map[string]string{"skills/orders/SKILL.md": skillMD("orders")}
	for name, tc := range map[string]struct {
		dir   string
		files map[string]string
		setup func(*testing.T)
		want  []string
	}{
		"no dir":       {dir: "", want: []string{"mcp.skills.dir is required"}},
		"missing dir":  {dir: "skills", want: []string{`"skills"`, "no such file"}},
		"dir is file":  {dir: "skills", files: map[string]string{"skills": "x"}, want: []string{"not a directory"}},
		"no skills":    {dir: "skills", files: map[string]string{"skills/README.md": "x"}, want: []string{"no skills found"}},
		"is one skill": {dir: "skills/orders", files: good, want: []string{"at the root belongs to no skill"}},
		"name mismatch": {dir: "skills", files: map[string]string{"skills/orders/SKILL.md": skillMD("refunds")},
			want: []string{"orders", "refunds"}},
		"duplicate name": {dir: "skills", files: map[string]string{"skills/a/orders/SKILL.md": skillMD("orders"), "skills/b/orders/SKILL.md": skillMD("orders")},
			want: []string{`duplicate skill name "orders"`}},
		"misspelled file": {dir: "skills", files: map[string]string{"skills/orders/skill.md": skillMD("orders")},
			want: []string{"orders", "SKILL.md"}},
		"file case collision": {dir: "skills", files: map[string]string{"skills/orders/SKILL.md": skillMD("orders"), "skills/orders/Foo.md": "x", "skills/orders/foo.md": "y"},
			want: []string{`"orders/Foo.md"`, `"orders/foo.md"`, "case-insensitive file name collision"}, setup: needsCaseSensitivity},
		"directory case collision": {dir: "skills", files: map[string]string{"skills/orders/SKILL.md": skillMD("orders"), "skills/orders/Docs/a.md": "x", "skills/orders/docs/b.md": "y"},
			want: []string{`"orders/Docs"`, `"orders/docs"`, "case-insensitive file name collision"}, setup: needsCaseSensitivity},
		"vendor directory": {dir: "skills", files: map[string]string{"skills/orders/SKILL.md": skillMD("orders"), "skills/orders/vendor/lib/a.md": "x"},
			want: []string{`"orders/vendor/lib/a.md"`, "vendor directory"}},
		"no frontmatter": {dir: "skills", files: map[string]string{"skills/orders/SKILL.md": "# Orders\n"},
			want: []string{"orders"}},
		"bad file name": {dir: "skills", files: map[string]string{"skills/orders/SKILL.md": skillMD("orders"), "skills/orders/a:b.md": "x"},
			want: []string{`"orders/a:b.md"`, "invalid char"}},
		"go module": {dir: "skills", files: map[string]string{"skills/orders/SKILL.md": skillMD("orders"), "skills/orders/tool/go.mod": "module x"},
			want: []string{`"orders/tool/go.mod"`, "another module"}},
		"go module in another case": {dir: "skills", files: map[string]string{"skills/orders/SKILL.md": skillMD("orders"), "skills/orders/tool/Go.mod": "module x", "skills/orders/tool/a.md": "x"},
			want: []string{`"orders/tool/Go.mod"`, `"orders/tool/a.md"`, "another module"}},
		"symlink": {dir: "skills", files: good, setup: func(t *testing.T) {
			if err := os.Symlink("SKILL.md", "skills/orders/link.md"); err != nil {
				t.Fatal(err)
			}
		}, want: []string{"orders", "link.md", "symbolic link"}},
		"inside generated": {dir: "cli/generated/skills", files: map[string]string{"cli/generated/skills/orders/SKILL.md": skillMD("orders")},
			want: []string{"overlaps cli/generated"}},
		"links into generated": {dir: "alias/skills", files: map[string]string{"cli/generated/skills/orders/SKILL.md": skillMD("orders")},
			setup: func(t *testing.T) {
				if err := os.Symlink("cli/generated", "alias"); err != nil {
					t.Fatal(err)
				}
			}, want: []string{"overlaps cli/generated"}},
		"holds generated": {dir: ".", files: good, want: []string{"overlaps cli/generated"}},
	} {
		t.Run(name, func(t *testing.T) {
			skillsProject(t, tc.dir, tc.files)
			if tc.setup != nil {
				tc.setup(t)
			}
			writeTestFiles(t, map[string]string{"cli/generated/keep": "safe"})
			before, err := os.ReadFile(projectConfigFilename)
			if err != nil {
				t.Fatal(err)
			}
			err = generateFromSpec("api.json")
			if err == nil {
				t.Fatal("invalid skills accepted")
			}
			for _, want := range append(tc.want, ".bartolo.json mcp.skills.dir") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to contain %q", err, want)
				}
			}
			// Nothing is written when the skills are invalid.
			assertFileContains(t, "cli/generated/keep", "safe")
			if after, err := os.ReadFile(projectConfigFilename); err != nil || string(after) != string(before) {
				t.Errorf("changed config: %s, %v", after, err)
			}
		})
	}
}

// With every operation left out of MCP, skills alone still mount the command.
func TestMCPSkillsWithoutTools(t *testing.T) {
	repoRoot, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	skillsProject(t, "skills", map[string]string{"skills/orders/SKILL.md": skillMD("orders")})
	spec := strings.Replace(targetsMatrixSpec, `"operationId": "Ping",`, `"operationId": "Ping", "x-bartolo-mcp-ignore": true,`, 1)
	writeTestFiles(t, map[string]string{"api.json": spec})
	config, err := loadProjectConfig()
	if err != nil {
		t.Fatal(err)
	}
	config.ModulePath, config.BartoloReplacePath = "example.com/acme", repoRoot
	if err := generateProject("api.json", config, true); err != nil {
		t.Fatal(err)
	}
	assertFileContains(t, "cli/generated/register.go", "mcpserver.Command(")
	assertFileContains(t, "cli/generated/mcp_tools.go", "serves Agent Skills for the Targets API.")
	assertFileContains(t, "README.md", "serves Agent Skills for clients")

	if testing.Short() {
		t.Skip("skipping the build in -short mode")
	}
	build := func() {
		t.Helper()
		for _, args := range [][]string{{"mod", "tidy"}, {"vet", "./..."}, {"build", "-o", "acme-bin", "./cmd/acme"}} {
			if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
				t.Fatalf("go %v: %v\n%s", args, err, out)
			}
		}
	}
	build()
	out, err := exec.Command("./acme-bin", "mcp", "list", "--skills").Output()
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct{ Name, URI string }
	if err := json.Unmarshal(out, &rows); err != nil || len(rows) != 1 ||
		rows[0].Name != "orders" || rows[0].URI != "skill://acme/orders/SKILL.md" {
		t.Errorf("mcp list --skills = %s, %v", out, err)
	}
	if out, err := exec.Command("./acme-bin", "mcp", "list").Output(); err != nil || string(out) != "[]\n" {
		t.Errorf("mcp list = %s, %v", out, err)
	}

	// What codeModeWarning says for each mode. The timeout only matters when a
	// server that should refuse to start does start.
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "./acme-bin", args...).CombinedOutput() // stdin is empty, so stdio ends
		return string(out), err
	}
	list, stdio, http := []string{"mcp", "list"}, []string{"mcp"}, []string{"mcp", "--http", "127.0.0.1:0"}
	for _, tc := range []struct {
		mode         string
		works, fails [][]string
	}{
		{mode: "code", fails: [][]string{list, stdio, http}},
		{mode: "both", works: [][]string{list, stdio}, fails: [][]string{http}},
	} {
		config.MCP.Mode = tc.mode
		if err := generateProject("api.json", config, false); err != nil {
			t.Fatal(err)
		}
		build()
		for _, args := range tc.works {
			if out, err := run(args...); err != nil {
				t.Errorf("mode %s: %v: %v\n%s", tc.mode, args, err, out)
			}
		}
		for _, args := range tc.fails {
			if out, err := run(args...); err == nil || !strings.Contains(out, "no operations available for code mode") {
				t.Errorf("mode %s: %v should fail without tools: %v\n%s", tc.mode, args, err, out)
			}
		}
	}
}

func TestMCPSkillsCodeModeWarning(t *testing.T) {
	withTools := mustProcessAPI(t, "acme", loadTestSpec(t, targetsMatrixSpec))
	withoutTools := mustProcessAPI(t, "acme", loadTestSpec(t, strings.Replace(targetsMatrixSpec,
		`"operationId": "Ping",`, `"operationId": "Ping", "x-bartolo-mcp-ignore": true,`, 1)))
	for _, tc := range []struct {
		api  *OpenAPI
		mode string
		want string
	}{
		{withoutTools, "", ""}, {withoutTools, "normal", ""}, {withTools, "code", ""}, {withTools, "both", ""},
		{withoutTools, "code", "`mcp`, `mcp --http` and `mcp list` fail with"},
		{withoutTools, "both", "`mcp --http` fails (`mcp` over stdio and `mcp list` work) with"},
	} {
		tc.api.TargetMCP = true
		tc.api.MCPConfig = &MCPConfig{Mode: tc.mode, CodeMode: true, Skills: &MCPSkillsConfig{Dir: "skills"}}
		if got := tc.api.codeModeWarning(); (got == "") != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("mode %q, tools %t: warning = %q", tc.mode, tc.api.HasMCPTools(), got)
		}
	}
}

func TestMCPSkillsTargetsCheckedFirst(t *testing.T) {
	skillsProject(t, "skills", map[string]string{
		projectConfigFilename:    `{"app_name":"acme","targets":["cli"],"mcp":{"skills":{"dir":"skills"}}}`,
		"skills/orders/SKILL.md": "# Orders\n",
	})
	want := `.bartolo.json: add "mcp" to targets or remove the mcp block`
	if err := generateFromSpec("api.json"); err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestMCPSkillsNullRejected(t *testing.T) {
	skillsProject(t, "skills", map[string]string{projectConfigFilename: `{"app_name":"acme","mcp":{"skills":null}}`})
	if err := generateFromSpec("api.json"); err == nil || err.Error() != ".bartolo.json: mcp.skills cannot be null" {
		t.Fatalf("error = %v", err)
	}
	assertFileContains(t, projectConfigFilename, `"skills":null`)
}

// A link stands in for the second spelling of a directory that a file system
// without case sensitivity allows: the paths differ, the directory is the same.
func TestPathsOverlapComparesIdentity(t *testing.T) {
	root := t.TempDir()
	real, alias := filepath.Join(root, "generated"), filepath.Join(root, "GENERATED-alias")
	if err := os.MkdirAll(filepath.Join(real, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{filepath.Join(alias, "skills"), real, true},
		{alias, real, true},
		{filepath.Join(alias, "not-yet", "created"), real, true},
		{alias, filepath.Join(real, "skills"), true},
		{root, real, true},
		{filepath.Join(root, "generated-2"), real, false},
		{filepath.Join(root, "missing", "a"), filepath.Join(root, "missing"), true},
		{filepath.Join(root, "a"), filepath.Join(root, "missing"), false},
	} {
		for _, pair := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
			if got := pathsOverlap(pair[0], pair[1]); got != tc.want {
				t.Errorf("pathsOverlap(%q, %q) = %t", pair[0], pair[1], got)
			}
		}
	}
}

// Without a go.mod the rules of the Go version the scaffold writes apply: from
// 1.24 a file directly in a nested vendor directory is part of the module.
func TestMCPSkillsVendorFollowsGoVersion(t *testing.T) {
	for name, tc := range map[string]struct {
		goMod    string
		accepted bool
	}{
		"no go.mod": {accepted: true},
		"go 1.25":   {goMod: "module example.com/acme\n\ngo 1.25\n", accepted: true},
		"go 1.23":   {goMod: "module example.com/acme\n\ngo 1.23\n"},
	} {
		t.Run(name, func(t *testing.T) {
			skillsProject(t, "skills", map[string]string{"skills/orders/SKILL.md": skillMD("orders"), "skills/orders/vendor/x.md": "x"})
			if tc.goMod != "" {
				writeTestFiles(t, map[string]string{"go.mod": tc.goMod})
			}
			err := generateFromSpec("api.json")
			switch {
			case tc.accepted && err != nil:
				t.Fatal(err)
			case tc.accepted:
				assertFileContains(t, filepath.Join("cli", "generated", embeddedSkillsDir, "orders", "vendor", "x.md"), "x")
			case err == nil || !strings.Contains(err.Error(), `"orders/vendor/x.md"`) || !strings.Contains(err.Error(), "vendor directory"):
				t.Fatalf("error = %v", err)
			}
		})
	}
}

// The scaffolded .gitignore names files such as *.so, which a skill may hold.
func TestMCPSkillsFilesAreNotIgnoredByGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	skillsProject(t, "skills", map[string]string{
		"skills/orders/SKILL.md":      skillMD("orders"),
		"skills/orders/x.so":          "x",
		"skills/orders/run.test/y.md": "y",
	})
	writeTestFiles(t, map[string]string{".gitignore": renderTemplate("templates/gitignore.tmpl", nil, nil) + "_*\n"})
	if err := generateFromSpec("api.json"); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	listed := git("ls-files", "--others", "--exclude-standard", "cli/generated")
	for _, name := range []string{"SKILL.md", "x.so", "run.test/y.md"} {
		if want := "cli/generated/_skills/orders/" + name + "\n"; !strings.Contains(listed, want) {
			t.Errorf("git ignores %s; it lists:\n%s", want, listed)
		}
	}
}

func TestNoSkillsNoGeneratedGitignore(t *testing.T) {
	skillsProject(t, "skills", map[string]string{projectConfigFilename: `{"app_name":"acme","cli":{},"mcp":{}}`})
	if err := generateFromSpec("api.json"); err != nil {
		t.Fatal(err)
	}
	if fileExists(t, filepath.Join("cli", "generated", ".gitignore")) {
		t.Error("a project without skills got cli/generated/.gitignore")
	}
}

// The bare MCP-only binary and a CLI describe the skills in their README, and
// neither mentions them without a skills block.
func TestMCPSkillsREADME(t *testing.T) {
	for _, cli := range []bool{true, false} {
		api := mustProcessAPI(t, "acme", loadTestSpec(t, targetsMatrixSpec))
		api.TargetCLI, api.TargetMCP = cli, true
		enrichOpenAPIForREADME(api, nil)
		if text := renderTemplate("templates/readme.tmpl", nil, api); strings.Contains(text, "Agent Skills") || strings.Contains(text, "--skills") {
			t.Errorf("cli %t: README mentions skills without a skills block", cli)
		}
		api.MCPConfig = &MCPConfig{Skills: &MCPSkillsConfig{Dir: "skills"}}
		text := renderTemplate("templates/readme.tmpl", nil, api)
		for _, want := range []string{"Agent Skills", "Print the tool manifest as JSON", "mcp list\n", "mcp list --skills\n"} {
			if !strings.Contains(text, want) {
				t.Errorf("cli %t: README lacks %q", cli, want)
			}
		}

		api = mustProcessAPI(t, "acme", loadTestSpec(t, goldenNoOperationsSpec))
		api.TargetCLI, api.TargetMCP = cli, true
		api.MCPConfig = &MCPConfig{Skills: &MCPSkillsConfig{Dir: "skills"}}
		enrichOpenAPIForREADME(api, nil)
		text = renderTemplate("templates/readme.tmpl", nil, api)
		for _, want := range []string{"Print the skills as JSON", "mcp list --skills\n"} {
			if !strings.Contains(text, want) {
				t.Errorf("cli %t: skills-only README lacks %q", cli, want)
			}
		}
		for _, wrong := range []string{"tool manifest", "tools and skills", "exposed tools", "mcp list\n"} {
			if strings.Contains(text, wrong) {
				t.Errorf("cli %t: skills-only README says %q", cli, wrong)
			}
		}
	}
}
