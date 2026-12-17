package runtime

import (
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type defaults struct {
	servers []string
	schemes map[string]authScheme
	agent   string
	timeout time.Duration
	retries int
}

type settings struct {
	defaults
	baseURL        string
	httpClient     *http.Client
	header         http.Header
	hooks          []func(*http.Request) error
	credentials    map[string]string
	authenticators map[string]func(*http.Request) error
	responses      []func(*http.Response) error
	timeoutSet     bool
}

type transport struct {
	settings settings
}

func newTransport(d defaults, opts []Option) (*transport, error) {
	s := settings{
		defaults:       d,
		httpClient:     http.DefaultClient,
		credentials:    make(map[string]string),
		authenticators: make(map[string]func(*http.Request) error),
		header:         make(http.Header),
	}
	if len(d.servers) > 0 {
		s.baseURL = d.servers[0]
	}
	if err := s.apply(opts); err != nil {
		return nil, err
	}
	return &transport{settings: s}, nil
}

// Option configures a client or overrides a setting for one call.
type Option func(*settings) error

func (s *settings) apply(opts []Option) error {
	for _, opt := range opts {
		if opt == nil {
			return errors.New("nil SDK option")
		}
		if err := opt(s); err != nil {
			return err
		}
	}
	u, err := url.Parse(s.baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("expected an absolute HTTP(S) server URL, use WithBaseURL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("server URL must not contain credentials, query or fragment")
	}
	s.baseURL = strings.TrimRight(s.baseURL, "/")
	return nil
}

// forCall isolates per-request overrides so one client can serve concurrent calls.
func (s settings) forCall(timeout time.Duration, opts []Option) (settings, error) {
	if timeout > 0 && !s.timeoutSet {
		s.timeout = timeout
	}
	if len(opts) == 0 {
		return s, nil
	}
	s.header = s.header.Clone()
	s.credentials = maps.Clone(s.credentials)
	s.hooks = slices.Clone(s.hooks)
	s.responses = slices.Clone(s.responses)
	s.authenticators = maps.Clone(s.authenticators)
	err := s.apply(opts)
	return s, err
}

// WithBaseURL selects an absolute server URL, including any base path.
func WithBaseURL(raw string) Option {
	return func(s *settings) error {
		s.baseURL = raw
		return nil
	}
}

// WithServer selects a server from the OpenAPI document by zero-based index.
func WithServer(index int) Option {
	return func(s *settings) error {
		if index < 0 || index >= len(s.servers) {
			return fmt.Errorf("unknown server index %d", index)
		}
		s.baseURL = s.servers[index]
		return nil
	}
}

// WithHTTPClient sets the HTTP transport, cookie jar and redirect policy.
func WithHTTPClient(client *http.Client) Option {
	return func(s *settings) error {
		if client == nil {
			return errors.New("nil HTTP client")
		}
		s.httpClient = client
		return nil
	}
}

// WithTimeout bounds the whole call, including retries and reading the response.
// Zero leaves cancellation to the context and HTTP client.
func WithTimeout(d time.Duration) Option {
	return func(s *settings) error {
		if d < 0 {
			return errors.New("timeout cannot be negative")
		}
		s.timeout, s.timeoutSet = d, true
		return nil
	}
}

// WithRetries sets the maximum extra attempts for replayable, idempotent requests.
// Retry-After delays over one minute return the API error without retrying.
func WithRetries(n int) Option {
	return func(s *settings) error {
		if n < 0 {
			return errors.New("retries cannot be negative")
		}
		s.retries = n
		return nil
	}
}

// WithUserAgent overrides the SDK's default User-Agent.
func WithUserAgent(value string) Option {
	return func(s *settings) error {
		s.agent = value
		return nil
	}
}

// WithHeader sets a header. A later option with the same name replaces it.
func WithHeader(name, value string) Option {
	return func(s *settings) error {
		s.header.Set(name, value)
		return nil
	}
}

// WithRequestHook runs after authentication, once before each HTTP attempt.
// Returning an error prevents the request from being sent.
func WithRequestHook(hook func(*http.Request) error) Option {
	return func(s *settings) error {
		if hook == nil {
			return errors.New("nil request hook")
		}
		s.hooks = append(s.hooks, hook)
		return nil
	}
}

// WithResponseHook observes the final response before decoding, including API
// errors. Leave the body unread for the SDK. Return an error to reject it.
func WithResponseHook(hook func(*http.Response) error) Option {
	return func(s *settings) error {
		if hook == nil {
			return errors.New("nil response hook")
		}
		s.responses = append(s.responses, hook)
		return nil
	}
}

// WithAuthenticator supplies dynamic credentials for a named OpenAPI scheme.
// The hook runs only when that scheme is selected, once per attempt.
func WithAuthenticator(scheme string, hook func(*http.Request) error) Option {
	return func(s *settings) error {
		if _, ok := s.schemes[scheme]; !ok {
			return fmt.Errorf("unknown authentication scheme %q", scheme)
		}
		if hook == nil {
			return errors.New("nil authenticator")
		}
		s.authenticators[scheme] = hook
		return nil
	}
}

// WithBearerToken supplies a token to HTTP bearer, OAuth2 and OpenID operations.
func WithBearerToken(token string) Option {
	return WithCredential("http:bearer", token)
}

// WithBasicAuth supplies credentials for HTTP Basic operations.
func WithBasicAuth(user, password string) Option {
	return WithCredential("http:basic", base64.StdEncoding.EncodeToString([]byte(user+":"+password)))
}

// WithAPIKey sets an API key by its OpenAPI security scheme name.
func WithAPIKey(scheme, key string) Option {
	return WithCredential(scheme, key)
}

// WithCredential sets a scheme-specific credential. A named credential takes
// precedence over the shared bearer or basic credential.
func WithCredential(scheme, value string) Option {
	return func(s *settings) error {
		if scheme == "" || value == "" {
			return errors.New("credential scheme and value are required")
		}
		delete(s.authenticators, scheme)
		s.credentials[scheme] = value
		return nil
	}
}

type authScheme struct {
	kind string
	in   string
	name string
}

func (s settings) credential(name string) string {
	if v := s.credentials[name]; v != "" {
		return v
	}
	kind := s.schemes[name].kind
	if kind == "http:basic" || kind == "http:bearer" {
		return s.credentials[kind]
	}
	return ""
}

// authenticate applies one complete alternative. Never send half of a pair of
// credentials or attach default credentials to an anonymous operation.
func (s settings) authenticate(req *http.Request, alternatives [][]string) error {
	if len(alternatives) == 0 {
		return nil
	}
	anonymous := false
	for _, group := range alternatives {
		if len(group) == 0 {
			anonymous = true
			continue
		}
		if slices.ContainsFunc(group, func(name string) bool {
			return s.authenticators[name] == nil && s.credential(name) == ""
		}) {
			continue
		}
		for _, name := range group {
			if hook := s.authenticators[name]; hook != nil {
				if err := hook(req); err != nil {
					return fmt.Errorf("authenticate %s: %w", name, err)
				}
				continue
			}
			scheme := s.schemes[name]
			value := s.credential(name)
			switch scheme.kind {
			case "http:basic":
				req.Header.Set("Authorization", "Basic "+value)
			case "http:bearer":
				req.Header.Set("Authorization", "Bearer "+value)
			case "apiKey":
				switch scheme.in {
				case "header":
					req.Header.Set(scheme.name, value)
				case "query":
					q := req.URL.Query()
					q.Set(scheme.name, value)
					req.URL.RawQuery = q.Encode()
				case "cookie":
					req.AddCookie(&http.Cookie{Name: scheme.name, Value: value})
				default:
					return fmt.Errorf("unsupported key location for %q", name)
				}
			default:
				return fmt.Errorf("unsupported authentication scheme %q", name)
			}
		}
		return nil
	}
	if anonymous {
		return nil
	}
	return fmt.Errorf("missing credentials for %v", alternatives)
}
