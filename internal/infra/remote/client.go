package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Client is safe to share. Constructors reject redirects and insecure
// credential destinations. Errors never include headers or response bodies.
type Client struct {
	server, token, agent, tokenFile string
	http                            *http.Client
}

func NewClient(server, token, agent string, transport http.RoundTripper) (*Client, error) {
	u, err := url.Parse(server)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(server, "{}") {
		return nil, errors.New("set an absolute API base URL without credentials, query, or fragment")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, errors.New("API base URL must use HTTPS except on loopback")
	}
	if strings.ContainsAny(token, "\n\r") {
		return nil, errors.New("invalid API token")
	}
	return &Client{server: strings.TrimRight(server, "/"), token: token, agent: agent, http: &http.Client{
		Transport: transport, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// WithTokenFile rereads a projected Secret for each operation. Never fall
// back to a stale environment token when the projection is missing.
func (c *Client) WithTokenFile(name string) *Client {
	copy := *c
	copy.tokenFile = name
	return &copy
}

var errCredential = errors.New("API token file is missing, empty, or invalid")
var errToken = errors.New("API token required")

func (c *Client) credential(optional bool) (string, error) {
	token := c.token
	if c.tokenFile != "" {
		data, err := os.ReadFile(c.tokenFile)
		if optional && errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		token = strings.TrimRight(string(data), "\r\n")
		if err != nil || token == "" || strings.ContainsAny(token, "\r\n") {
			return "", errCredential
		}
	}
	if token == "" && !optional {
		return "", errToken
	}
	return token, nil
}

func (c *Client) CheckCredentials() error {
	_, err := c.credential(false)
	return err
}

type HTTPError struct {
	Status          int
	Code, RequestID string
	RetryAfter      time.Duration
}

func (e *HTTPError) Error() string {
	msg := fmt.Sprintf("API returned HTTP %d", e.Status)
	if e.Code != "" {
		msg += " (" + e.Code + ")"
	}
	if e.RequestID != "" {
		msg += ", request " + e.RequestID
	}
	return msg
}

// Only expose recognized machine codes and opaque request IDs. Never include
// echoed input, server messages, credentials, or arbitrary header values.
var requestID = regexp.MustCompile(`^(?:[0-9A-HJKMNP-TV-Z]{26}|[0-9A-Fa-f]{8}-(?:[0-9A-Fa-f]{4}-){3}[0-9A-Fa-f]{12})$`)
var creationKey = regexp.MustCompile(`^[!-~]{1,255}$`)

func ValidCreationKey(key string) bool {
	return creationKey.MatchString(key) && !strings.Contains(key, ",")
}

func responseError(resp *http.Response) *HTTPError {
	defer resp.Body.Close()
	e := &HTTPError{Status: resp.StatusCode}
	var payload struct {
		Code      string `json:"code"`
		RequestID string `json:"request_id"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&payload)
	switch payload.Code {
	case "quota_exceeded", "invalid_request_body", "rate_limit_exceeded", "idempotency_key_reused", "permission_denied", "unauthenticated", "invalid_argument", "already_exists":
		e.Code = payload.Code
	}
	for _, v := range []string{resp.Header.Get("X-Request-ID"), payload.RequestID} {
		if requestID.MatchString(v) {
			e.RequestID = v
			break
		}
	}
	if h := resp.Header.Get("Retry-After"); h != "" {
		if n, err := strconv.ParseUint(h, 10, 31); err == nil {
			e.RetryAfter = time.Duration(n) * time.Second
		} else if target, err := http.ParseTime(h); err == nil {
			e.RetryAfter = max(time.Until(target), 0)
		}
	}
	return e
}

// unsentError marks a local failure raised before any request left the client.
type unsentError struct{ error }

func (e unsentError) Unwrap() error { return e.error }

// Rejected distinguishes a definite client rejection from a write that may
// have reached the server. A conflict can refer to an earlier committed write.
func Rejected(err error) bool {
	var unsent unsentError
	if errors.As(err, &unsent) {
		return true
	}
	var e *HTTPError
	if !errors.As(err, &e) {
		return false
	}
	switch e.Status {
	case 400, 401, 402, 403, 404, 405, 406, 410, 413, 415, 422:
		return true
	}
	return false
}

// Unauthorized reports a missing, invalid or insufficient credential. Rotating
// the credential can fix it without any change to the resource.
func Unauthorized(err error) bool {
	if errors.Is(err, errCredential) || errors.Is(err, errToken) {
		return true
	}
	var e *HTTPError
	return errors.As(err, &e) && (e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden)
}

func RetryDelay(err error) time.Duration {
	var e *HTTPError
	if errors.As(err, &e) {
		return e.RetryAfter
	}
	return 0
}

func Conflict(err error) bool {
	var e *HTTPError
	return errors.As(err, &e) && e.Status == http.StatusConflict
}

func Throttled(err error) bool {
	var e *HTTPError
	return errors.As(err, &e) && e.Status == http.StatusTooManyRequests
}

func backoff(ctx context.Context, attempt int, minimum time.Duration) error {
	delay := max(minimum, time.Duration(1<<attempt)*250*time.Millisecond)
	timer := time.NewTimer(delay + rand.N(150*time.Millisecond))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func Missing(err error) bool {
	var e *HTTPError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

var parameter = regexp.MustCompile(`\{([^{}]+)\}`)

func (r Resource) endpoint(a Action, id string, values map[string]any) (string, error) {
	var invalid bool
	path := parameter.ReplaceAllStringFunc(a.Path, func(key string) string {
		name := key[1 : len(key)-1]
		v := id
		if name != r.IDParam {
			v, _ = values[name].(string)
		}
		if !validID(v) {
			invalid = true
		}
		return url.PathEscape(v)
	})
	if invalid {
		return "", errors.New("missing or unsafe path parameter")
	}
	return path, nil
}

func (c *Client) Create(ctx context.Context, r Resource, values map[string]any, key string) (string, error) {
	return c.create(ctx, r, values, key, true)
}

// CreateOnce leaves backoff and retries to a durable controller.
func (c *Client) CreateOnce(ctx context.Context, r Resource, values map[string]any, key string) (string, error) {
	return c.create(ctx, r, values, key, false)
}

func (c *Client) create(ctx context.Context, r Resource, values map[string]any, key string, retry bool) (string, error) {
	if err := r.Validate(values); err != nil {
		return "", unsentError{err}
	}
	if r.Create.Idempotent && !ValidCreationKey(key) {
		return "", unsentError{errors.New("set a stable idempotency key of 1–255 printable ASCII characters without spaces or commas")}
	}
	action := r.Create
	action.Idempotent = action.Idempotent && retry
	obj, err := c.call(ctx, r, action, "", values, r.Body(values, false), key, true)
	if err != nil {
		return "", err
	}
	return r.Identifier(obj)
}

func (c *Client) Read(ctx context.Context, r Resource, id string, values map[string]any) (map[string]any, error) {
	obj, err := c.call(ctx, r, r.Read, id, values, nil, "", true)
	if err != nil {
		return nil, err
	}
	got, err := r.Identifier(obj)
	if err != nil {
		return nil, err
	}
	if got != id {
		return nil, errors.New("read returned a different resource ID")
	}
	return obj, nil
}

func (c *Client) Update(ctx context.Context, r Resource, id string, values map[string]any) error {
	for _, f := range r.Fields {
		if v, ok := values[f.Wire]; ok && f.Mutable && f.UpdateShape != nil && !f.UpdateShape.Valid(v) {
			return fmt.Errorf("%s violates its update schema", f.Wire)
		}
	}
	_, err := c.call(ctx, r, r.Update, id, values, r.Body(values, true), "", false)
	return err
}

func (c *Client) Delete(ctx context.Context, r Resource, id string, values map[string]any) error {
	_, err := c.call(ctx, r, r.Delete, id, values, nil, "", false)
	if Missing(err) {
		return nil
	}
	return err
}

func (c *Client) call(ctx context.Context, r Resource, a Action, id string, values, body map[string]any, key string, object bool) (map[string]any, error) {
	if a.Method == "" {
		return nil, unsentError{errors.New("operation is not configured")}
	}
	path, err := r.endpoint(a, id, values)
	if err != nil {
		return nil, unsentError{err}
	}
	var token string
	if a.Header != "" {
		token, err = c.credential(a.OptionalAuth)
		if err != nil {
			return nil, unsentError{err}
		}
	}
	var data []byte
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return nil, unsentError{errors.New("cannot encode API request")}
		}
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, a.Method, c.server+path, bytes.NewReader(data))
		if err != nil {
			return nil, unsentError{errors.New("cannot construct API request")}
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.agent)
		if data != nil {
			req.Header.Set("Content-Type", a.MediaType)
		}
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
			if !a.Idempotent {
				// net/http otherwise treats the header as permission to replay a write.
				req.GetBody = nil
			}
		}
		if a.Header != "" && token != "" {
			req.Header.Set(a.Header, a.Prefix+token)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if (a.Idempotent || a.Method == "GET") && attempt < 2 {
				if err := backoff(ctx, attempt, 0); err != nil {
					return nil, err
				}
				continue
			}
			return nil, errors.New("API request failed, check endpoint, TLS, and connectivity")
		}
		status := resp.StatusCode
		if status >= 200 && status < 300 {
			defer resp.Body.Close()
			if !object {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 65536))
				return nil, nil
			}
			var result map[string]any
			dec := json.NewDecoder(io.LimitReader(resp.Body, 16<<20))
			dec.UseNumber()
			if err := dec.Decode(&result); err != nil || result == nil {
				return nil, errors.New("expected a JSON object in API response")
			}
			if r.ResponsePath != "" {
				for _, field := range strings.Split(r.ResponsePath, ".") {
					result, _ = result[field].(map[string]any)
					if result == nil {
						return nil, errors.New("response_path does not select an object")
					}
				}
			}
			return result, nil
		}
		apiErr := responseError(resp)
		transient := status == 408 || status == 429 || status == 500 || status == 502 || status == 503 || status == 504
		// A throttled POST without a replay contract goes back to the caller. The
		// operator retries it later from durable status, Terraform reports it.
		canRetry := a.Method == "GET" || a.Idempotent || (status == 429 && a.Method != "POST")
		if attempt >= 2 || !transient || apiErr.RetryAfter > 60*time.Second || !canRetry {
			return nil, apiErr
		}
		if err := backoff(ctx, attempt, apiErr.RetryAfter); err != nil {
			return nil, err
		}
	}
}
