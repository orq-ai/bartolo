package runtime

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const maxEventBytes = 16 << 20

type streamFormat int

const (
	jsonLines streamFormat = iota
	eventData
	eventFrame
)

// Stream reads one SSE event or JSON line at a time. Close it when leaving a
// Next loop early. All closes it automatically, including on an early break.
type Stream[T any] struct {
	body      io.ReadCloser
	scanner   *bufio.Scanner
	format    streamFormat
	sentinel  string
	first     bool
	done      bool
	value     T
	event     string
	id        string
	retry     *int64
	err       error
	closeOnce sync.Once
	closeErr  error
}

func openStream[T any](resp *http.Response, format streamFormat, sentinel string) *Stream[T] {
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), maxEventBytes)
	return &Stream[T]{body: resp.Body, scanner: scanner, format: format, sentinel: sentinel, first: true}
}

// Next advances to the next value. After Next returns false, call Err.
func (s *Stream[T]) Next() bool {
	if s.done {
		return false
	}
	s.event = ""
	s.retry = nil
	data, err := s.nextData()
	if err == nil && (s.sentinel == "" || strings.TrimSpace(data) != s.sentinel) {
		var value T
		payload := []byte(data)
		if s.format == eventFrame {
			payload = s.frame(payload)
		}
		if err = json.Unmarshal(payload, &value); err == nil {
			s.value = value
			return true
		}
		if text, ok := any(&value).(*string); s.format == eventData && ok {
			*text = data
			s.value = value
			return true
		}
		err = fmt.Errorf("decode stream event: %w", err)
	}
	s.done = true
	if !errors.Is(err, io.EOF) {
		s.err = err
	}
	if err := s.Close(); s.err == nil {
		s.err = err
	}
	return false
}

func (s *Stream[T]) nextData() (string, error) {
	var data strings.Builder
	for s.scanner.Scan() {
		line := s.scanner.Text()
		if s.first {
			line = strings.TrimPrefix(line, "\uFEFF")
			s.first = false
		}
		if s.format == jsonLines {
			if strings.TrimSpace(line) != "" {
				return line, nil
			}
			continue
		}
		if line == "" {
			if data.Len() > 0 {
				return strings.TrimSuffix(data.String(), "\n"), nil
			}
			s.event = ""
			s.retry = nil
			continue
		}
		field, v, _ := strings.Cut(line, ":")
		v = strings.TrimPrefix(v, " ")
		switch field {
		case "event":
			s.event = v
		case "id":
			if !strings.ContainsRune(v, 0) {
				s.id = v
			}
		case "retry":
			if ms, err := strconv.ParseInt(v, 10, 64); err == nil && ms >= 0 {
				s.retry = &ms
			}
		case "data":
			if data.Len()+len(v) > maxEventBytes {
				return "", errors.New("SSE event exceeds 16 MiB")
			}
			data.WriteString(v)
			data.WriteByte('\n')
		}
	}
	if err := s.scanner.Err(); err != nil {
		return "", err
	}
	if data.Len() > 0 {
		return strings.TrimSuffix(data.String(), "\n"), nil
	}
	return "", io.EOF
}

// frame reconstructs an envelope only when the schema models SSE fields.
func (s *Stream[T]) frame(data []byte) []byte {
	frame := map[string]any{}
	if s.event != "" {
		frame["event"] = s.event
	}
	if s.id != "" {
		frame["id"] = s.id
	}
	if s.retry != nil {
		frame["retry"] = *s.retry
	}
	if json.Valid(data) {
		frame["data"] = json.RawMessage(data)
	} else {
		frame["data"] = string(data)
	}
	payload, _ := json.Marshal(frame)
	return payload
}

// Value is the value decoded by the last successful Next.
func (s *Stream[T]) Value() T { return s.value }

// Event returns the current SSE event name, or an empty string for JSON lines.
func (s *Stream[T]) Event() string { return s.event }

// ID returns the last SSE event ID.
func (s *Stream[T]) ID() string { return s.id }

// Err reports a read or decoding error, excluding a clean end of stream.
func (s *Stream[T]) Err() error { return s.err }

// Close releases the response body. It is safe to call more than once.
func (s *Stream[T]) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.body.Close() })
	return s.closeErr
}

// All iterates over the remaining stream values, yielding a terminal error once.
func (s *Stream[T]) All() iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		defer closeBody(s)
		for s.Next() {
			if !yield(s.Value(), nil) {
				return
			}
		}
		if s.err != nil {
			var zero T
			yield(zero, s.err)
		}
	}
}
