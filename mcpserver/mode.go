package mcpserver

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/spf13/pflag"
)

// SetServingMode chooses the default tool surface ("normal", "code" or
// "both"). Code and both require WithCodeMode. Both adds a second HTTP
// endpoint, by default <server card endpoint>/code. The primary endpoint,
// stdio and the default list manifest keep the normal tools in this mode.
func SetServingMode(mode, codeEndpoint string) Option {
	return func(c *config) {
		c.settings.mode = mode
		c.settings.codeEndpoint = codeEndpoint
	}
}

func (s settings) defaultMode() string {
	if s.mode == "" {
		return "normal"
	}
	return s.mode
}

func (s settings) endpoint() string {
	if s.serverCard == nil {
		return "/mcp"
	}
	return s.serverCard.endpoint()
}

func (s settings) codePath() string {
	if s.codeEndpoint != "" {
		return s.codeEndpoint
	}
	return path.Join(s.endpoint(), "code")
}

// prepareViews uses the same selection logic for mcp list, stdio and HTTP.
// Only the extra HTTP endpoint needs its own instructions and tool list.
func (c *config) prepareViews(tools func() []ToolDef, filters filterOptions, flags *pflag.FlagSet, http bool) ([]ToolDef, *codeRoute, error) {
	mode, err := c.settings.resolveMode(flags, http)
	if err != nil {
		return nil, nil, err
	}
	if c.loadedExtensions, err = c.loadExtensions(); err != nil {
		return nil, nil, err
	}
	defs, err := c.loadTools(tools)
	if err != nil {
		return nil, nil, err
	}
	filters.codeMode = mode == "code"
	primary, err := c.selectTools(defs, filters)
	if err != nil || mode != "both" {
		return primary, nil, err
	}
	code := *c
	filters.codeMode = true
	secondary, err := code.selectTools(defs, filters)
	if err != nil {
		return nil, nil, err
	}
	return primary, &codeRoute{
		endpoint:     c.settings.codePath(),
		instructions: code.instructions,
		defs:         secondary,
	}, nil
}

// resolveMode runs after Use callbacks so explicit flags override the final
// configuration on the generated root command, the mcp command and mcp list.
func (s *settings) resolveMode(flags *pflag.FlagSet, http bool) (string, error) {
	mode := s.defaultMode()
	switch {
	case flags.Changed("mode") && flags.Changed("code-mode"):
		return "", errors.New("choose either --mode or --code-mode")
	case flags.Changed("mode"):
		mode, _ = flags.GetString("mode")
	case flags.Changed("code-mode"):
		on, _ := flags.GetBool("code-mode")
		mode = "normal"
		if on {
			mode = "code"
		}
	}
	if mode == "both" && !http {
		if flags.Changed("mode") {
			return "", errors.New("--mode both requires --http, choose normal or code for a single tool list")
		}
		mode = "normal"
	}
	if flags.Changed("code-mode-endpoint") {
		if !http || mode != "both" {
			return "", errors.New("--code-mode-endpoint requires --http and --mode both")
		}
		s.codeEndpoint, _ = flags.GetString("code-mode-endpoint")
	}
	if mode == "" {
		return "", errors.New("--mode must be normal, code or both")
	}
	s.mode = mode
	return mode, s.validateEndpoints()
}

// Literal paths keep ServeMux's pattern syntax, escapes and redirects out of
// routing decisions. Single-mode servers without a setup page retain the
// existing catch-all transport.
var literalPath = regexp.MustCompile(`^/[A-Za-z0-9._~/-]*$`)

func (s settings) validateEndpoints() error {
	switch s.defaultMode() {
	case "normal", "code", "both":
	default:
		return fmt.Errorf("unknown MCP mode %q, want normal, code or both", s.mode)
	}
	dual := s.mode == "both" || s.codeEndpoint != ""
	if !dual && !s.setupPage {
		return nil
	}
	if s.setupPage && s.serverCard == nil {
		return errors.New("the MCP setup page requires a server card")
	}
	primary := s.endpoint()
	endpoints := []string{primary}
	if dual {
		code := s.codePath()
		if code == primary || code == primary+"/server-card" || primary == code+"/server-card" {
			return errors.New("normal and code endpoints and their server cards need distinct paths")
		}
		endpoints = append(endpoints, code)
	}
	for _, ep := range endpoints {
		if ep == "/" || !literalPath.MatchString(ep) || path.Clean(ep) != ep {
			return fmt.Errorf("MCP endpoint %q must be a clean absolute path without a trailing slash", ep)
		}
		switch ep {
		case "/healthz", "/readyz", resourceMetadataPath:
			return fmt.Errorf("MCP endpoint %q conflicts with a reserved route", ep)
		}
	}
	if s.serverCard != nil && s.serverCard.PublicURL != "" {
		u, err := url.Parse(s.serverCard.PublicURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return errors.New("MCP public URL must be an absolute http(s) URL")
		}
		if u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("MCP public URL cannot contain credentials, query or fragment")
		}
	}
	return nil
}

func (s settings) codeSettings() settings {
	s.mode = "code"
	if s.serverCard == nil {
		s.codeEndpoint = ""
		return s
	}
	card := *s.serverCard
	card.Endpoint = s.codePath()
	if card.PublicURL != "" {
		card.PublicURL = codePublicURL(card.PublicURL, s.codeEndpoint)
	}
	s.serverCard = &card
	s.codeEndpoint = ""
	return s
}

// Default code routes retain any public reverse-proxy prefix. An explicit
// endpoint replaces the path on the same origin for both cards and OAuth.
func codePublicURL(primary, override string) string {
	if override == "" {
		return strings.TrimSuffix(primary, "/") + "/code"
	}
	u, _ := url.Parse(primary) // validated by the caller
	u.Path, u.RawPath = override, ""
	return u.String()
}
