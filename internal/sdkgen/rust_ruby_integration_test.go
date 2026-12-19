//go:build integration

package sdkgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise generated clients against the same loopback contract. Each
// package is isolated but Cargo can share dependency builds across crates.
func TestRustRubyConsumers(t *testing.T) {
	target := os.Getenv("CARGO_TARGET_DIR")
	if target == "" {
		target = t.TempDir()
	}
	type fixtureCase struct{ name, spec string }
	cases := []fixtureCase{
		{"unions", "testdata/unions.yaml"},
		{"widgets", fixture},
		{"formats", "testdata/formats.yaml"},
		{"forms", "../../sdk-tests/options.yaml"},
		{"shelf", "../../website/public/openapi.yaml"},
		{"orq", "../../testdata/orq/openapi.json"},
	}
	if spec := os.Getenv("BARTOLO_SDK_SPEC"); spec != "" {
		cases = append(cases, fixtureCase{"external", spec})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "widgets" {
				// JSON shadows the parser in a Ruby enum without ::JSON.
				data = append(data, []byte(`
    PayloadKind: {type: string, enum: [json, text, '#{raise "interpolated"}']}
    Patch:
      type: object
      required: [name]
      properties:
        name: {type: [string, "null"]}
        title: {type: [string, "null"]}
`)...)
			}
			cfg, err := InitConfig(tc.name, []string{"rust", "ruby"})
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if tc.name == "shelf" {
				cfg.ExtraSpec = "../../website/public/extra.yaml"
			}
			if tc.name == "widgets" || tc.name == "unions" || tc.name == "shelf" {
				cfg.Languages.Go = &GoConfig{Module: "example.com/" + tc.name, Output: filepath.Join(dir, "go")}
			}
			cfg.Languages.Rust.Output = filepath.Join(dir, "rust")
			cfg.Languages.Ruby.Output = filepath.Join(dir, "ruby")
			plans := renderTargets(t, cfg, string(data))
			if err := WriteAll(plans); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(packageContract(t))
			defer server.Close()
			endpoint := server.URL + "/v1"
			if tc.name == "orq" {
				endpoint = server.URL
			}
			run := func(subdir, command string, args ...string) {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), command, args...)
				cmd.Dir = filepath.Join(dir, subdir)
				cmd.Env = append(os.Environ(),
					"SDK_URL="+endpoint, "CARGO_TARGET_DIR="+target,
					"CARGO_PROFILE_DEV_DEBUG=0", "CARGO_INCREMENTAL=0",
					"NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1",
				)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s %v: %v\n%s", command, args, err, out)
				}
			}
			run("ruby", "rbs", "-I", "sig", "validate")
			if tc.name == "external" {
				run("rust", "cargo", "check", "--quiet")
				run("ruby", "ruby", "-Ilib", "-r"+tc.name+"-sdk", "-e", "exit 0")
				return
			}
			copyConsumer := func(ext, dest string) {
				t.Helper()
				src := filepath.Join("testdata", "consumers", tc.name+ext)
				data, err := os.ReadFile(src)
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dir, dest)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			copyConsumer(".rs", "rust/tests/consumer.rs")
			copyConsumer(".rb", "ruby/consumer.rb")
			if tc.name == "orq" {
				// Build only one copy of this large crate. The consumer links
				// it as an external dependency, just like a real application.
				run("rust", "cargo", "test", "--quiet", "--test", "consumer")
				run("ruby", "ruby", "-Ilib", "consumer.rb")
				return
			}
			if tc.name == "widgets" {
				add := func(path, code string) {
					t.Helper()
					f, err := os.OpenFile(filepath.Join(dir, path), os.O_APPEND|os.O_WRONLY, 0600)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := f.WriteString(code); err != nil {
						t.Fatal(err)
					}
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
				}
				add("rust/src/lib.rs", "\nimpl Widget {\n    pub fn custom(&self) -> &str {\n        &self.id\n    }\n}\n")
				add("ruby/lib/widgets-sdk.rb", "\nclass WidgetsSDK::Models::Widget\n  alias custom id\nend\n")
			}
			if err := WriteAll(renderTargets(t, cfg, string(data))); err != nil {
				t.Fatal(err)
			}
			if cfg.Languages.Go != nil {
				copyConsumer(".go", "go/consumer_test.go")
				run("go", "go", "test", "-count=1", ".")
			}
			run("rust", "cargo", "fmt", "--check")
			run("rust", "cargo", "clippy", "--all-targets", "--quiet", "--", "-D", "warnings")
			run("rust", "cargo", "test", "--quiet", "--all-targets")
			run("ruby", "gem", "build", tc.name+"-sdk.gemspec", "--output", "consumer.gem")
			run("ruby", "gem", "unpack", "consumer.gem", "--target", "unpacked")
			if _, err := os.Stat(filepath.Join(dir, "ruby/unpacked/consumer/sig", tc.name+"-sdk.rbs")); err != nil {
				t.Fatalf("packaged signatures: %v", err)
			}
			run("ruby", "ruby", "-Iunpacked/consumer/lib", "consumer.rb")
		})
	}
}

func clientContract(t *testing.T) http.HandlerFunc {
	t.Helper()
	const widget = `{"id":"w+1","kind":"new-value","label":null,"from":"API","shape":{"type":"circle","radius":2}}`
	var attempts, writes, keyedWrites atomic.Int32
	return func(w http.ResponseWriter, r *http.Request) {
		expect := func(ok bool, why string) {
			t.Helper()
			if !ok {
				t.Errorf("%s %s: %s", r.Method, r.URL.EscapedPath(), why)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		auth := r.Header.Get("Authorization")
		switch r.Method + " " + r.URL.EscapedPath() {
		case "GET /v2/agents":
			expect(auth == "Bearer local", "Orq bearer authentication")
			expect(q.Get("limit") == "1" || q.Get("limit") == "1.0", "Orq page size")
			cursor := q.Get("starting_after")
			expect(cursor == "" || cursor == "a", "Orq cursor")
			id, key := "a", "alpha"
			if cursor != "" {
				id, key = "b", "beta"
			}
			fmt.Fprintf(w, `{"object":"list","has_more":%t,"data":[{
				"_id":%q,"key":%q,"status":"live","path":"/","role":"test",
				"description":"","instructions":"","model":{"id":"m"}
			}]}`, cursor == "", id, key)
		case "POST /v2/router/responses":
			expect(auth == "Bearer local", "Orq bearer authentication")
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			expect(body["input"] == "hello" && body["model"] == "example", "Orq response body")
			if r.Header.Get("Accept") == "text/event-stream" {
				expect(body["stream"] == true, "missing stream flag")
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n")
				return
			}
			_, flagged := body["stream"]
			expect(!flagged, "stream flag leaked into a later request")
			fmt.Fprint(w, `{"id":"r1","object":"response","status":"completed","output":[],
				"created_at":1,"incomplete_details":null,"model":"example","parallel_tool_calls":false}`)
		case "GET /v1/widgets/a%20b%2Bc%2Fd", "GET /v1/widgets/a%20b+c%2Fd":
			// PathEscape permits a literal plus. It must not become a space.
			expect(r.URL.Path == "/v1/widgets/a b+c/d", "corrupt path parameter")
			expect(auth == "" && q.Get("verbose") == "true", "public operation leaked credentials or lost query")
			expect(r.Header.Get("X-Call") == "yes", "missing per-call header")
			fmt.Fprint(w, widget)
		case "GET /v1/widgets/malformed":
			fmt.Fprint(w, `{"id":"w+1","kind":7,"shape":{"type":"future"}}`)
		case "GET /v1/widgets/timeout":
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(429)
		case "GET /v1/widgets":
			expect(auth == "Bearer secret", "wrong auth")
			expect(q.Get("tags") == "a,b" && (q.Get("limit") == "2" || q.Get("limit") == "3"), "lost list parameters")
			if q.Get("starting_after") == "" && attempts.Add(1)%2 == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(503)
				return
			}
			more := q.Get("starting_after") != "w+1" || q.Get("limit") == "3"
			fmt.Fprintf(w, `{"data":[%s],"has_more":%t}`, widget, more)
		case "POST /v1/widgets":
			body, _ := io.ReadAll(r.Body)
			expect(auth == "Bearer secret", "missing authorization")
			if string(body) == `{"name":"retry"}` {
				w.Header().Set("Retry-After", "0")
				if r.Header.Get("Idempotency-Key") == "" {
					expect(writes.Add(1) == 1, "replayed non-idempotent POST")
					w.WriteHeader(503)
					return
				}
				if keyedWrites.Add(1)%2 == 1 {
					expect(writes.Swap(0) == 1, "missing unkeyed POST")
					w.WriteHeader(503)
					return
				}
				w.WriteHeader(201)
				fmt.Fprint(w, widget)
				return
			}
			expect(string(body) == `{"name":"bad"}`, "bad JSON")
			w.Header().Set("X-Request-ID", "request")
			w.WriteHeader(422)
			fmt.Fprint(w, `{"fields":{"name":"invalid"}}`)
		case "POST /v1/widgets/42/events":
			expect(r.Header.Get("Accept") == "text/event-stream", "expected SSE negotiation")
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": ping\r\nid: 42\r\nevent: update\r\nretry: 200\r\ndata: {\"type\":\r\n")
			w.(http.Flusher).Flush()
			fmt.Fprint(w, "data: \"café\"}\r\n\r\ndata: [DONE]\n\ndata: malformed\n\n")
		case "POST /v1/files":
			f, _, err := r.FormFile("file")
			if err != nil {
				t.Errorf("multipart: %v", err)
				w.WriteHeader(400)
				return
			}
			defer f.Close()
			content, _ := io.ReadAll(f)
			expect(string(content) == "file\x00data", "multipart data mismatch")
			if r.Header.Get("Accept") == "application/jsonl" {
				fmt.Fprint(w, "{\"type\":\"one\"}\n{\"type\":\"two\"}")
			} else {
				fmt.Fprint(w, "binary\x00data")
			}
		case "GET /v1/admin":
			expect(auth == "Basic dXNlcjpwYXNz" && q.Get("token") == "" && r.Header.Get("X-Project") == "", "wrong security alternative")
			w.WriteHeader(204)
		case "PUT /v1/file":
			body, _ := io.ReadAll(r.Body)
			expect(auth == "" && r.URL.RawQuery == "" && !r.URL.ForceQuery, "unexpected auth or query")
			switch r.Header.Get("Content-Type") {
			case "application/octet-stream":
				expect(string(body) == "file\x00data", "binary body")
			case "text/plain":
				expect(string(body) == "café", "text body")
			default:
				t.Errorf("unexpected request media type %q", r.Header.Get("Content-Type"))
			}
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "ok")
		case "POST /v1/jobs/a%2Fb":
			expect(r.Header.Get("X-Project") == "project" && q.Get("token") == "token" && auth == "", "auth group")
			expect(q.Get("id") == "7" && r.Header.Get("id") == "header", "duplicate parameter name")
			expect(q.Get("filter[part]") == "42" && slices.Equal(q["parts"], []string{"a", "b"}), "query styles")
			expect(r.Header.Get("Cookie") == "stage=blue", "missing cookie")
			expect(r.FormValue("name") == "demo" && r.FormValue("silent") == "false", "invalid form")
			w.WriteHeader(201)
			fmt.Fprint(w, `{"id":"ok","api-key":"a","api_key":"b","type":"batch"}`)
		case "GET /v1/jobs":
			expect(r.Header.Get("Cookie") == "sid=session", "optional auth")
			fmt.Fprint(w, `{"data":[],"next_cursor":null}`)
		case "POST /v1/events":
			data, _ := io.ReadAll(r.Body)
			expect(bytes.Contains(data, []byte(`"channel":"logs"`)), "lost channel")
			if r.Header.Get("Accept") == "text/event-stream" {
				expect(bytes.Contains(data, []byte(`"stream":true`)), "stream flag")
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"stream\"}\n\n")
				w.(http.Flusher).Flush()
				// Neither client should buffer the whole response or leave
				// the connection open after dropping the first item.
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
					t.Error("stream not closed early")
				}
			} else {
				expect(bytes.Contains(data, []byte(`"stream":false`)), "mutated request body")
				fmt.Fprint(w, `{"id":"snapshot"}`)
			}
		case "GET /v1/frames":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "id: x\nevent: update\ndata: {\"id\":\"job\"}\n\n")
		case "GET /v1/payloads":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"data\":{\"id\":\"nested\"}}\n\n")
		case "POST /v1/forms":
			expect(q.Get("attempts") == "4" && r.Header.Get("X-Key") == "optional", "constraints/optional auth")
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.EscapedPath())
			w.WriteHeader(404)
		}
	}
}
