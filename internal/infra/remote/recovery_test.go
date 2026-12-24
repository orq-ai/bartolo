package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCreationKeysAndErrorClasses(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"", "a b", "a,b", "invalid\n", "ë", strings.Repeat("x", 256)} {
		if ValidCreationKey(key) {
			t.Errorf("accepted %q", key)
		}
	}
	if !ValidCreationKey(strings.Repeat("a", 255)) {
		t.Error("rejected maximum key length")
	}
	for _, code := range []int{400, 401, 402, 403, 404, 405, 406, 410, 413, 415, 422} {
		if !Rejected(&HTTPError{Status: code}) {
			t.Errorf("%d should be definite rejection", code)
		}
	}
	for _, code := range []int{408, 409, 425, 429, 500, 502, 503, 504} {
		if Rejected(&HTTPError{Status: code}) {
			t.Errorf("%d is not definite rejection", code)
		}
	}
}

func TestUnauthorized(t *testing.T) {
	t.Parallel()
	for _, err := range []error{&HTTPError{Status: 401}, &HTTPError{Status: 403}, unsentError{errCredential}, unsentError{errToken}} {
		if !Unauthorized(err) {
			t.Errorf("%v can be fixed by rotating the credential", err)
		}
	}
	for _, err := range []error{nil, &HTTPError{Status: 400}, &HTTPError{Status: 402}, &HTTPError{Status: 503}, unsentError{errors.New("local")}} {
		if Unauthorized(err) {
			t.Errorf("%v does not depend on the credential", err)
		}
	}
}

// A create that never left the client cannot have an unknown outcome.
func TestUnsentCreateIsRejected(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(503)
	}))
	defer srv.Close()
	valid := map[string]any{"org": "a", "title": "Dune"}
	for _, tc := range []struct {
		name, token string
		values      map[string]any
		edit        func(*Resource)
	}{
		{"schema", "token", map[string]any{"org": "a", "title": 7}, func(*Resource) {}},
		{"path parameter", "token", map[string]any{"org": "..", "title": "Dune"}, func(*Resource) {}},
		{"operation", "token", valid, func(r *Resource) { r.Create.Method = "" }},
		{"creation key", "token", valid, func(r *Resource) { r.Create.Idempotent = true }},
		{"credential", "", valid, func(*Resource) {}},
	} {
		c, err := NewClient(srv.URL, tc.token, "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		r := scoped()
		tc.edit(&r)
		if _, err := c.Create(t.Context(), r, tc.values, ""); !Rejected(err) {
			t.Errorf("%s: %v is not a definite rejection", tc.name, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("sent %d requests", calls.Load())
	}
	c, err := NewClient(srv.URL, "token", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Create(t.Context(), scoped(), valid, ""); err == nil || Rejected(err) || calls.Load() != 1 {
		t.Fatalf("a sent create stays uncertain: calls=%d, error=%v", calls.Load(), err)
	}
}

func TestControllerRetriesAreDurable(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Idempotency-Key") != "stable" {
			t.Error("changed key")
		}
		w.Header().Set("X-Request-Id", "01ARZ3NDEKTSV4RRFFQ69G5FAV")
		w.Header().Set("Retry-After", "9")
		w.WriteHeader(429)
		fmt.Fprint(w, `{"code":"rate_limit_exceeded","message":"secret"}`)
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, "token", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := scoped()
	r.Create.Idempotent = true
	values := map[string]any{"org": "a", "title": "Dune"}
	if _, err := c.Create(t.Context(), r, values, ""); err == nil {
		t.Fatal("missing creation key was accepted")
	}
	_, err = c.CreateOnce(t.Context(), r, values, "stable")
	if !Throttled(err) || RetryDelay(err) != 9*time.Second || calls.Load() != 1 || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "rate_limit_exceeded") || !strings.Contains(err.Error(), "01ARZ3NDEKTSV4RRFFQ69G5FAV") {
		t.Fatalf("calls=%d, error=%v", calls.Load(), err)
	}
}

func TestTokenFileRotationAndErrorRedaction(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != fmt.Sprintf("secret%d", calls.Add(1)) {
			t.Error("stale credential")
		}
		w.Header().Set("X-Request-Id", "secret")
		w.Header().Set("Retry-After", time.Now().UTC().Add(2*time.Minute).Format(http.TimeFormat))
		w.WriteHeader(503)
		fmt.Fprint(w, `{"code":"secret","request_id":"secret","message":"secret"}`)
	}))
	defer srv.Close()
	filename := filepath.Join(t.TempDir(), "token")
	c, err := NewClient(srv.URL, "stale", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	c = c.WithTokenFile(filename)
	read := func() error { _, err := c.Read(t.Context(), scoped(), "1", map[string]any{"org": "a"}); return err }
	if err := read(); !Rejected(err) {
		t.Fatalf("missing projection: %v", err)
	}
	for _, token := range []string{"secret1\n", "secret2"} {
		if err := os.WriteFile(filename, []byte(token), 0600); err != nil {
			t.Fatal(err)
		}
		if err := read(); err == nil || err.Error() != "API returned HTTP 503" || RetryDelay(err) < time.Minute {
			t.Fatalf("unexpected error %v", err)
		}
	}
	if err := os.WriteFile(filename, []byte("malformed\nsecret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := read(); !Rejected(err) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("invalid projection: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("sent %d requests", calls.Load())
	}
}

func TestPatchRetriesOnlyAfterThrottle(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(503)
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, "token", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Update(t.Context(), scoped(), "1", map[string]any{"org": "a", "title": "Dune"}); err == nil || calls.Load() != 2 {
		t.Fatalf("patch attempts=%d, error=%v", calls.Load(), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := backoff(ctx, 0, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("backoff ignored cancellation: %v", err)
	}
}
