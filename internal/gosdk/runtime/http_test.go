package runtime

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func mockResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func stub(t *testing.T, run roundTripFunc, opts ...Option) *transport {
	t.Helper()
	d := defaults{
		servers: []string{"https://example.test/"},
		schemes: map[string]authScheme{
			"token":  {kind: "apiKey", in: "query", name: "token"},
			"apiKey": {kind: "apiKey", in: "header", name: "X-Key"},
		},
	}
	c, err := newTransport(d, append(opts, WithHTTPClient(&http.Client{Transport: run})))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestOnlyExpectedCredentialsAreSent(t *testing.T) {
	sentinel := errors.New("offline")
	c := stub(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("token") != "sensitive" {
			t.Error("wrong token")
		}
		return nil, sentinel
	}, WithAPIKey("apiKey", "separate"))
	r := request{method: "GET", path: "/test", security: [][]string{{"token"}}}
	if _, err := c.do(t.Context(), r, nil); err == nil || !strings.Contains(err.Error(), "missing credentials") {
		t.Fatalf("wrong API key used across schemes: %v", err)
	}
	_, err := c.do(t.Context(), r, []Option{WithAPIKey("token", "sensitive")})
	if !errors.Is(err, sentinel) || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("request error: %v", err)
	}
}

func TestNoRedirectByDefault(t *testing.T) {
	var calls int
	c := stub(t, func(r *http.Request) (*http.Response, error) {
		calls++
		resp := mockResponse(302, "")
		resp.Header.Set("Location", "https://other.example.test")
		return resp, nil
	}, WithAPIKey("apiKey", "private"))
	_, err := c.do(t.Context(), request{method: "GET", path: "/start", security: [][]string{{"apiKey"}}}, nil)
	var apiError *APIError
	if !errors.As(err, &apiError) || apiError.StatusCode != 302 || calls != 1 {
		t.Fatalf("redirect: %v (%d calls)", err, calls)
	}
}

func TestReplayBodyAndRetryAfter(t *testing.T) {
	var calls int
	c := stub(t, func(req *http.Request) (*http.Response, error) {
		calls++
		defer closeBody(req.Body)
		body, err := io.ReadAll(req.Body)
		if err != nil || string(body) != `{"key":true}` {
			t.Fatalf("attempt %d: body %s, %v", calls, body, err)
		}
		if calls == 1 {
			resp := mockResponse(503, "retry")
			resp.Header.Set("Retry-After", "0")
			return resp, nil
		}
		return mockResponse(200, `"ok"`), nil
	}, WithRetries(1), WithHeader("Idempotency-Key", "x"))
	resp, err := c.do(t.Context(), request{
		method: "POST", path: "/create", body: payload{encoding: "json", value: map[string]bool{"key": true}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := readJSON[string](resp)
	if err != nil || *data != "ok" || calls != 2 {
		t.Fatalf("replayed: %v, %v (%d)", data, err, calls)
	}
}

func TestRetryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := stub(t, func(r *http.Request) (*http.Response, error) {
		resp := mockResponse(429, "limited")
		resp.Header.Set("Retry-After", "15")
		cancel()
		return resp, nil
	}, WithRetries(2))
	_, err := c.do(ctx, request{method: "GET", path: "/retry"}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestExcessiveRetryAfterPreservesAPIError(t *testing.T) {
	for _, delay := range []string{"61", "100000", strings.Repeat("9", 80), time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)} {
		t.Run(delay, func(t *testing.T) {
			calls := 0
			c := stub(t, func(*http.Request) (*http.Response, error) {
				calls++
				resp := mockResponse(429, "limited")
				resp.Header.Set("Retry-After", delay)
				return resp, nil
			}, WithTimeout(0), WithRetries(2))
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			_, err := c.do(ctx, request{method: "GET", path: "/retry"}, nil)
			var api *APIError
			if !errors.As(err, &api) || api.StatusCode != 429 || string(api.Body) != "limited" || api.Header.Get("Retry-After") != delay || calls != 1 {
				t.Fatalf("got %v after %d requests, want original HTTP 429", err, calls)
			}
		})
	}
	resp := mockResponse(503, "")
	resp.Header.Set("Retry-After", "60")
	if delay, ok := backoff(0, resp); !ok || delay != time.Minute {
		t.Errorf("expected a one minute retry, got %v, %v", delay, ok)
	}
}

func TestReaderLifetime(t *testing.T) {
	var ctx context.Context
	c := stub(t, func(r *http.Request) (*http.Response, error) {
		ctx = r.Context()
		return mockResponse(200, "abc"), nil
	}, WithTimeout(time.Minute))
	resp, err := c.do(t.Context(), request{method: "GET", path: "/demo"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Fatal("canceled before reading")
	}
	text, err := readText(resp)
	if err != nil || *text != "abc" || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("bad lifetime: %v %v", err, ctx.Err())
	}
	if err := discard(mockResponse(204, "")); err != nil {
		t.Fatal(err)
	}
}

func TestErrorModelAndBoundedBody(t *testing.T) {
	r := request{errors: map[string]errorDecoder{"default": decodeError[string]}}
	if model := r.apiError(mockResponse(503, `"failed"`)).Value; model == nil || *model.(*string) != "failed" {
		t.Errorf("error model %v", model)
	}
	e := r.apiError(mockResponse(504, strings.Repeat("x", 2<<20)))
	if len(e.Body) != 1<<20 || e.Value != nil {
		t.Errorf("raw error bytes %d", len(e.Body))
	}
}

func TestParameterStyles(t *testing.T) {
	for _, tc := range []struct {
		name, style string
		explode     bool
		value       any
		want        string
	}{
		{name: "label", style: "label", value: []string{"a", "b/c"}, explode: true, want: "/things/.a.b%2Fc"},
		{name: "simple", style: "simple", value: map[string]int{"b": 2, "a": 1}, want: "/things/a,1,b,2"},
		{name: "matrix", style: "matrix", value: []int{1, 2}, explode: true, want: "/things/;id=1;id=2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, _, _, err := encodeParameters("/things/{id}", []parameter{{in: "path", name: "id", value: tc.value, style: tc.style, explode: tc.explode}})
			if err != nil || path != tc.want {
				t.Fatalf("path %q %v, want %q", path, err, tc.want)
			}
		})
	}
}

func TestAuthenticatorAndResponseHooks(t *testing.T) {
	var auth, calls, observed int
	c := stub(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			if r.Header.Get("X-Fresh") != "first" {
				t.Error("initial credentials missing")
			}
			reply := mockResponse(503, "retry")
			reply.Header.Set("Retry-After", "0")
			return reply, nil
		}
		if calls == 2 && r.Header.Get("X-Fresh") != "second" {
			t.Error("did not refresh")
		}
		if calls == 3 && r.Header.Get("X-Fresh") != "" {
			t.Error("authenticated a public call")
		}
		reply := mockResponse(204, "")
		reply.Header.Set("X-Request-ID", "abc")
		return reply, nil
	}, WithRetries(1), WithAuthenticator("token", func(r *http.Request) error {
		auth++
		value := "first"
		if auth > 1 {
			value = "second"
		}
		r.Header.Set("X-Fresh", value)
		return nil
	}), WithResponseHook(func(r *http.Response) error {
		observed++
		if r.Header.Get("X-Request-ID") != "abc" {
			t.Error("hook saw an intermediate response")
		}
		return nil
	}))
	for _, security := range [][][]string{{{"token"}}, nil} {
		resp, err := c.do(t.Context(), request{method: "GET", path: "/test", security: security}, nil)
		if err != nil {
			t.Fatal(err)
		}
		closeBody(resp.Body)
	}
	if auth != 2 || calls != 3 || observed != 2 {
		t.Fatalf("auth=%d calls=%d observed=%d", auth, calls, observed)
	}
}
