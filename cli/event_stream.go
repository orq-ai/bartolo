package cli

import (
	"bufio"
	"bytes"
	gocontext "context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/h2non/gentleman.v2"
)

const streamEventsKey = "__stream_events"

// EventStream is a text/event-stream body that has not been read yet. A
// generated operation returns it when its params went through StreamEvents.
type EventStream struct {
	Body io.ReadCloser
}

// Event is one server-sent event: its name, empty when the server sent none,
// and its data lines joined by newlines.
type Event struct {
	Name string
	Data []byte
}

// StreamEvents makes a generated operation called with params return an event
// stream as an unread *EventStream, so the command can print each event as it
// arrives.
func StreamEvents(params *viper.Viper) {
	params.Set(streamEventsKey, true)
}

// IsEventStreamMediaType reports whether a body of this type is server-sent events.
func IsEventStreamMediaType(contentType string) bool {
	return baseMediaType(contentType) == "text/event-stream"
}

// UnmarshalEventResponse is UnmarshalResponse for an operation that can answer
// with server-sent events. Only a caller that asked through StreamEvents gets
// the stream; any other caller, such as an MCP tool, cannot hold one open and
// gets an error instead of a body it would buffer whole.
func UnmarshalEventResponse(resp *gentleman.Response, params *viper.Viper, decoded *interface{}) error {
	if resp.StatusCode >= 400 || !IsEventStreamMediaType(resp.Header.Get("Content-Type")) {
		return UnmarshalResponse(resp, decoded)
	}
	if params == nil || !params.GetBool(streamEventsKey) {
		_ = resp.RawResponse.Body.Close()
		return errors.New("the server answered with an event stream, which this caller cannot read; send the request without streaming")
	}
	*decoded = &EventStream{Body: resp.RawResponse.Body}
	return nil
}

// Each calls fn for every event until the stream ends or sends the data
// "[DONE]", then closes the body. Comments, ids and retry fields are skipped.
func (s *EventStream) Each(fn func(Event) error) error {
	defer s.Body.Close()
	r := bufio.NewReader(s.Body)
	var event Event
	var data [][]byte
	dispatch := func() (bool, error) {
		if data == nil {
			event = Event{}
			return false, nil
		}
		event.Data = bytes.Join(data, []byte("\n"))
		ev := event
		event, data = Event{}, nil
		if string(ev.Data) == "[DONE]" {
			return true, nil
		}
		return false, fn(ev)
	}
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimRight(line, "\r\n")
			if len(line) == 0 {
				if done, err := dispatch(); done || err != nil {
					return err
				}
			} else if line[0] != ':' {
				field, value, _ := bytes.Cut(line, []byte(":"))
				value = bytes.TrimPrefix(value, []byte(" "))
				switch string(field) {
				case "event":
					event.Name = string(value)
				case "data":
					data = append(data, value)
				}
			}
		}
		if errors.Is(err, io.EOF) {
			// A server that closes without the final blank line still sent its last event.
			_, err := dispatch()
			return err
		}
		if err != nil {
			return fmt.Errorf("reading the event stream: %w", err)
		}
	}
}

// failed reports an event that carries an error: one named "error" or
// "response.failed", or JSON data whose type is one of those or that has an
// "error" field. response.failed is how the Responses API ends a run that
// failed; a failed tool call along the way is not the end of the run.
func (e Event) failed() bool {
	if e.Name == "error" || e.Name == "response.failed" {
		return true
	}
	var body struct {
		Type  string          `json:"type"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(e.Data, &body) != nil {
		return false
	}
	return body.Type == "error" || body.Type == "response.failed" || len(body.Error) > 0 && string(body.Error) != "null"
}

// WriteEvents prints the result of a command that can answer with an event
// stream: the data of each event on its own line as it arrives, JSON compacted.
// format prints a result that is not a stream. An event that carries an error
// is printed too, and then fails the command once the stream ends.
func WriteEvents(cmd *cobra.Command, decoded interface{}, format func() error) error {
	stream, ok := decoded.(*EventStream)
	if !ok {
		return format()
	}
	if viper.GetString("jmespath") != "" {
		_ = stream.Body.Close()
		return NewValueError(errors.New("--jmespath cannot filter an event stream; run the command without it, or without streaming"))
	}

	// Closing the body ends the read, so an interrupt does not wait for the stream.
	ctx := cmd.Context()
	if ctx == nil {
		ctx = gocontext.Background()
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer gocontext.AfterFunc(ctx, func() { _ = stream.Body.Close() })()

	var failure []byte
	var buf bytes.Buffer
	err := stream.Each(func(e Event) error {
		buf.Reset()
		if json.Compact(&buf, e.Data) != nil {
			buf.Reset()
			buf.Write(e.Data)
		}
		buf.WriteByte('\n')
		if e.failed() && failure == nil {
			failure = bytes.Clone(bytes.TrimSpace(buf.Bytes()))
		}
		_, err := Stdout.Write(buf.Bytes())
		return err
	})
	if ctx.Err() != nil {
		return errors.New("interrupted")
	}
	if err != nil {
		return err
	}
	if failure != nil {
		return fmt.Errorf("the stream sent an error: %s", failure)
	}
	return nil
}
