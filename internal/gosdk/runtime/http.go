package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func closeBody(body io.Closer) { _ = body.Close() }

type request struct {
	method   string
	path     string
	params   []parameter
	body     payload
	accept   string
	security [][]string
	timeout  time.Duration
	errors   map[string]errorDecoder
}

// APIError describes a non-2xx response. Value holds a pointer to the declared
// error model when the body matches it. Body retains up to 1 MiB for diagnostics.
type APIError struct {
	StatusCode int
	Header     http.Header
	Body       []byte
	Value      any
}

func (e *APIError) Error() string {
	return fmt.Sprintf("API returned HTTP %d %s", e.StatusCode, http.StatusText(e.StatusCode))
}

type errorDecoder func([]byte) any

func decodeError[T any](data []byte) any {
	var v T
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	return &v
}

func (r request) apiError(resp *http.Response) *APIError {
	defer closeBody(resp.Body)
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	e := &APIError{StatusCode: resp.StatusCode, Header: resp.Header.Clone(), Body: body}
	for _, status := range []string{strconv.Itoa(resp.StatusCode), strconv.Itoa(resp.StatusCode/100) + "XX", "default"} {
		if decode, ok := r.errors[status]; ok {
			if decode != nil {
				e.Value = decode(body)
			}
			break
		}
	}
	return e
}

// cancelBody keeps the timeout alive for streams until the consumer closes them.
type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

func (c *transport) do(ctx context.Context, r request, opts []Option) (*http.Response, error) {
	s, err := c.settings.forCall(r.timeout, opts)
	if err != nil {
		return nil, err
	}
	if s.timeout == 0 {
		return s.send(ctx, r)
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	resp, err := s.send(ctx, r)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

func (s settings) prepare(ctx context.Context, r request) (*http.Request, error) {
	path, query, header, err := encodeParameters(r.path, r.params)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, r.method, s.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.URL.RawQuery = query.Encode()
	req.Header = header
	if r.accept != "" {
		req.Header.Set("Accept", r.accept)
	}
	req.Header.Set("User-Agent", s.agent)
	for key, values := range s.header {
		req.Header[key] = append([]string(nil), values...)
	}
	if err := r.body.attach(req); err != nil {
		return nil, err
	}
	return req, nil
}

func (s settings) send(ctx context.Context, r request) (*http.Response, error) {
	req, err := s.prepare(ctx, r)
	if err != nil {
		return nil, err
	}
	client := *s.httpClient
	// A redirect could copy a custom API-key header to another host.
	if client.CheckRedirect == nil {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	for attempt := 0; ; attempt++ {
		current := req.Clone(ctx)
		if attempt > 0 && req.Body != nil {
			current.Body, err = req.GetBody()
			if err != nil {
				return nil, err
			}
		}
		if err := s.beforeSend(current, r.security); err != nil {
			if current.Body != nil {
				closeBody(current.Body)
			}
			return nil, err
		}
		resp, err := client.Do(current)
		retry := attempt < s.retries && replayable(current) && transient(resp, err)
		if req.Body != nil && req.GetBody == nil {
			retry = false
		}
		if !retry {
			return s.finishResponse(r, resp, err)
		}
		if ctx.Err() != nil {
			if resp != nil {
				closeBody(resp.Body)
			}
			return nil, ctx.Err()
		}
		delay, allowed := backoff(attempt, resp)
		if !allowed {
			return s.finishResponse(r, resp, err)
		}
		if resp != nil {
			closeBody(resp.Body)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (s settings) beforeSend(req *http.Request, security [][]string) error {
	if err := s.authenticate(req, security); err != nil {
		return err
	}
	for _, hook := range s.hooks {
		if err := hook(req); err != nil {
			return fmt.Errorf("request hook: %w", err)
		}
	}
	return nil
}

func (s settings) finishResponse(r request, resp *http.Response, err error) (*http.Response, error) {
	if err != nil {
		// An API key may be in the query string of a url.Error.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return nil, fmt.Errorf("%s request failed: %w", r.method, urlErr.Err)
		}
		return nil, err
	}
	for _, hook := range s.responses {
		if err := hook(resp); err != nil {
			closeBody(resp.Body)
			return nil, fmt.Errorf("response hook: %w", err)
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, r.apiError(resp)
	}
	return resp, nil
}

func replayable(req *http.Request) bool {
	if req.Body != nil && req.GetBody == nil {
		return false
	}
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions, http.MethodTrace:
		return true
	}
	return req.Header.Get("Idempotency-Key") != ""
}

func transient(resp *http.Response, err error) bool {
	if err != nil {
		return !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
	}
	switch resp.StatusCode {
	case 408, 429, 500, 502, 503, 504:
		return true
	}
	return false
}

// A retry must respect the server's minimum delay. If it asks us to wait
// longer than a minute, let the caller decide when to try the request again.
func backoff(attempt int, resp *http.Response) (time.Duration, bool) {
	const maxDelay = time.Minute
	if resp != nil {
		v := strings.TrimSpace(resp.Header.Get("Retry-After"))
		if n, err := strconv.ParseUint(v, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
			if n > uint64(maxDelay/time.Second) {
				return 0, false
			}
			return time.Duration(n) * time.Second, true
		}
		if date, err := http.ParseTime(v); err == nil {
			delay := max(0, time.Until(date))
			return delay, delay <= maxDelay
		}
	}
	limit := 200 * time.Millisecond << min(attempt, 5)
	return limit/2 + rand.N(limit/2), true
}

func readJSON[T any](resp *http.Response) (*T, error) {
	defer closeBody(resp.Body)
	if resp.StatusCode == http.StatusNoContent || resp.Request != nil && resp.Request.Method == http.MethodHead {
		return nil, nil
	}
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return nil, fmt.Errorf("decode HTTP %d JSON response: %w", resp.StatusCode, err)
	}
	return &v, nil
}

func readText(resp *http.Response) (*string, error) {
	defer closeBody(resp.Body)
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	v := string(data)
	return &v, nil
}

func discard(resp *http.Response) error {
	defer closeBody(resp.Body)
	_, err := io.Copy(io.Discard, resp.Body)
	return err
}
