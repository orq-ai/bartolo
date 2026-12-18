package demo_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"example.com/formats"
)

func TestAuthFormAndMultipleStatuses(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		query := r.URL.Query()
		if n == 1 {
			if r.Header.Get("X-Project") != "project" || query.Get("token") != "k+?" || r.Header.Get("Authorization") != "" {
				t.Error("did not apply the pair of keys")
			}
		} else {
			user, pass, ok := r.BasicAuth()
			if !ok || user != "u" || pass != "p" || r.Header.Get("X-Project") != "" || query.Has("token") {
				t.Error("mixed credentials across alternatives")
			}
		}
		if r.URL.Path != "/jobs/123" || !slices.Equal(query["parts"], []string{"a", "b"}) || query.Get("filter[n]") != "0" {
			t.Errorf("query: %v", r.URL)
		}
		if cookie, err := r.Cookie("stage"); err != nil || cookie.Value != "test" {
			t.Errorf("cookie: %v %v", cookie, err)
		}
		if query.Get("id") != "9007199254740993" || r.Header.Get("id") != "test-id" {
			t.Error("wrong ID parameter")
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.PostForm.Get("name") != "my job" || r.PostForm.Get("silent") != "false" || len(r.PostForm["tags"]) != 2 {
			t.Errorf("form: %v", r.PostForm)
		}
		switch n {
		case 1:
			w.WriteHeader(201)
			fmt.Fprint(w, `{"id":"abc","type":"batch","api-key":"1","api_key":"2"}`)
		case 2:
			w.WriteHeader(202)
			fmt.Fprint(w, `"queued"`)
		case 3:
			w.WriteHeader(409)
			fmt.Fprint(w, `{"message":"exists"}`)
		default:
			w.WriteHeader(503)
		}
	}))
	defer server.Close()
	c, err := demo.New(demo.WithBaseURL(server.URL), demo.WithAPIKey("project", "project"))
	if err != nil {
		t.Fatal(err)
	}
	params := demo.JobsQueueStartParams{
		ID: "123", QueryID: demo.Ptr(int64(9007199254740993)), HeaderID: demo.Ptr("test-id"),
		Stage: demo.Ptr("test"), Parts: []string{"a", "b"}, Filter: map[string]int{"n": 0},
		Body: demo.Input{Name: "my job", Silent: demo.Ptr(false), Tags: []string{"one", "two"}},
	}
	if _, err := c.Jobs.Queue.Start(t.Context(), params); err == nil || calls.Load() != 0 {
		t.Fatal("partial credentials accepted")
	}
	got, err := c.Jobs.Queue.Start(t.Context(), params, demo.WithAPIKey("token", "k+?"))
	if err != nil || got.StatusCode != 201 || got.Status201 == nil || got.Status202 != nil {
		t.Fatalf("201: %+v %v", got, err)
	}
	if job := got.Status201; *job.JobKind != "batch" || *job.APIKey != "1" || *job.APIKey2 != "2" {
		t.Fatalf("fields: %+v", job)
	}
	basic := demo.WithBasicAuth("u", "p")
	got, err = c.Jobs.Queue.Start(t.Context(), params, basic)
	if err != nil || got.StatusCode != 202 || *got.Status202 != "queued" || got.Status201 != nil {
		t.Fatalf("202: %+v %v", got, err)
	}
	_, err = c.Jobs.Queue.Start(t.Context(), params, basic)
	var apiErr *demo.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 409 {
		t.Fatalf("error: %v", err)
	}
	if detail, ok := apiErr.Value.(*demo.SubmitError4XX); !ok || *detail.Message != "exists" {
		t.Fatalf("4XX: %#v", apiErr.Value)
	}
	_, err = c.Jobs.Queue.Start(t.Context(), params, basic, demo.WithRetries(2))
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 503 || calls.Load() != 4 {
		t.Fatalf("unsafe POST retry: %d", calls.Load())
	}
}

func TestServersAndHooks(t *testing.T) {
	if _, err := demo.New(demo.WithServer(2)); err == nil {
		t.Fatal("invalid index accepted")
	}
	if _, err := demo.New(demo.WithBaseURL("file:///tmp")); err == nil {
		t.Fatal("invalid base accepted")
	}
	c, err := demo.New()
	if err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop before network")
	var urls []string
	hook := demo.WithRequestHook(func(r *http.Request) error {
		urls = append(urls, r.URL.String())
		return stop
	})
	for _, opts := range [][]demo.Option{{hook}, {demo.WithServer(1), hook}, {hook}} {
		_, err := c.Search(t.Context(), demo.SearchParams{}, opts...)
		if !errors.Is(err, stop) {
			t.Fatalf("hook: %v", err)
		}
	}
	if !slices.Equal(urls, []string{"https://eu.example.com/v1/jobs", "https://second.example.com/jobs", "https://eu.example.com/v1/jobs"}) {
		t.Fatalf("servers: %v", urls)
	}
}

func TestCursorAndRequestEncodings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			data, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, "%s %s", r.Header.Get("Content-Type"), data)
			return
		}
		if cookie, err := r.Cookie("sid"); err != nil || cookie.Value != "session" {
			t.Error("optional auth cookie missing")
		}
		if r.URL.Query().Get("cursor") == "" {
			fmt.Fprint(w, `{"next_cursor":"abc","data":[{"id":"one"}]}`)
		} else {
			fmt.Fprint(w, `{"next_cursor":null,"data":[{"id":"two"}]}`)
		}
	}))
	defer server.Close()
	c, err := demo.New(demo.WithBaseURL(server.URL), demo.WithAPIKey("session", "session"))
	if err != nil {
		t.Fatal(err)
	}
	var items []string
	for page, err := range c.SearchPages(t.Context(), demo.SearchParams{}) {
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, page.Data[0].ID)
	}
	if strings.Join(items, ",") != "one,two" {
		t.Fatalf("pages: %v", items)
	}
	text, err := c.SaveText(t.Context(), demo.SaveTextParams{Body: "hello"})
	if err != nil || *text != "text/plain hello" {
		t.Fatalf("text: %v %v", text, err)
	}
	got, err := c.Save(t.Context(), demo.SaveParams{Body: strings.NewReader("raw")})
	if err != nil || *got != "application/octet-stream raw" {
		t.Fatalf("binary: %v %v", got, err)
	}
}

func TestStreamFlagOnACopy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"channel":"logs"`) {
			t.Errorf("dropped field: %s", body)
		}
		if r.Header.Get("Accept") == "text/event-stream" {
			if !strings.Contains(string(body), `"stream":true`) {
				t.Errorf("stream flag: %s", body)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"1\"}\n\n")
			return
		}
		if !strings.Contains(string(body), `"stream":false`) {
			t.Errorf("mutated body: %s", body)
		}
		fmt.Fprint(w, `{"id":"2"}`)
	}))
	defer server.Close()
	c, err := demo.New(demo.WithBaseURL(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	body := &demo.WatchRequest{Stream: demo.Ptr(false), Channel: demo.Ptr("logs")}
	params := demo.WatchParams{Body: body}
	events, err := c.WatchStream(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	if !events.Next() || events.Value().ID != "1" {
		t.Fatalf("event: %v", events.Err())
	}
	if got, err := c.Watch(t.Context(), params); err != nil || got.ID != "2" {
		t.Fatalf("snapshot: %v %v", got, err)
	}
}

func TestEventFrameAndRawPayload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "id: 42\nevent: update\n")
		if r.URL.Path == "/frames" {
			fmt.Fprint(w, "data: {\"id\":\"job\"}\n\n")
		} else {
			fmt.Fprint(w, "data: {\"id\":\"99\",\"event\":\"payload\",\"data\":{\"id\":\"job\"}}\n\n")
		}
	}))
	defer server.Close()
	c, err := demo.New(demo.WithBaseURL(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, event string
		call      func(context.Context, ...demo.Option) (*demo.Stream[demo.Frame], error)
	}{
		{"42", "update", c.Frames},
		{"99", "payload", c.Payloads},
	} {
		s, err := tc.call(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for v, err := range s.All() {
			if err != nil || v.ID == nil || *v.ID != tc.id || v.Event == nil || *v.Event != tc.event || v.Data.ID != "job" || s.ID() != "42" {
				t.Fatalf("frame: %+v, %v", v, err)
			}
			count++
		}
		if count != 1 {
			t.Fatalf("got %d events", count)
		}
	}
}
