package sdkcompat

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

func releaseFixture(t *testing.T) (*sdkmodel.Model, *Contract) {
	t.Helper()
	m, c := sampleModel()
	c.Format, c.Package, c.Version, c.Client = format, "nodes-sdk", "1.0.0", "Nodes"
	c.Services[0].Group = nil
	method := &c.Services[0].Methods[0]
	method.Arguments = []string{"id"}
	method.TS = &tsBinding{Module: "retrieve", Request: "operations.Lookup", Results: []tsResult{{Status: "200", Media: "application/json", Model: "components.Published"}}}
	m.Types[0].Origin = "#/components/schemas/Child"
	m.Types[1].Origin = "#/components/schemas/Node"
	c.Models = []projection{
		{Area: "operations", File: "lookup", Name: "Lookup", Origin: "req:" + method.key(), Out: true, Wire: true},
		{Area: "components", File: "published", Name: "Published", Origin: m.Types[1].Origin, In: true, Fields: map[string]label{"data": {Ref: "components.Nested"}}},
		{Area: "components", File: "nested", Name: "Nested", Origin: m.Types[0].Origin, In: true},
	}
	if _, err := c.bind(m, true); err != nil {
		t.Fatal(err)
	}
	return m, c
}

func TestUpdateLock(t *testing.T) {
	old, c := releaseFixture(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "original")
	if err := c.save(src); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(src, "contract.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Run("new query and typed error", func(t *testing.T) {
		next, _ := releaseFixture(t)
		op := next.Operations[0]
		op.Params = append(op.Params, &sdkmodel.Param{Name: "dry_run", In: "query", Style: "form", Type: sdkmodel.Ref{Type: &sdkmodel.Type{Kind: sdkmodel.KindBoolean}}})
		payload := &sdkmodel.Type{Origin: "#/components/schemas/Conflict", Name: "Conflict", Kind: sdkmodel.KindObject, Output: true}
		next.Types = append(next.Types, payload)
		op.Responses = append(op.Responses, &sdkmodel.Response{Status: "409", Contents: []*sdkmodel.Content{{MediaType: "application/json", Encoding: sdkmodel.EncodingJSON, Type: sdkmodel.Ref{Type: payload}}}})
		dst := filepath.Join(dir, "minor")
		if _, err := c.bind(next, false); err == nil {
			t.Fatal("old profile silently accepted a new layout")
		}
		var out bytes.Buffer
		if err := Update(&out, sdkclient.TypeScript, src, dst, old, next, false); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "version bump: minor") {
			t.Fatal(out.String())
		}
		updated, err := Load(dst, sdkclient.TypeScript)
		if err != nil {
			t.Fatal(err)
		}
		method := updated.Services[0].Methods[0]
		if method.TS.Results[1].Model != "errors.Conflict" || len(method.Arguments) != 1 || method.Arguments[0] != "id" {
			t.Fatalf("unexpected method binding %#v", method)
		}
		if err := Update(io.Discard, sdkclient.TypeScript, src, dst, old, next, false); err == nil {
			t.Fatal("overwrote an existing destination")
		}
	})
	t.Run("model removal requires opt-in", func(t *testing.T) {
		next, _ := releaseFixture(t)
		next.Types[1].Fields = next.Types[1].Fields[:1]
		next.Types = next.Types[1:]
		dst := filepath.Join(dir, "major")
		var out bytes.Buffer
		if err := Update(&out, sdkclient.TypeScript, src, dst, old, next, false); err == nil || !strings.Contains(out.String(), "breaking:") {
			t.Fatalf("expected a breaking change, got %v, %s", err, out.String())
		}
		if _, err := os.Stat(dst); !os.IsNotExist(err) {
			t.Fatal("failed upgrade wrote a profile")
		}
		if err := Update(io.Discard, sdkclient.TypeScript, src, dst, old, next, true); err != nil {
			t.Fatal(err)
		}
		updated, err := Load(dst, sdkclient.TypeScript)
		if err != nil {
			t.Fatal(err)
		}
		if len(updated.Models) != 2 || len(updated.Models[1].Fields) > 0 {
			t.Fatal("obsolete type name survived removal")
		}
	})
	t.Run("incompatible calls cannot be forced", func(t *testing.T) {
		next, _ := releaseFixture(t)
		next.Operations[0].Security = []sdkmodel.SecurityRequirement{{"apiKey": nil}}
		dst := filepath.Join(dir, "unsafe")
		if err := Update(io.Discard, sdkclient.TypeScript, src, dst, old, next, true); err == nil || !strings.Contains(err.Error(), "authentication") {
			t.Fatalf("changed security accepted: %v", err)
		}
	})
	after, err := os.ReadFile(filepath.Join(src, "contract.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("original profile changed: %v", err)
	}
}
