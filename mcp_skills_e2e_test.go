// End-to-end test of the MCP Skills extension: a real go-sdk client discovers
// and reads the skills of a freshly generated and built CLI.
package main_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	auditSkill = "---\nname: audit\ndescription: Use when asked to audit echoes.\n---\n\n" +
		"Follow [the checklist](references/checklist.md), then [cleanup](../cleanup/SKILL.md).\n"
	auditChecklist = "# Checklist\n\n- Every echo has a message.\n"
	cleanupSkill   = "---\nname: cleanup\ndescription: Use when asked to clean up echoes.\n---\n\nAsk first.\n"
	// A script whose import cannot be resolved: `go mod tidy` and `go vet ./...`
	// must not treat the copy in cli/generated as part of the project. They would
	// treat the source as such, unless a directory on its path starts with a dot
	// or an underscore, as .agents does.
	auditScript = "package main\n\nimport _ \"nowhere.invalid/missing\"\n\nfunc main() {}\n"
)

const skillsExtension = "io.modelcontextprotocol/skills"

// The wire shape of the skills methods, spelled out rather than taken from the
// SDK's skills package: only mcpserver/skills may depend on that.
type (
	e2eSkill struct {
		URI         string         `json:"uri"`
		Frontmatter map[string]any `json:"frontmatter"`
		Resources   []struct {
			URI    string `json:"uri"`
			Digest string `json:"digest"`
			Size   int    `json:"size"`
		} `json:"resources"`
	}
	listSkillsParams struct{ mcp.ParamsBase }
	listSkillsResult struct {
		mcp.ResultBase
		Skills []e2eSkill `json:"skills"`
	}
	getSkillParams struct {
		mcp.ParamsBase
		URI string `json:"uri"`
	}
	getSkillResult struct {
		mcp.ResultBase
		Skill e2eSkill `json:"skill"`
	}
)

func skillsClient(t *testing.T) *mcp.Client {
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e-client", Version: "0"}, nil)
	require.NoError(t, mcp.AddSendingCustomMethod[*listSkillsParams, *listSkillsResult](client, "skills/list"))
	require.NoError(t, mcp.AddSendingCustomMethod[*getSkillParams, *getSkillResult](client, "skills/get"))
	return client
}

func TestMCPSkillsEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping e2e build in -short mode")
	}
	repoRoot, err := os.Getwd()
	require.NoError(t, err)
	genBin := filepath.Join(t.TempDir(), "bartolo-gen")
	runCmd(t, repoRoot, "go", "build", "-o", genBin, ".")

	project := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(project, "openapi.yaml"), []byte(e2eSpec), 0o600))
	for path, content := range map[string]string{
		".agents/skills/audit/SKILL.md":                auditSkill,
		".agents/skills/audit/references/checklist.md": auditChecklist,
		".agents/skills/audit/scripts/check.go":        auditScript,
		".agents/skills/cleanup/SKILL.md":              cleanupSkill,
	} {
		path = filepath.Join(project, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	runCmd(t, project, genBin, "init", "skillse2e", "--bartolo-path", repoRoot)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	configure := func(t *testing.T, mcpBlock map[string]any) {
		configPath := filepath.Join(project, ".bartolo.json")
		data, err := os.ReadFile(configPath)
		require.NoError(t, err)
		var config map[string]any
		require.NoError(t, json.Unmarshal(data, &config))
		config["mcp"] = mcpBlock
		data, err = json.Marshal(config)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(configPath, data, 0o600))
	}
	// serve generates and builds the project with the given mcp block, and
	// returns a stdio client session on the result, and the binary.
	serve := func(t *testing.T, mcpBlock map[string]any) (*mcp.ClientSession, string) {
		configure(t, mcpBlock)
		runCmd(t, project, genBin, "generate", "openapi.yaml")
		runCmd(t, project, "go", "mod", "tidy")
		runCmd(t, project, "go", "vet", "./...")
		bin := filepath.Join(t.TempDir(), "skillse2e")
		runCmd(t, project, "go", "build", "-o", bin, "./cmd/skillse2e")

		session, err := skillsClient(t).Connect(ctx, &mcp.CommandTransport{Command: exec.Command(bin, "mcp")}, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = session.Close() })
		return session, bin
	}
	list := func(t *testing.T, session *mcp.ClientSession) map[string]e2eSkill {
		res, err := mcp.CallCustomMethod[*listSkillsParams, *listSkillsResult](ctx, session, "skills/list", &listSkillsParams{})
		require.NoError(t, err)
		found := map[string]e2eSkill{}
		for _, skill := range res.Skills {
			found[skill.URI] = skill
		}
		return found
	}
	get := func(session *mcp.ClientSession, uri string) (e2eSkill, error) {
		res, err := mcp.CallCustomMethod[*getSkillParams, *getSkillResult](ctx, session, "skills/get", &getSkillParams{URI: uri})
		if err != nil {
			return e2eSkill{}, err
		}
		return res.Skill, nil
	}
	read := func(t *testing.T, session *mcp.ClientSession, uri string) string {
		res, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		require.NoError(t, err, uri)
		require.Len(t, res.Contents, 1)
		if res.Contents[0].Blob != nil {
			return string(res.Contents[0].Blob)
		}
		return res.Contents[0].Text
	}
	const auditURI, cleanupURI = "skill://skillse2e/audit/SKILL.md", "skill://skillse2e/cleanup/SKILL.md"
	withSkills := map[string]any{"skills": map[string]any{"dir": ".agents/skills"}}

	t.Run("ServesSkills", func(t *testing.T) {
		session, bin := serve(t, withSkills)
		assert.Contains(t, session.InitializeResult().Capabilities.Extensions, skillsExtension)

		found := list(t, session)
		require.Len(t, found, 2)
		require.Contains(t, found, auditURI)
		require.Contains(t, found, cleanupURI)

		audit, err := get(session, auditURI)
		require.NoError(t, err)
		assert.Equal(t, found[auditURI], audit)
		assert.Equal(t, map[string]any{"name": "audit", "description": "Use when asked to audit echoes."}, audit.Frontmatter)
		content := map[string]string{}
		for _, file := range audit.Resources {
			content[file.URI] = read(t, session, file.URI)
			assert.Equal(t, file.Digest, fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(content[file.URI]))), file.URI)
			assert.Len(t, content[file.URI], file.Size, file.URI)
		}
		assert.Equal(t, map[string]string{
			auditURI: auditSkill,
			"skill://skillse2e/audit/references/checklist.md": auditChecklist,
			"skill://skillse2e/audit/scripts/check.go":        auditScript,
		}, content)

		// The relative links of audit resolve to a file of its own and to the
		// other skill.
		base, err := url.Parse(auditURI)
		require.NoError(t, err)
		var linked []string
		for _, link := range regexp.MustCompile(`\]\(([^)]+)\)`).FindAllStringSubmatch(auditSkill, -1) {
			ref, err := url.Parse(link[1])
			require.NoError(t, err)
			linked = append(linked, read(t, session, base.ResolveReference(ref).String()))
		}
		assert.Equal(t, []string{auditChecklist, cleanupSkill}, linked)

		_, err = get(session, "skill://skillse2e/missing/SKILL.md")
		var rpcErr *jsonrpc.Error
		require.True(t, errors.As(err, &rpcErr), "error = %v", err)
		assert.EqualValues(t, jsonrpc.CodeInvalidParams, rpcErr.Code)

		t.Run("OverHTTP", func(t *testing.T) {
			session, err := skillsClient(t).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: startHTTP(t, ctx, bin) + "/mcp"}, nil)
			require.NoError(t, err)
			defer session.Close()
			assert.Equal(t, found, list(t, session))
			assert.Equal(t, auditSkill, read(t, session, auditURI))
		})
	})

	t.Run("RemovedSkillIsGone", func(t *testing.T) {
		require.NoError(t, os.RemoveAll(filepath.Join(project, ".agents", "skills", "cleanup")))
		require.NoError(t, os.WriteFile(filepath.Join(project, ".agents", "skills", "audit", "SKILL.md"),
			[]byte(strings.Replace(auditSkill, ", then [cleanup](../cleanup/SKILL.md)", "", 1)), 0o600))
		session, _ := serve(t, withSkills)
		found := list(t, session)
		require.Len(t, found, 1)
		assert.Contains(t, found, auditURI)
	})

	t.Run("FetchedSkills", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git is not installed")
		}
		upstream := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(upstream, "skills", "cleanup"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(upstream, "skills", "cleanup", "SKILL.md"), []byte(cleanupSkill), 0o600))
		for _, args := range [][]string{
			{"init", "-q"}, {"add", "-A"},
			{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgSign=false", "commit", "-q", "-m", "skills"},
			{"-c", "tag.gpgSign=false", "tag", "v1"},
		} {
			runCmd(t, upstream, "git", args...)
		}
		block := map[string]any{"skills": map[string]any{
			"dir": "vendored-skills", "source": map[string]any{"repo": upstream, "ref": "v1", "path": "skills"},
		}}
		configure(t, block)
		runCmd(t, project, genBin, "skills", "fetch")
		session, _ := serve(t, block)
		found := list(t, session)
		require.Len(t, found, 1)
		require.Contains(t, found, cleanupURI)
		assert.Equal(t, cleanupSkill, read(t, session, cleanupURI))
	})

	t.Run("NoSkillsNoExtension", func(t *testing.T) {
		session, _ := serve(t, map[string]any{})
		assert.NotContains(t, session.InitializeResult().Capabilities.Extensions, skillsExtension)
		assert.NoDirExists(t, filepath.Join(project, "cli", "generated", "_skills"))
	})
}
