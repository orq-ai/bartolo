package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func scoped() Resource {
	return Resource{
		Name: "book", ID: "number", IDParam: "bookId", ResponsePath: "data.book",
		Create: Action{Method: "POST", Path: "/libraries/{org}/books", MediaType: "application/json", Header: "Authorization", Prefix: "Bearer "},
		Read:   Action{Method: "GET", Path: "/libraries/{org}/books/{bookId}", Header: "X-API-Key"},
		Update: Action{Method: "PATCH", Path: "/libraries/{org}/books/{bookId}", MediaType: "application/merge-patch+json"},
		Delete: Action{Method: "DELETE", Path: "/libraries/{org}/books/{bookId}"},
		Fields: []Field{
			{Wire: "org", Parent: true, Required: true, Input: true, Shape: Shape{Kind: "string"}},
			{Wire: "title", Input: true, Required: true, Mutable: true, Shape: Shape{Kind: "string", MinLen: 1}, UpdateShape: &Shape{Kind: "string", MinLen: 2}},
			{Wire: "edition", Input: true, Shape: Shape{Kind: "string"}},
			{Wire: "created", Output: true},
		},
	}
}

func TestScopedLifecycle(t *testing.T) {
	t.Parallel()
	const base = "/v1/libraries/a%20b%2Fc/books"
	const id = "9007199254740993"
	var gets atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := base
		if r.Method != "POST" {
			path += "/" + id
		}
		if r.URL.EscapedPath() != path || r.Header.Get("User-Agent") != "test" {
			t.Errorf("request: %s %s", r.Method, r.URL.EscapedPath())
		}
		if r.Method != "POST" && r.Header.Get("Authorization") != "" {
			t.Error("bearer sent to unrelated operation")
		}
		switch r.Method {
		case "GET":
			if r.Header.Get("X-API-Key") != "token" {
				t.Error("missing API key")
			}
			if n := gets.Add(1); n <= 2 {
				w.Header().Set("Retry-After", "0")
				if n == 1 {
					w.WriteHeader(429)
				} else {
					w.WriteHeader(503)
				}
				return
			}
		case "POST", "PATCH":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if r.Method == "POST" {
				if r.Header.Get("Authorization") != "Bearer token" || r.Header.Get("Idempotency-Key") != "key" || !Equal(body, map[string]any{"title": "Dune", "edition": "softcover"}) {
					t.Error("unexpected create headers or body")
				}
			} else {
				if r.Header.Get("Content-Type") != "application/merge-patch+json" || !Equal(body, map[string]any{"title": "Dune"}) {
					t.Errorf("patch: %v", body)
				}
				w.WriteHeader(204)
				return
			}
		case "DELETE":
			w.WriteHeader(404)
			return
		default:
			t.Error(r.Method)
		}
		fmt.Fprintf(w, `{"data":{"book":{"number":%s,"title":"Dune"}}}`, id)
	}))
	defer api.Close()
	c, err := NewClient(api.URL+"/v1/", "token", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := scoped()
	values := map[string]any{"org": "a b/c", "title": "Dune", "edition": "softcover", "created": true}
	created, err := c.Create(t.Context(), r, values, "key")
	if err != nil || created != id {
		t.Fatalf("create: %q, %v", created, err)
	}
	obj, err := c.Read(t.Context(), r, id, values)
	if err != nil || obj["title"] != "Dune" || gets.Load() != 3 {
		t.Fatalf("read: %v, %v", obj, err)
	}
	if err := c.Update(t.Context(), r, id, values); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(t.Context(), r, id, values); err != nil {
		t.Fatal(err)
	}
	values["title"] = "x"
	if err := c.Update(t.Context(), r, id, values); err == nil {
		t.Fatal("ignored stricter PATCH schema")
	}
}

func TestTransportBoundaries(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"http://example.org", "https://api:token@example.org", "https://example.org?q=token", "/v1", "https://{region}.example.org"} {
		if _, err := NewClient(base, "secret", "test", nil); err == nil {
			t.Errorf("accepted %q", base)
		}
	}
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "0")
		if r.Method == "POST" {
			http.Error(w, "secret", 503)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/other", 307)
			return
		}
		if r.URL.Path == "/other" {
			t.Error("followed redirect")
		}
		fmt.Fprint(w, `{"data":{"book":{"number":1,"private":"secret"}}}`)
	}))
	defer api.Close()
	c, err := NewClient(api.URL, "secret", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := scoped()
	values := map[string]any{"org": "a", "title": "Dune"}
	mustFail := func(err error) {
		t.Helper()
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("expected redacted error, got %v", err)
		}
	}
	_, err = c.Create(t.Context(), r, values, "key")
	mustFail(err)
	if calls.Load() != 1 {
		t.Error("retried a write")
	}
	_, err = c.Read(t.Context(), r, "2", values)
	mustFail(err)
	r.Read = Action{Method: "GET", Path: "/redirect"}
	_, err = c.Read(t.Context(), r, "1", values)
	mustFail(err)
	r = scoped()
	for _, id := range []string{"", ".", "..", "a\r\nb"} {
		_, err = c.Read(t.Context(), r, id, values)
		mustFail(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = c.Read(ctx, r, "1", values); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	anonymous, err := NewClient(api.URL, "", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = anonymous.Read(t.Context(), r, "1", values)
	mustFail(err)
	if calls.Load() != 3 {
		t.Errorf("issued %d requests", calls.Load())
	}
	r.Read.OptionalAuth = true
	if _, err := anonymous.Read(t.Context(), r, "1", values); err != nil {
		t.Fatal(err)
	}
}
