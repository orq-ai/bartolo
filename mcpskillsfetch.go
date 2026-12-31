package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
)

// MCPSkillsSource is the git repository `bartolo skills fetch` copies into
// mcp.skills.dir. No other command contacts it.
type MCPSkillsSource struct {
	// Repo is anything git can fetch. A relative path starts at the project.
	Repo string `json:"repo"`
	// Ref is a tag, a branch or a commit SHA.
	Ref string `json:"ref"`
	// Path is the directory of the repository that holds the skills. Default:
	// its root.
	Path string `json:"path,omitempty"`
}

// check also keeps the values from being read by git as an option or as a
// refspec, which could name something else to fetch or a ref to write.
func (s *MCPSkillsSource) check() error {
	const block = ".bartolo.json mcp.skills.source"
	for _, field := range []struct{ name, value string }{{"repo", s.Repo}, {"ref", s.Ref}, {"path", s.Path}} {
		switch {
		case field.value == "" && field.name != "path":
			return fmt.Errorf("%s.%s is required", block, field.name)
		case strings.HasPrefix(field.value, "-"):
			return fmt.Errorf("%s.%s %q cannot start with \"-\"", block, field.name, field.value)
		case strings.ContainsFunc(field.value, unicode.IsControl):
			return fmt.Errorf("%s.%s %q cannot contain control characters", block, field.name, field.value)
		}
	}
	if strings.HasPrefix(s.Ref, "+") || strings.ContainsAny(s.Ref, " :?*[\\^~") || strings.Contains(s.Ref, "..") || strings.Contains(s.Ref, "@{") {
		return fmt.Errorf("%s.ref %q is not a tag, branch or commit SHA", block, s.Ref)
	}
	if s.Path != "" && !fs.ValidPath(s.Path) {
		return fmt.Errorf("%s.path %q must be a relative path inside the repository, without \"..\" or a trailing slash", block, s.Path)
	}
	return nil
}

// skillsLockFile sits in the directory it describes, as the contract.json of an
// SDK lock does, so it is replaced together with the files. The loader ignores
// names that start with a dot.
const skillsLockFile = ".bartolo-lock.json"

// skillsLock records what the last fetch wrote.
type skillsLock struct {
	Repo   string `json:"repo"`
	Ref    string `json:"ref"`
	Path   string `json:"path,omitempty"`
	Commit string `json:"commit"`
	Digest string `json:"digest"`
}

func readSkillsLock(dir string) (*skillsLock, error) {
	data, err := os.ReadFile(filepath.Join(dir, skillsLockFile))
	if err != nil {
		return nil, err
	}
	var lock skillsLock
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, skillsLockFile), err)
	}
	return &lock, nil
}

// staleWarning compares the configured source with the lock, without
// contacting the repository.
func (s *MCPSkillsConfig) staleWarning() string {
	if s.Source == nil {
		return ""
	}
	lock, err := readSkillsLock(s.Dir)
	var problem string
	switch {
	case errors.Is(err, fs.ErrNotExist):
		problem = fmt.Sprintf("%s has no %s, so it was not fetched from mcp.skills.source", s.Dir, skillsLockFile)
	case err != nil:
		problem = fmt.Sprintf("cannot read the skills lock: %v", err)
	case lock.Repo != s.Source.Repo || lock.Ref != s.Source.Ref || lock.Path != s.Source.Path:
		problem = fmt.Sprintf("mcp.skills.source in .bartolo.json differs from %s", filepath.Join(s.Dir, skillsLockFile))
	default:
		return ""
	}
	return "warning: " + problem + ". Run `bartolo skills fetch` to update the skills."
}

func skillsCommand() *cobra.Command {
	group := &cobra.Command{
		Use:   "skills",
		Short: "Manage the Agent Skills the MCP server offers",
	}
	var force bool
	fetch := &cobra.Command{
		Use:          "fetch",
		Short:        "Copy the skills of mcp.skills.source into mcp.skills.dir",
		Long:         "Fetch the git repository set as mcp.skills.source in .bartolo.json, validate its skills and replace the contents of mcp.skills.dir with them. The commit is recorded in " + skillsLockFile + " in that directory. Uses the installed git with your git configuration and credentials. Run bartolo sync or bartolo generate afterwards to regenerate.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			config, err := loadProjectConfig()
			if err != nil {
				return err
			}
			if config == nil {
				return errors.New("missing .bartolo.json; run `bartolo init` first")
			}
			if err := config.MCP.check(); err != nil {
				return err
			}
			if config.MCP == nil || config.MCP.Skills == nil || config.MCP.Skills.Source == nil {
				return errors.New(".bartolo.json mcp.skills.source is not set; add the repo and ref to fetch skills from")
			}
			return config.MCP.Skills.fetch(cmd.Context(), cmd.OutOrStdout(), force)
		},
	}
	fetch.Flags().BoolVar(&force, "force", false, "Replace the directory even if it holds files that the last fetch did not write")
	group.AddCommand(fetch)
	return group
}

func (s *MCPSkillsConfig) fetch(ctx context.Context, out io.Writer, force bool) error {
	if err := checkFetchTarget(s.Dir, force); err != nil {
		return fmt.Errorf(".bartolo.json mcp.skills.dir %q: %w", s.Dir, err)
	}
	temp, err := os.MkdirTemp("", "bartolo-skills-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)

	commit, files, err := s.Source.download(ctx, filepath.Join(temp, "repo.git"))
	if err != nil {
		return err
	}
	tree := filepath.Join(temp, "tree")
	if err := writeSkillTree(tree, files); err != nil {
		return err
	}
	served, err := loadSkillFiles(os.DirFS(tree))
	if err != nil {
		return fmt.Errorf("the skills at %s (commit %s) are not valid: %w", s.Source.Ref, commit, err)
	}

	lock, err := json.MarshalIndent(skillsLock{
		Repo: s.Source.Repo, Ref: s.Source.Ref, Path: s.Source.Path, Commit: commit, Digest: skillTreeDigest(files),
	}, "", "  ")
	if err != nil {
		return err
	}
	count := len(files)
	files[skillsLockFile] = append(lock, '\n')
	if err := replaceSkillsDir(s.Dir, files); err != nil {
		return err
	}

	skillCount := 0
	for name := range served {
		if path.Base(name) == "SKILL.md" {
			skillCount++
		}
	}
	_, err = fmt.Fprintf(out, "Fetched %s in %s from %s (commit %s) into %s\nRun `bartolo sync` (or `bartolo generate <api-spec>`) next to regenerate the project with them.\n",
		plural(skillCount, "skill"), plural(count, "file"), s.Source.Ref, commit, s.Dir)
	return err
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// checkFetchTarget refuses a directory whose contents the fetch must not
// replace. Symbolic links are refused in the part of the path that belongs to
// the project, which a clone may have brought along; above it, or in a path
// outside the project, only the directory itself is checked.
func checkFetchTarget(dir string, force bool) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	target, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for p := target; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%q is a symbolic link; use the real directory", p)
		case !info.IsDir():
			return fmt.Errorf("%q is not a directory", p)
		}
		if parent := filepath.Dir(p); parent == root || parent == p || !strings.HasPrefix(parent, root+string(filepath.Separator)) {
			break
		}
	}
	if err := checkSkillsOverlap(dir); err != nil {
		return err
	}

	entries, err := os.ReadDir(target)
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(entries) == 0 || force {
		return nil
	}
	if err != nil {
		return err
	}
	const advice = "; move them elsewhere, or pass --force to replace everything in the directory"
	lock, err := readSkillsLock(target)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("holds files that `bartolo skills fetch` did not write (no %s)%s", skillsLockFile, advice)
	}
	if err != nil {
		return fmt.Errorf("%w%s", err, "; pass --force to replace everything in the directory")
	}
	digest, err := localTreeDigest(target)
	if err != nil {
		return err
	}
	if digest != lock.Digest {
		return fmt.Errorf("has local changes since the last fetch%s", advice)
	}
	return nil
}

// skillTreeDigest covers names and contents. File modes are not part of it,
// because the copy does not keep them.
func skillTreeDigest(files map[string][]byte) string {
	hash := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(hash, "%s\x00%x\n", name, sha256.Sum256(files[name]))
	}
	return fmt.Sprintf("sha256:%x", hash.Sum(nil))
}

func localTreeDigest(dir string) (string, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, p)
		if err != nil || name == skillsLockFile {
			return err
		}
		if !d.Type().IsRegular() {
			files[filepath.ToSlash(name)+"\x00"+d.Type().String()] = nil // no fetch writes one
			return nil
		}
		files[filepath.ToSlash(name)], err = os.ReadFile(p)
		return err
	})
	return skillTreeDigest(files), err
}

// writeSkillTree creates dir and writes files into it. dir must be new: then no
// link can redirect a write, and O_EXCL reports two names that the file system
// treats as one.
func writeSkillTree(dir string, files map[string][]byte) error {
	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		local, err := filepath.Localize(name)
		if err != nil {
			return fmt.Errorf("file %q: %w", name, err)
		}
		target := filepath.Join(dir, local)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return fmt.Errorf("file %q: %w", name, err)
		}
		_, err = file.Write(files[name])
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
	return nil
}

// replaceSkillsDir writes the files next to dir and then swaps the two, so a
// failure leaves the old contents and nothing is written through a link in them.
func replaceSkillsDir(dir string, files map[string][]byte) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".bartolo-skills-")
	if err != nil {
		return err
	}
	fresh, old := filepath.Join(stage, "new"), filepath.Join(stage, "old")
	if err := writeSkillTree(fresh, files); err != nil {
		return errors.Join(err, os.RemoveAll(stage))
	}
	if err := os.Rename(dir, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(err, os.RemoveAll(stage))
	}
	if err := os.Rename(fresh, dir); err != nil {
		if undo := os.Rename(old, dir); undo != nil && !errors.Is(undo, fs.ErrNotExist) {
			return fmt.Errorf("%w; the previous files are in %s", err, old)
		}
		return errors.Join(err, os.RemoveAll(stage))
	}
	return os.RemoveAll(stage)
}

var commitPrefix = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// download fetches the source into a new bare repository at gitDir and returns
// the commit and the files under Path, by their path below it. Nothing is
// checked out: contents come from the object database, so no hook, filter or
// submodule of the repository takes part.
func (s *MCPSkillsSource) download(ctx context.Context, gitDir string) (string, map[string][]byte, error) {
	binary, err := exec.LookPath("git")
	if err != nil {
		return "", nil, fmt.Errorf("`bartolo skills fetch` needs git, which was not found: %w", err)
	}
	git := func(stdin []byte, args ...string) ([]byte, error) {
		return runGit(ctx, binary, gitDir, stdin, args...)
	}
	// An empty template keeps hooks of the user's own template out.
	if _, err := git(nil, "init", "--quiet", "--bare", "--template="); err != nil {
		return "", nil, err
	}

	fetch := []string{"fetch", "--quiet", "--no-tags", "--no-recurse-submodules"}
	revision := "FETCH_HEAD"
	if _, err := git(nil, append(slices.Clone(fetch), "--depth=1", "--", s.Repo, s.Ref)...); err != nil {
		if !commitPrefix.MatchString(s.Ref) {
			return "", nil, fmt.Errorf("fetching mcp.skills.source at %q: %w", s.Ref, err)
		}
		// The server may not hand out single commits, and never resolves a
		// shortened SHA.
		if _, err := git(nil, append(slices.Clone(fetch), "--", s.Repo, "+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*")...); err != nil {
			return "", nil, fmt.Errorf("fetching mcp.skills.source at %q: %w", s.Ref, err)
		}
		revision = s.Ref
	}
	resolved, err := git(nil, "rev-parse", "--verify", revision+"^{commit}")
	if err != nil {
		return "", nil, fmt.Errorf("mcp.skills.source has no commit %q: %w", s.Ref, err)
	}
	commit := strings.TrimSpace(string(resolved))

	tree := commit + "^{tree}"
	if s.Path != "" && s.Path != "." {
		tree = commit + ":" + s.Path
	}
	if kind, err := git(nil, "cat-file", "-t", tree); err != nil || strings.TrimSpace(string(kind)) != "tree" {
		return "", nil, fmt.Errorf("mcp.skills.source.path %q is not a directory at %s (commit %s)", cmp.Or(s.Path, "."), s.Ref, commit)
	}
	// read-tree refuses names that git never checks out, such as .git and "..".
	if _, err := git(nil, "read-tree", tree); err != nil {
		return "", nil, err
	}
	listing, err := git(nil, "ls-files", "--stage", "-z")
	if err != nil {
		return "", nil, err
	}
	var names []string
	var objects bytes.Buffer
	for _, line := range strings.Split(strings.TrimSuffix(string(listing), "\x00"), "\x00") {
		meta, name, _ := strings.Cut(line, "\t") // "<mode> <object> <stage>\t<name>"
		fields := strings.Fields(meta)
		if len(fields) != 3 || name == skillsLockFile {
			continue
		}
		switch fields[0] {
		case "100644", "100755":
		case "120000":
			return "", nil, fmt.Errorf("mcp.skills.source: %q is a symbolic link; only regular files can be fetched", path.Join(s.Path, name))
		default:
			return "", nil, fmt.Errorf("mcp.skills.source: %q is not a regular file (git mode %s)", path.Join(s.Path, name), fields[0])
		}
		names = append(names, name)
		objects.WriteString(fields[1] + "\n")
	}
	contents, err := git(objects.Bytes(), "cat-file", "--batch=%(objectsize)")
	if err != nil {
		return "", nil, err
	}
	files := make(map[string][]byte, len(names))
	for _, name := range names {
		header, rest, _ := bytes.Cut(contents, []byte("\n"))
		var size int
		if _, err := fmt.Sscanf(string(header), "%d", &size); err != nil || size < 0 || size >= len(rest) {
			return "", nil, fmt.Errorf("reading %q from mcp.skills.source: unexpected git output", name)
		}
		files[name], contents = rest[:size:size], rest[size+1:]
	}
	return commit, files, nil
}

// repositoryEnv lists the variables with which git, when it runs bartolo from a
// hook or an alias, points its children at the surrounding repository.
var repositoryEnv = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_SHALLOW_FILE",
}

// runGit runs in the project directory, where a relative repo path starts.
func runGit(ctx context.Context, binary, gitDir string, stdin []byte, args ...string) ([]byte, error) {
	// The user's configuration applies, except where it could run a program that
	// the source chose (ext::) or a hook.
	cmd := exec.CommandContext(ctx, binary, append([]string{
		"--git-dir=" + gitDir,
		"-c", "protocol.ext.allow=never",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.protectHFS=true",
		"-c", "core.protectNTFS=true",
		"-c", "gc.auto=0",
		"-c", "maintenance.auto=false",
	}, args...)...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(repositoryEnv, name)
	})
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if text := strings.TrimSpace(stderr.String()); text != "" {
			return nil, fmt.Errorf("git %s: %s", args[0], text)
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return stdout.Bytes(), nil
}
