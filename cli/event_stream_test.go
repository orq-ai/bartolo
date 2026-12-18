package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"github.com/spf13/viper"
	"gopkg.in/h2non/gentleman.v2"
)

func eventCall(t *testing.T, client *gentleman.Client, url string, params *viper.Viper) (interface{}, error) {
	t.Helper()
	resp, err := client.Post().URL(url).Do()
	if err != nil {
		t.Fatal(err)
	}
	var decoded interface{}
	err = UnmarshalEventResponse(resp, params, &decoded)
	return decoded, err
}

func streamingEvents() *viper.Viper {
	params := viper.New()
	StreamEvents(params)
	return params
}

func collect(t *testing.T, body string) []Event {
	t.Helper()
	var events []Event
	err := (&EventStream{Body: io.NopCloser(strings.NewReader(body))}).Each(func(e Event) error {
		events = append(events, e)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestIsEventStreamMediaType(t *testing.T) {
	for contentType, want := range map[string]bool{
		"text/event-stream":                true,
		"Text/Event-Stream; charset=utf-8": true,
		"application/json":                 false,
		"":                                 false,
	} {
		if got := IsEventStreamMediaType(contentType); got != want {
			t.Errorf("IsEventStreamMediaType(%q) = %v, want %v", contentType, got, want)
		}
	}
}

func TestEventStreamEach(t *testing.T) {
	cases := []struct {
		name, body string
		want       []Event
	}{
		{"named events", "event: a\ndata: {\"x\":1}\n\nevent: b\ndata: 2\n\n", []Event{{"a", []byte(`{"x":1}`)}, {"b", []byte("2")}}},
		{"data lines are joined", "data: one\ndata: two\n\n", []Event{{"", []byte("one\ntwo")}}},
		{"crlf and no space after the colon", "event:a\r\ndata:1\r\n\r\n", []Event{{"a", []byte("1")}}},
		{"comments, ids and retry are skipped", ": ping\nid: 7\nretry: 10\ndata: 1\n\n", []Event{{"", []byte("1")}}},
		{"an event without data is dropped", "event: a\n\ndata: 1\n\n", []Event{{"", []byte("1")}}},
		{"an event with empty data is dropped", "data:\n\ndata: 1\n\n", []Event{{"", []byte("1")}}},
		{"done ends the stream", "data: 1\n\ndata: [DONE]\n\ndata: 2\n\n", []Event{{"", []byte("1")}}},
		{"the last event needs no blank line", "data: 1\n\ndata: 2", []Event{{"", []byte("1")}, {"", []byte("2")}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := collect(t, c.body)
			if len(got) != len(c.want) {
				t.Fatalf("got %d events %q, want %q", len(got), got, c.want)
			}
			for i := range got {
				if got[i].Name != c.want[i].Name || string(got[i].Data) != string(c.want[i].Data) {
					t.Errorf("event %d = %q, want %q", i, got[i], c.want[i])
				}
			}
		})
	}
}

func TestUnmarshalEventResponse(t *testing.T) {
	url := serve(t, "text/event-stream", "data: 1\n\n")
	decoded, err := eventCall(t, gentleman.New(), url, streamingEvents())
	if _, ok := decoded.(*EventStream); !ok || err != nil {
		t.Fatalf("got %#v, %v; want an *EventStream", decoded, err)
	}
	decoded.(*EventStream).Body.Close()

	// An MCP tool calls the operation without StreamEvents.
	if decoded, err := eventCall(t, gentleman.New(), url, viper.New()); err == nil || decoded != nil {
		t.Errorf("got %#v, %v; want an error", decoded, err)
	}

	decoded, err = eventCall(t, gentleman.New(), serve(t, "application/json", `{"a":1}`), streamingEvents())
	if m, ok := decoded.(map[string]interface{}); !ok || m["a"] != float64(1) || err != nil {
		t.Errorf("a JSON answer must be decoded: got %#v, %v", decoded, err)
	}
}

// The first event must be readable while the server is still sending, with
// --verbose too.
func TestEventStreamStreams(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: 1\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer srv.Close()
	defer close(release)

	prevClient, prevLog := Client, zlog.Logger
	zlog.Logger = zerolog.Nop()
	viper.Set("verbose", true)
	t.Cleanup(func() { Client, zlog.Logger = prevClient, prevLog; viper.Set("verbose", false) })
	Client = gentleman.New()
	LogMiddleware(false)

	start := time.Now()
	decoded, err := eventCall(t, Client, srv.URL, streamingEvents())
	if err != nil {
		t.Fatal(err)
	}
	stream := decoded.(*EventStream)
	errStop := errors.New("stop")
	err = stream.Each(func(e Event) error {
		if string(e.Data) != "1" {
			t.Errorf("first event = %q", e.Data)
		}
		return errStop
	})
	if !errors.Is(err, errStop) {
		t.Errorf("err = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the first event waited for the server to finish")
	}
}

func TestWriteEvents(t *testing.T) {
	cmd, stdout := outputCmd(t, "")
	body := "event: response.created\ndata: {\"type\": \"response.created\",\ndata: \"id\": 1}\n\ndata: plain\ndata: text\n\ndata: [DONE]\n\n"
	err := WriteEvents(cmd, &EventStream{Body: io.NopCloser(strings.NewReader(body))}, nil)
	want := "{\"type\":\"response.created\",\"id\":1}\n\"plain\\ntext\"\n"
	if err != nil || stdout.String() != want {
		t.Errorf("got %q, %v; want %q", stdout, err, want)
	}

	cmd, stdout = outputCmd(t, "")
	formatted := false
	if err := WriteEvents(cmd, map[string]interface{}{}, func() error { formatted = true; return nil }); err != nil || !formatted {
		t.Errorf("a JSON answer must go to format: %v, %v", formatted, err)
	}
}

func TestWriteEventsFailsOnErrorEvent(t *testing.T) {
	for name, body := range map[string]string{
		"error event":                 "data: 1\n\nevent: error\ndata: {\"message\":\"boom\"}\n\n",
		"error type":                  "data: {\"type\":\"error\",\"message\":\"boom\"}\n\n",
		"error field":                 "data: {\"error\":{\"message\":\"boom\"}}\n\ndata: [DONE]\n\n",
		"failed response":             "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"message\":\"boom\"}}}\n\n",
		"agent errored":               "data: {\"type\":\"event.agents.errored\",\"data\":{\"error\":\"boom\",\"code\":500}}\n\n",
		"agent timeout":               "data: {\"type\":\"agents.timeout\",\"data\":{\"message\":\"boom\"}}\n\n",
		"more events after the error": "event: error\ndata: {\"message\":\"boom\"}\n\ndata: 2\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			cmd, stdout := outputCmd(t, "")
			err := WriteEvents(cmd, &EventStream{Body: io.NopCloser(strings.NewReader(body))}, nil)
			if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(stdout.String(), "boom") {
				t.Errorf("err = %v, stdout = %q", err, stdout)
			}
		})
	}

	cmd, _ := outputCmd(t, "")
	body := "data: {\"type\":\"response.created\",\"error\":null}\n\ndata: {\"error\":\"\"}\n\ndata: {\"type\":\"mcp_call.failed\"}\n\n"
	if err := WriteEvents(cmd, &EventStream{Body: io.NopCloser(strings.NewReader(body))}, nil); err != nil {
		t.Errorf("an empty error field or a failed tool call is not an error: %v", err)
	}
}

func TestWriteEventsRejectsQuery(t *testing.T) {
	cmd, stdout := outputCmd(t, "")
	viper.Set("jmespath", "a")
	t.Cleanup(func() { viper.Set("jmespath", nil) })
	err := WriteEvents(cmd, &EventStream{Body: io.NopCloser(strings.NewReader("data: 1\n\n"))}, nil)
	if err == nil || !strings.Contains(err.Error(), "--jmespath cannot filter an event stream") || stdout.Len() != 0 {
		t.Errorf("err = %v, stdout = %q", err, stdout)
	}
}

func TestWriteEventsInterrupted(t *testing.T) {
	cmd, stdout := outputCmd(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	cmd.SetContext(ctx)
	body, w := io.Pipe()
	defer time.AfterFunc(3*time.Second, func() { _ = w.Close() }).Stop()
	go func() {
		_, _ = w.Write([]byte("data: 1\n\n"))
		cancel()
	}()
	start := time.Now()
	err := WriteEvents(cmd, &EventStream{Body: body}, nil)
	if err == nil || err.Error() != "interrupted" || stdout.String() != "1\n" {
		t.Errorf("err = %v, stdout = %q", err, stdout)
	}
	if time.Since(start) > time.Second {
		t.Error("the interrupt waited for the stream to end")
	}
}

// Native OpenAI Responses streams end after response.completed with no [DONE].
func TestEventStreamWithoutDone(t *testing.T) {
	cmd, stdout := outputCmd(t, "")
	body := "event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n"
	err := WriteEvents(cmd, &EventStream{Body: io.NopCloser(strings.NewReader(body))}, nil)
	if err != nil || stdout.String() != "{\"type\":\"response.completed\"}\n" {
		t.Errorf("got %q, %v", stdout, err)
	}
}
