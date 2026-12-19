package sdkgen

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
	"github.com/orq-ai/bartolo/internal/spec"
)

func renderTargets(t *testing.T, cfg *Config, data string) []*Plan {
	t.Helper()
	doc, err := spec.LoadSDK([]byte(data), cfg.ExtraSpec)
	if err != nil {
		t.Fatal(err)
	}
	plans, err := cfg.Prepare("demo", doc)
	if err != nil {
		t.Fatal(err)
	}
	return plans
}

func TestRustRubyConfiguration(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: Demo, version: "1"}
paths:
  /items/{id}:
    get:
      operationId: find
      x-sdk-group: widgets
      x-sdk-name: get
      x-sdk-rust: {group: [catalog, items], name: match}
      x-sdk-ruby: {name: lookup}
      parameters: [{name: id, in: path, required: true, schema: {type: string}}]
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Widget"}
  /hidden:
    get:
      operationId: hidden
      x-sdk-rust: {ignore: true}
      x-sdk-ruby: {ignore: true}
      responses: {"204": {description: OK}}
components:
  schemas:
    Widget:
      type: object
      properties:
        type: {type: string}
        some-id: {type: string}
        some_id: {type: integer}
        class: {type: string}
`
	var cfg Config
	if err := json.Unmarshal([]byte(`{
	  "name":"shop","timeout_ms":2300,"retries":3,
	  "languages":{
	    "go":{},"typescript":{},"python":{},
	    "rust":{"crate":"shop-api","client_name":"ShopClient","type_names":{"#/components/schemas/Widget":"RecordItem"}},
	    "ruby":{"gem":"shop","module":"ShopAPI","client_name":"Store","version":"2.1.0","retries":0,"timeout_ms":0}
	  }
	}`), &cfg); err != nil {
		t.Fatal(err)
	}
	plans := renderTargets(t, &cfg, spec)
	if got := strings.Join(cfg.Languages.Enabled(), ","); got != "go,typescript,python,rust,ruby" {
		t.Fatalf("languages %q", got)
	}
	legacy := cfg
	legacy.Languages = &Languages{Go: cfg.Languages.Go, TypeScript: cfg.Languages.TypeScript, Python: cfg.Languages.Python}
	for i, old := range renderTargets(t, &legacy, spec) {
		for path, data := range old.files {
			if !bytes.Equal(data, plans[i].files[path]) {
				t.Fatalf("adding targets changed %s/%s", old.Language, path)
			}
		}
	}
	rust, ruby := plans[3], plans[4]
	check := func(plan *Plan, path string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !bytes.Contains(plan.files[path], []byte(want)) {
				t.Errorf("%s missing %q in %s", plan.Language, want, path)
			}
		}
	}
	check(rust, "Cargo.toml", `name = "shop-api"`)
	check(rust, "src/generated/client.rs", "pub struct ShopClient", "fn catalog(", "fn items(", "fn match_(", "Request<RecordItem>")
	check(rust, "src/generated/models.rs", "pub type_:", "pub some_id2:", `rename = "some-id"`)
	check(rust, "src/generated/schema.json", `"timeout":2300`, `"retries":3`)
	check(ruby, "shop.gemspec", `spec.version = "2.1.0"`)
	check(ruby, "lib/shop/generated/client.rb", "module ShopAPI", "class Store", "def lookup(id:")
	check(ruby, "sig/shop.rbs", "class Store", "def lookup: (id: ::String, ?options: options) -> ::ShopAPI::Models::Widget")
	check(ruby, "lib/shop/generated/models.rb", "class Widget < Model", "attr_reader :class_", "attr_reader :some_id2")
	check(ruby, "lib/shop/generated/schema.json", `"timeout":0`, `"retries":0`)
	for _, plan := range []*Plan{rust, ruby} {
		for file, data := range plan.files {
			if bytes.Contains(data, []byte("/hidden")) {
				t.Errorf("ignored operation present in %s", file)
			}
		}
	}
	cfg.Operations = []string{"hidden"}
	doc, _ := sdkmodel.Load([]byte(spec))
	if _, err := cfg.Prepare("demo", doc); err == nil || !strings.Contains(err.Error(), "x-sdk-rust.ignore") {
		t.Fatalf("explicit operation selected despite ignore: %v", err)
	}
}

func TestRustRubyInvalidSettings(t *testing.T) {
	for _, raw := range []string{
		`"rust":{"crate":"../x"}`, `"rust":{"crate":"self"}`,
		`"ruby":{"gem":"other/path"}`, `"ruby":{"module":"Nested::Name"}`,
		`"rust":{"version":"1.0"}`, `"ruby":{"version":"1\\n2"}`,
		`"rust":{"package":"x","crate":"y"}`, `"ruby":{"client_name":"request"}`,
		`"rust":{"client_name":"Transport"}`, `"ruby":{"type_names":{"x":"JSON"}}`,
		`"rust":{"lock":"lock"}`, `"ruby":{"strict_validation":true}`,
		`"python":{"crate":"a"}`, `"rust":{"gem":"a"}`, `"ruby":{"distribution":"other"}`,
	} {
		var cfg Config
		if err := json.Unmarshal([]byte(`{"languages":{`+raw+`}}`), &cfg); err != nil {
			t.Fatal(err)
		}
		if err := cfg.Check(); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestRustRubyInvalidWireData(t *testing.T) {
	cfg, err := InitConfig("shop", []string{"rust", "ruby"})
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range []string{
		`paths: { "/books": { get: { responses: { "2!!": {description: invalid} } } } }`,
		`paths: { "books": { get: { responses: { "204": {description: invalid} } } } }`,
	} {
		doc, err := sdkmodel.Load([]byte("openapi: 3.1.0\ninfo: {title: Demo, version: '1'}\n" + spec))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cfg.Prepare("shop", doc); err == nil {
			t.Fatalf("expected invalid operation to be rejected: %s", spec)
		}
	}
}

func TestRustRubyOwnership(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := InitConfig("shop", []string{"rust", "ruby"})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Languages.Rust.Output = filepath.Join(dir, "rust")
	cfg.Languages.Ruby.Output = filepath.Join(dir, "ruby")
	plans := renderTargets(t, cfg, string(data))
	if err := WriteAll(plans); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, extra := range map[string]string{
		"rust/Cargo.toml":       "\n[features]\nlocal = []\n",
		"rust/src/lib.rs":       "\npub mod custom;\n",
		"ruby/shop-sdk.gemspec": "\n# local metadata\n",
		"ruby/lib/shop-sdk.rb":  "\nrequire_relative 'custom'\n",
	} {
		write(name, append(read(name), extra...))
	}
	again := renderTargets(t, cfg, string(data))
	for i, plan := range again {
		for name, b := range plan.files {
			if !bytes.Equal(b, plans[i].files[name]) {
				t.Fatalf("unstable file %s", name)
			}
		}
	}
	if err := WriteAll(again); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"rust/Cargo.toml", "rust/src/lib.rs", "ruby/shop-sdk.gemspec", "ruby/lib/shop-sdk.rb"} {
		if !bytes.Contains(read(name), []byte("local")) && !bytes.Contains(read(name), []byte("custom")) {
			t.Errorf("overwrote %s", name)
		}
	}
	const client = "rust/src/generated/client.rs"
	previous := append(read(client), []byte("\n// previous version")...)
	write(client, previous)
	for name, invalid := range map[string]string{
		"rust/Cargo.toml":                         "[package]\nname = \"shop-sdk\"\n",
		"ruby/shop-sdk.gemspec":                   "spec.name = 'other'\n",
		"ruby/lib/shop-sdk/generated/schema.json": "{}",
		"ruby/sig/shop-sdk.rbs":                   "module Handwritten\nend",
		"ruby/lib/shop-sdk/generated/client.rb":   "class Handwritten; end",
	} {
		before := read(name)
		write(name, []byte(invalid))
		if err := WriteAll(again); err == nil {
			t.Errorf("accepted invalid %s", name)
		}
		if !bytes.Equal(previous, read(client)) {
			t.Fatalf("wrote Rust before detecting conflict in %s", name)
		}
		write(name, before)
	}
}
