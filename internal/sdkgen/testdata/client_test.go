package demo_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/fixture"
)

func testClient(t *testing.T, handler http.HandlerFunc, opts ...demo.Option) *demo.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	options := []demo.Option{demo.WithBaseURL(server.URL + "/v1/"), demo.WithBearerToken("test-token")}
	c, err := demo.New(append(options, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const widget = `{"id":"a","kind":"new-value","label":null,"from":"unit","shape":{"type":"round","radius":2},"count":0,"metadata":"extra"}`

func TestPublicGetAndTolerantJSON(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.EscapedPath() != "/v1/widgets/a%2Fb%3F%23%25" || r.URL.Query().Get("verbose") != "yes" {
			t.Errorf("path or query: %s", r.URL)
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("credential on a public operation")
		}
		fmt.Fprint(w, widget)
	})
	got, err := c.Widgets.Get(t.Context(), demo.WidgetsGetParams{WidgetID: "a/b?#%", Verbose: "yes"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "new-value" || !got.Label.IsNull() || got.Note.IsSet() || *got.Source != "unit" {
		t.Fatalf("unexpected fields: %+v", got)
	}
	if got.Shape.AsCircle == nil || got.Shape.AsCircle.Radius != 2 || *got.Count.AsInt != 0 || got.AdditionalProperties["metadata"] != "extra" {
		t.Fatalf("unexpected model: %+v", got)
	}
	got.Note = demo.Some("")
	got.AdditionalProperties["id"] = "untrusted"
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["color"]; ok || fields["note"] != "" || fields["id"] != "a" || fields["metadata"] != "extra" {
		t.Fatalf("missing, zero and extra values: %s", data)
	}
	for _, id := range []string{"", ".", ".."} {
		if _, err := c.Widgets.Get(t.Context(), demo.WidgetsGetParams{WidgetID: id}); err == nil {
			t.Errorf("invalid id %q accepted", id)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("got %d calls", calls.Load())
	}
}

func TestOptionalValuesAndUnknownVariants(t *testing.T) {
	input := demo.Widget{ID: "w", Kind: demo.KindGadget, Label: demo.Null[string](), Scores: map[string]float64{},
		Shape: demo.Shape{AsCircle: &demo.Circle{Type: demo.CircleTypeCircle, Radius: 2}},
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `"label":null`) || strings.Contains(text, `"note"`) || !strings.Contains(text, `"scores":{}`) {
		t.Fatalf("optional values: %s", text)
	}
	const future = `{"type":"triangle","edges":3}`
	if err := json.Unmarshal([]byte(future), &input.Shape); err != nil {
		t.Fatal(err)
	}
	if string(input.Shape.Raw) != future || input.Shape.AsCircle != nil {
		t.Fatalf("new variant: %+v", input.Shape)
	}
	if got, err := json.Marshal(input.Shape); err != nil || string(got) != future {
		t.Fatalf("round trip: %s %v", got, err)
	}
	input.Shape.AsSquare = &demo.Square{}
	if _, err := json.Marshal(input.Shape); err == nil {
		t.Error("accepted two alternatives")
	}
}

func TestCreateAndTypedError(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("wrong request headers")
		}
		data, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || string(data) != `{"name":"test","email":""}` {
			t.Errorf("request: %s %s", r.Method, data)
		}
		w.WriteHeader(422)
		fmt.Fprint(w, `{"fields":{"email":"invalid"}}`)
	})
	_, err := c.Widgets.Create(t.Context(), demo.WidgetsCreateParams{Body: demo.WidgetInput{Name: "test", Email: demo.Ptr("")}})
	var apiErr *demo.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 422 {
		t.Fatalf("wrong error %v", err)
	}
	if detail, ok := apiErr.Value.(*demo.CreateWidgetError422); !ok || detail.Fields["email"] != "invalid" {
		t.Fatalf("error model: %#v", apiErr.Value)
	}
}

func TestPaginationRetryHooksAndExtensions(t *testing.T) {
	var calls, hooks atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		q := r.URL.Query()
		if r.URL.Path != "/v1/widgets" || r.Header.Get("X-Hook") != "ran" || r.UserAgent() != "custom" {
			t.Errorf("bad request: %s", r.URL)
		}
		if n <= 3 && (q.Get("limit") != "0" || q.Get("tags") != "a,b" || q.Get("status") != "active") {
			t.Errorf("query: %v", q)
		}
		switch n {
		case 1:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
		case 2:
			fmt.Fprint(w, `{"data":[`+widget+`],"has_more":true}`)
		case 3:
			if q.Get("starting_after") != "a" {
				t.Errorf("cursor %v", q)
			}
			fmt.Fprint(w, `{"data":[],"has_more":false}`)
		default:
			if q.Get("limit") != "1" || q.Get("starting_after") != "" {
				t.Errorf("custom query %v", q)
			}
			fmt.Fprint(w, `{"data":[`+widget+`]}`)
		}
	}, demo.WithRetries(1), demo.WithUserAgent("custom"), demo.WithRequestHook(func(r *http.Request) error {
		hooks.Add(1)
		r.Header.Set("X-Hook", "ran")
		return nil
	}))
	params := demo.WidgetsListParams{Limit: demo.Ptr(int32(0)), Tags: []string{"a", "b"}, Status: demo.Ptr(demo.ListWidgetsStatusActive)}
	var pages int
	for page, err := range c.Widgets.ListPages(t.Context(), params) {
		if err != nil || page == nil {
			t.Fatalf("page %v: %v", page, err)
		}
		pages++
	}
	if params.StartingAfter != nil || pages != 2 {
		t.Fatalf("pagination: %d pages, params mutated: %v", pages, params.StartingAfter)
	}
	if id, err := c.Widgets.FirstID(t.Context()); err != nil || id != "a" {
		t.Fatalf("custom method: %s, %v", id, err)
	}
	if hooks.Load() != 4 || calls.Load() != 4 {
		t.Fatalf("hooks %d, calls %d", hooks.Load(), calls.Load())
	}
}

func TestPaginationStops(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"data":[`+widget+`],"has_more":true}`)
	})
	for _, err := range c.Widgets.ListPages(t.Context(), demo.WidgetsListParams{}) {
		if err != nil {
			t.Fatal(err)
		}
		break
	}
	if calls.Load() != 1 {
		t.Fatal("prefetched after break")
	}
	var stopped bool
	for _, err := range c.Widgets.ListPages(t.Context(), demo.WidgetsListParams{StartingAfter: demo.Ptr("a")}) {
		if err != nil {
			stopped = strings.Contains(err.Error(), "repeated")
		}
		if calls.Load() > 3 {
			t.Fatal("pagination did not terminate")
		}
	}
	if !stopped || calls.Load() != 2 {
		t.Fatal("missing repeated-cursor error")
	}
}

func TestSSE(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": heartbeat\r\n\r\nid: 42\r\nevent: update\r\ndata: {\r\ndata: \"type\":\"tick\"}\r\n\r\n")
		fmt.Fprint(w, "data: [DONE]\n\ndata: bad\n\n")
	})
	stream, err := c.Widgets.Events.Stream(t.Context(), demo.WidgetsEventsStreamParams{WidgetID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Next() || stream.Value().Type != "tick" || stream.Event() != "update" || stream.ID() != "42" {
		t.Fatalf("event %v, %v", stream.Value(), stream.Err())
	}
	if stream.Next() || stream.Err() != nil {
		t.Fatalf("sentinel: %v", stream.Err())
	}
}

func TestUploadAndDownload(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			return
		}
		f, header, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		body, _ := io.ReadAll(f)
		if string(body) != "example" || header.Filename != "data.txt" || r.FormValue("purpose") != "attachment" {
			t.Errorf("multipart: %q, %q, %q", body, header.Filename, r.FormValue("purpose"))
		}
		if r.Header.Get("Accept") == "application/jsonl" {
			fmt.Fprintln(w, `{"type":"stored"}`)
			fmt.Fprintln(w, `{"type":"done"}`)
			return
		}
		fmt.Fprint(w, "raw bytes")
	})
	params := func() demo.FilesUploadParams {
		return demo.FilesUploadParams{Body: demo.UploadFileRequest{
			File:    demo.File{Name: "data.txt", Reader: strings.NewReader("example")},
			Purpose: demo.Ptr(demo.UploadFileRequestPurposeAttachment),
		}}
	}
	stream, err := c.Files.Upload(t.Context(), params())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for event, err := range stream.All() {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, event.Type)
	}
	if strings.Join(got, ",") != "stored,done" {
		t.Fatal(got)
	}
	reader, err := c.Files.UploadDownload(t.Context(), params())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil || string(data) != "raw bytes" {
		t.Fatalf("download: %s, %v", data, err)
	}
}

func TestCancellationAndConcurrentOptions(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Slow") == "true" {
			<-r.Context().Done()
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+r.Header.Get("X-ID") {
			t.Error("per-request credentials leaked")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprint(i)
			if err := c.Metrics(t.Context(), demo.WithHeader("X-ID", id), demo.WithBearerToken(id)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	err := c.Metrics(t.Context(), demo.WithHeader("X-Slow", "true"), demo.WithTimeout(30*time.Millisecond))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
}
