package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

// upstream is a local git repository that stands in for a remote one.
type upstream struct {
	t   *testing.T
	dir string
}

func newUpstream(t *testing.T, files map[string]string) *upstream {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	u := &upstream{t: t, dir: t.TempDir()}
	u.git("init", "-q")
	u.git("checkout", "-q", "-b", "main")
	u.commit(files)
	return u
}

func (u *upstream) git(args ...string) string {
	u.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...)
	cmd.Dir = u.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		u.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes files, removes the ones with empty content, and returns the SHA.
func (u *upstream) commit(files map[string]string) string {
	u.t.Helper()
	for name, content := range files {
		path := filepath.Join(u.dir, name)
		if content == "" {
			if err := os.Remove(path); err != nil {
				u.t.Fatal(err)
			}
			continue
		}
		writeTestFiles(u.t, map[string]string{path: content})
	}
	u.git("add", "-A")
	u.git("commit", "-q", "--allow-empty", "-m", "change")
	return u.git("rev-parse", "HEAD")
}

// fetchProject moves the test into a project whose skills come from source.
func fetchProject(t *testing.T, source map[string]any) {
	t.Helper()
	skillsProject(t, "skills", nil)
	setSource(t, source)
}

func setSource(t *testing.T, source map[string]any) {
	t.Helper()
	config, err := json.Marshal(map[string]any{
		"app_name": "acme", "cli": map[string]any{},
		"mcp": map[string]any{"skills": map[string]any{"dir": "skills", "source": source}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFiles(t, map[string]string{projectConfigFilename: string(config)})
}

func runFetch(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := skillsCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"fetch"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func mustFetch(t *testing.T, args ...string) string {
	t.Helper()
	out, err := runFetch(t, args...)
	if err != nil {
		t.Fatalf("fetch %v: %v", args, err)
	}
	return out
}

// projectState maps every path of the working directory to its type and content.
func projectState(t *testing.T) map[string]string {
	t.Helper()
	state := map[string]string{}
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		state[p] = d.Type().String()
		if d.Type().IsRegular() {
			data, err := os.ReadFile(p)
			state[p] += string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func assertUnchanged(t *testing.T, before map[string]string) {
	t.Helper()
	after := projectState(t)
	for p, content := range after {
		if old, ok := before[p]; !ok || old != content {
			t.Errorf("%s was added or changed", p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			t.Errorf("%s was removed", p)
		}
	}
}

func assertErrorContains(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one with %q", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %v, want it to contain %q", err, part)
		}
	}
}

func TestSkillsFetchRefs(t *testing.T) {
	u := newUpstream(t, map[string]string{
		"README.md":                       "not under path",
		"agent/skills/orders/SKILL.md":    skillMD("orders"),
		"agent/skills/orders/run.sh":      "echo $Id$\r\n",
		"agent/skills/orders/.hidden":     "x",
		"agent/skills/refunds/SKILL.md":   skillMD("refunds"),
		"agent/skills/.gitattributes":     "*.sh text eol=lf ident export-ignore\n",
		"agent/skills/.bartolo-lock.json": "upstream's own",
	})
	first := u.git("rev-parse", "HEAD")
	u.git("tag", "-a", "v1", "-m", "v1")
	u.git("branch", "stable")
	second := u.commit(map[string]string{"agent/skills/orders/SKILL.md": skillMD("orders") + "second\n"})

	for name, tc := range map[string]struct{ ref, commit string }{
		"annotated tag":  {"v1", first},
		"branch":         {"stable", first},
		"moved branch":   {"main", second},
		"commit":         {first, first},
		"abbreviated":    {first[:10], first},
		"fully named":    {"refs/tags/v1", first},
		"default branch": {"HEAD", second},
	} {
		t.Run(name, func(t *testing.T) {
			fetchProject(t, map[string]any{"repo": u.dir, "ref": tc.ref, "path": "agent/skills"})
			out := mustFetch(t)
			want := "Fetched 2 skills in 5 files from " + tc.ref + " (commit " + tc.commit + ") into skills\nRun `bartolo sync` (or `bartolo generate <api-spec>`) next to regenerate the project with them.\n"
			if out != want {
				t.Errorf("output = %q, want %q", out, want)
			}
			lock, err := readSkillsLock("skills")
			if err != nil {
				t.Fatal(err)
			}
			digest, err := localTreeDigest("skills")
			if err != nil {
				t.Fatal(err)
			}
			if want := (skillsLock{Repo: u.dir, Ref: tc.ref, Path: "agent/skills", Commit: tc.commit, Digest: digest}); *lock != want {
				t.Errorf("lock = %+v, want %+v", *lock, want)
			}
			if !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(lock.Digest) {
				t.Errorf("digest = %q", lock.Digest)
			}
			// The bytes are the committed ones, whatever the attributes ask for.
			assertFileContains(t, "skills/orders/run.sh", "echo $Id$")
			if fileExists(t, "skills/README.md") {
				t.Error("a file outside path was copied")
			}
			for path, mode := range map[string]fs.FileMode{"skills/orders/run.sh": 0o600, "skills/" + skillsLockFile: 0o600} {
				if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
					t.Errorf("%s: %v, %v", path, info, err)
				}
			}
			if left, _ := filepath.Glob(".bartolo-skills-*"); left != nil {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

func TestSkillsFetchRepositoryRootAndRelativeRepo(t *testing.T) {
	u := newUpstream(t, map[string]string{"orders/SKILL.md": skillMD("orders")})
	fetchProject(t, nil)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(wd, u.dir)
	if err != nil {
		t.Fatal(err)
	}
	setSource(t, map[string]any{"repo": relative, "ref": "main"})
	mustFetch(t)
	assertFileContains(t, "skills/orders/SKILL.md", "name: orders")
}

func TestSkillsFetchFollowsUpstream(t *testing.T) {
	u := newUpstream(t, map[string]string{"orders/SKILL.md": skillMD("orders"), "orders/old.md": "old", "refunds/SKILL.md": skillMD("refunds")})
	fetchProject(t, map[string]any{"repo": u.dir, "ref": "main"})
	mustFetch(t)
	before, err := readSkillsLock("skills")
	if err != nil {
		t.Fatal(err)
	}
	moved := u.commit(map[string]string{"orders/SKILL.md": skillMD("orders") + "moved\n", "orders/old.md": "", "refunds/SKILL.md": ""})
	mustFetch(t)
	assertFileContains(t, "skills/orders/SKILL.md", "moved")
	for _, gone := range []string{"skills/orders/old.md", "skills/refunds"} {
		if fileExists(t, gone) {
			t.Errorf("%s is gone upstream but still here", gone)
		}
	}
	after, err := readSkillsLock("skills")
	if err != nil {
		t.Fatal(err)
	}
	if after.Commit != moved || after.Commit == before.Commit || after.Digest == before.Digest {
		t.Errorf("lock before %+v, after %+v", before, after)
	}
}

func TestSkillsFetchKeepsLocalFiles(t *testing.T) {
	u := newUpstream(t, map[string]string{"orders/SKILL.md": skillMD("orders")})
	source := map[string]any{"repo": u.dir, "ref": "main"}

	t.Run("no lock", func(t *testing.T) {
		fetchProject(t, source)
		writeTestFiles(t, map[string]string{"skills/mine/SKILL.md": skillMD("mine")})
		before := projectState(t)
		_, err := runFetch(t)
		assertErrorContains(t, err, `mcp.skills.dir "skills"`, "did not write", "--force")
		assertUnchanged(t, before)

		mustFetch(t, "--force")
		if fileExists(t, "skills/mine") || !fileExists(t, "skills/orders/SKILL.md") {
			t.Error("--force did not replace the directory")
		}
		mustFetch(t) // the lock now covers the directory
	})
	for name, change := range map[string]map[string]string{
		"edited": {"skills/orders/SKILL.md": skillMD("orders") + "mine"},
		"added":  {"skills/mine/SKILL.md": skillMD("mine")},
	} {
		t.Run(name, func(t *testing.T) {
			fetchProject(t, source)
			mustFetch(t)
			writeTestFiles(t, change)
			before := projectState(t)
			_, err := runFetch(t)
			assertErrorContains(t, err, "local changes since the last fetch", "--force")
			assertUnchanged(t, before)
			mustFetch(t, "--force")
		})
	}
	t.Run("empty directory", func(t *testing.T) {
		fetchProject(t, source)
		if err := os.Mkdir("skills", 0o755); err != nil {
			t.Fatal(err)
		}
		mustFetch(t)
	})
}

func TestSkillsFetchDirIsNotFollowed(t *testing.T) {
	u := newUpstream(t, map[string]string{"orders/SKILL.md": skillMD("orders")})
	outside := t.TempDir()
	writeTestFiles(t, map[string]string{filepath.Join(outside, "keep"): "safe"})
	for name, tc := range map[string]struct{ dir, link, want string }{
		"dir is a link":     {"skills", "skills", "is a symbolic link"},
		"parent is a link":  {"agent/skills", "agent", "is a symbolic link"},
		"inside generated":  {"cli/generated/skills", "", "overlaps cli/generated"},
		"holds the project": {".", "", "overlaps cli/generated"},
	} {
		t.Run(name, func(t *testing.T) {
			fetchProject(t, nil)
			config, err := json.Marshal(map[string]any{"app_name": "acme", "mcp": map[string]any{
				"skills": map[string]any{"dir": tc.dir, "source": map[string]any{"repo": u.dir, "ref": "main"}}}})
			if err != nil {
				t.Fatal(err)
			}
			writeTestFiles(t, map[string]string{projectConfigFilename: string(config)})
			if tc.link != "" {
				if err := os.Symlink(outside, tc.link); err != nil {
					t.Fatal(err)
				}
			}
			before := projectState(t)
			_, err = runFetch(t, "--force")
			assertErrorContains(t, err, tc.want)
			assertUnchanged(t, before)
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 {
				t.Errorf("outside = %v, %v", entries, err)
			}
		})
	}

	t.Run("link inside", func(t *testing.T) {
		fetchProject(t, map[string]any{"repo": u.dir, "ref": "main"})
		if err := os.Mkdir("skills", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, "skills/orders"); err != nil {
			t.Fatal(err)
		}
		mustFetch(t, "--force")
		if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 {
			t.Errorf("outside = %v, %v", entries, err)
		}
	})
}

func TestSkillsFetchInvalidUpstreamLeavesProject(t *testing.T) {
	u := newUpstream(t, map[string]string{"orders/SKILL.md": skillMD("orders")})
	fetchProject(t, map[string]any{"repo": u.dir, "ref": "main"})
	mustFetch(t)

	good := u.git("rev-parse", "HEAD")
	link := func(target, name string) func() {
		return func() {
			if err := os.Symlink(target, filepath.Join(u.dir, name)); err != nil {
				t.Fatal(err)
			}
			u.commit(nil)
		}
	}
	for name, tc := range map[string]struct {
		files map[string]string
		setup func()
		path  string
		want  []string
	}{
		"name mismatch":               {files: map[string]string{"orders/SKILL.md": skillMD("refunds")}, want: []string{"orders", "refunds", "not valid"}},
		"no skills":                   {files: map[string]string{"orders/SKILL.md": "", "README.md": "x"}, want: []string{"no skills found"}},
		"not embeddable":              {files: map[string]string{"orders/go.mod": "module x"}, want: []string{`"orders/go.mod"`}},
		"symlink":                     {setup: link("SKILL.md", "orders/link.md"), want: []string{`"orders/link.md" is a symbolic link`}},
		"symlink outside every skill": {setup: link("/etc/passwd", "passwd"), want: []string{`"passwd" is a symbolic link`}},
		"symlink below path": {files: map[string]string{"sub/orders/SKILL.md": skillMD("orders")}, setup: link("orders", "sub/again"),
			path: "sub", want: []string{`"sub/again" is a symbolic link`}},
		"submodule": {setup: func() {
			u.git("update-index", "--add", "--cacheinfo", "160000,"+good+",orders/module")
			u.git("commit", "-q", "-m", "submodule")
		}, want: []string{`"orders/module" is not a regular file`}},
		"no such path":   {path: "missing", want: []string{`"missing" is not a directory`}},
		"path is a file": {path: "orders/SKILL.md", want: []string{`"orders/SKILL.md" is not a directory`}},
	} {
		t.Run(name, func(t *testing.T) {
			u.git("reset", "-q", "--hard", good)
			u.commit(tc.files)
			if tc.setup != nil {
				tc.setup()
			}
			source := map[string]any{"repo": u.dir, "ref": "main"}
			if tc.path != "" {
				source["path"] = tc.path
			}
			setSource(t, source)
			before := projectState(t)
			_, err := runFetch(t)
			assertErrorContains(t, err, tc.want...)
			assertUnchanged(t, before)
		})
	}

	t.Run("unknown ref", func(t *testing.T) {
		for _, ref := range []string{"v9", "deadbeef"} {
			setSource(t, map[string]any{"repo": u.dir, "ref": ref})
			_, err := runFetch(t)
			assertErrorContains(t, err, "mcp.skills.source", ref)
		}
	})
}

// A tree object can hold names that git never checks out. Written into a
// project, a .git directory would configure the user's next git command.
func TestSkillsFetchRejectsUnsafeNames(t *testing.T) {
	u := newUpstream(t, map[string]string{"orders/SKILL.md": skillMD("orders"), "bad/config": "x"})
	orders, bad := u.git("rev-parse", "HEAD:orders"), u.git("rev-parse", "HEAD:bad")
	for _, name := range []string{"..", ".git", ".GIT", "git~1", ".g\u200cit"} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("git", "mktree")
			cmd.Dir = u.dir
			cmd.Stdin = strings.NewReader("040000 tree " + bad + "\t" + name + "\n040000 tree " + orders + "\torders\n")
			tree, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			u.git("branch", "-f", "unsafe", u.git("commit-tree", "-m", "unsafe", strings.TrimSpace(string(tree))))
			fetchProject(t, map[string]any{"repo": u.dir, "ref": "unsafe"})
			before := projectState(t)
			_, err = runFetch(t)
			assertErrorContains(t, err, "invalid path")
			assertUnchanged(t, before)
		})
	}
}

// fakeGit puts a git first on PATH that records that it ran, and returns a
// function reporting whether it did.
func fakeGit(t *testing.T) func() bool {
	t.Helper()
	bin := t.TempDir()
	marker := filepath.Join(bin, "ran")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n: > '"+marker+"'\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return func() bool { return fileExists(t, marker) }
}

func TestSkillsFetchRejectsSourceBeforeGitRuns(t *testing.T) {
	ran := fakeGit(t)
	valid := map[string]any{"repo": "https://example.invalid/skills.git", "ref": "v1", "path": "skills"}
	for _, tc := range []struct{ field, value, want string }{
		{"repo", "--upload-pack=touch pwned", `cannot start with "-"`},
		{"repo", "", "repo is required"},
		{"repo", "a\nb", "control characters"},
		{"ref", "--upload-pack=touch pwned", `cannot start with "-"`},
		{"ref", "", "ref is required"},
		{"ref", "main:refs/heads/x", "is not a tag, branch or commit SHA"},
		{"ref", "+main", "is not a tag, branch or commit SHA"},
		{"ref", "refs/heads/*", "is not a tag, branch or commit SHA"},
		{"ref", "main~1", "is not a tag, branch or commit SHA"},
		{"path", "--help", `cannot start with "-"`},
		{"path", "../skills", "must be a relative path"},
		{"path", "a/../../b", "must be a relative path"},
		{"path", "/etc", "must be a relative path"},
		{"path", "skills/", "must be a relative path"},
	} {
		source := map[string]any{}
		for k, v := range valid {
			source[k] = v
		}
		source[tc.field] = tc.value
		fetchProject(t, source)
		before := projectState(t)
		_, err := runFetch(t)
		assertErrorContains(t, err, ".bartolo.json mcp.skills.source."+tc.field, tc.want)
		assertUnchanged(t, before)
	}
	if ran() {
		t.Fatal("git ran on a rejected source")
	}

	fetchProject(t, valid)
	if _, err := runFetch(t); err == nil || !ran() {
		t.Fatalf("a valid source should reach git: %v", err)
	}
}

// Neither a remote helper that runs a command nor a hook in the user's
// configuration takes part, even when that configuration allows it.
func TestSkillsFetchRunsNoPrograms(t *testing.T) {
	u := newUpstream(t, map[string]string{"orders/SKILL.md": skillMD("orders")})
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	script := "#!/bin/sh\n: > '" + marker + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "reference-transaction"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "gitconfig")
	writeTestFiles(t, map[string]string{config: "[protocol \"ext\"]\n\tallow = always\n[core]\n\thooksPath = " + dir + "\n"})
	t.Setenv("GIT_CONFIG_GLOBAL", config)

	fetchProject(t, map[string]any{"repo": u.dir, "ref": u.git("rev-parse", "--short", "HEAD")})
	mustFetch(t)
	setSource(t, map[string]any{"repo": "ext::sh -c touch% " + marker, "ref": "main"})
	_, err := runFetch(t)
	assertErrorContains(t, err, "transport 'ext' not allowed")
	if fileExists(t, marker) {
		t.Error("the fetch ran a program")
	}
}

func TestSkillsFetchConfig(t *testing.T) {
	for name, tc := range map[string]struct{ config, want string }{
		"no project": {"", "run `bartolo init` first"},
		"no mcp":     {`{"app_name":"acme"}`, "mcp.skills.source is not set"},
		"no source":  {`{"app_name":"acme","mcp":{"skills":{"dir":"skills"}}}`, "mcp.skills.source is not set"},
		"null":       {`{"app_name":"acme","mcp":{"skills":{"dir":"skills","source":null}}}`, "mcp.skills.source cannot be null"},
		"no dir":     {`{"app_name":"acme","mcp":{"skills":{"source":{"repo":"r","ref":"v1"}}}}`, "mcp.skills.source requires mcp.skills.dir"},
		"unknown":    {`{"app_name":"acme","mcp":{"skills":{"dir":"skills","source":{"repo":"r","ref":"v1","branch":"x"}}}}`, `unknown field "branch"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if tc.config != "" {
				writeTestFiles(t, map[string]string{projectConfigFilename: tc.config, "api.json": targetsMatrixSpec})
			}
			_, err := runFetch(t)
			assertErrorContains(t, err, tc.want)
			if strings.Contains(tc.config, "source") {
				assertErrorContains(t, generateFromSpec("api.json"), tc.want)
			}
		})
	}
	t.Run("no git", func(t *testing.T) {
		fetchProject(t, map[string]any{"repo": "r", "ref": "v1"})
		t.Setenv("PATH", t.TempDir())
		_, err := runFetch(t)
		assertErrorContains(t, err, "needs git, which was not found")
	})
}

// generateStderr generates, as sync does when sync is set, and returns stderr.
func generateStderr(t *testing.T, sync bool) (string, error) {
	t.Helper()
	log, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	original := os.Stderr
	os.Stderr = log
	defer func() { os.Stderr = original }()
	config, err := loadProjectConfig()
	if err != nil {
		t.Fatal(err)
	}
	if sync && config.ModulePath == "" {
		config.ModulePath = "example.com/acme"
	}
	runErr := generateProject("api.json", config, sync)
	data, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data), runErr
}

func TestSkillsFetchStaleWarning(t *testing.T) {
	u := newUpstream(t, map[string]string{"skills/orders/SKILL.md": skillMD("orders"), "orders/SKILL.md": skillMD("orders")})
	u.git("tag", "v1")
	u.git("tag", "v2")
	source := func(repo, ref, path string) map[string]any {
		return map[string]any{"repo": repo, "ref": ref, "path": path}
	}
	fetchProject(t, source(u.dir, "v1", "skills"))

	_, err := generateStderr(t, false)
	assertErrorContains(t, err, `mcp.skills.dir "skills"`, "run `bartolo skills fetch` to create it")

	writeTestFiles(t, map[string]string{"skills/orders/SKILL.md": skillMD("orders")})
	expect := func(want string) {
		t.Helper()
		for _, sync := range []bool{false, true} {
			got, err := generateStderr(t, sync)
			if err != nil {
				t.Fatal(err)
			}
			if want == "" && got != "" || want != "" && (!strings.Contains(got, want) || strings.Count(got, "\n") != 1 || !strings.Contains(got, "Run `bartolo skills fetch`")) {
				t.Errorf("sync %t: stderr = %q, want %q", sync, got, want)
			}
		}
	}
	expect("skills has no .bartolo-lock.json")
	mustFetch(t, "--force")
	expect("")
	if fileExists(t, filepath.Join("cli", "generated", embeddedSkillsDir, skillsLockFile)) {
		t.Error("the lock was embedded")
	}
	for _, changed := range []map[string]any{source(u.dir, "v2", "skills"), source(u.dir+"/.", "v1", "skills"), source(u.dir, "v1", "")} {
		setSource(t, changed)
		expect("differs from skills/.bartolo-lock.json")
	}
	setSource(t, source(u.dir, "v1", "skills"))
	expect("")
	writeTestFiles(t, map[string]string{"skills/" + skillsLockFile: "{"})
	expect("cannot read the skills lock")
	_, err = runFetch(t)
	assertErrorContains(t, err, skillsLockFile, "--force")
}

func TestGenerateNeverContactsSkillsSource(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	source := map[string]any{"repo": server.URL + "/skills.git", "ref": "v1"}

	if _, err := exec.LookPath("git"); err == nil {
		fetchProject(t, source)
		if _, err := runFetch(t); err == nil || requests.Load() == 0 {
			t.Fatalf("the probe does not see a fetch: %v", err)
		}
		requests.Store(0)
	}
	ran := fakeGit(t)
	fetchProject(t, source)
	writeTestFiles(t, map[string]string{"skills/orders/SKILL.md": skillMD("orders")})
	for _, sync := range []bool{false, true} {
		if _, err := generateStderr(t, sync); err != nil {
			t.Fatal(err)
		}
	}
	assertFileContains(t, filepath.Join("cli", "generated", embeddedSkillsDir, "orders", "SKILL.md"), "name: orders")
	if n := requests.Load(); n != 0 || ran() {
		t.Errorf("generate made %d requests to the source, ran git: %t", n, ran())
	}
}
