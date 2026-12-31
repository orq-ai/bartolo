package mcpserver

import (
	"encoding/json"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// PublishSetupPage serves an anonymous HTML connection guide on each MCP
// endpoint. It uses the Server Card and never includes credentials or request
// parameters. Only a browser GET explicitly accepting HTML can select it.
func PublishSetupPage() Option {
	return func(c *config) { c.settings.setupPage = true }
}

func setupPage(info serverInfo, authMode string, hasTools bool) func(http.Handler) http.Handler {
	card := info.settings.serverCard
	meta := info.settings.metadata
	title := meta.Title
	if title == "" {
		title = info.name
	}
	offers := "tools"
	hasSkills := len(extensionSkills(info.extensions)) > 0
	if hasSkills {
		offers = "skills"
		if hasTools {
			offers = "tools and skills"
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != card.endpoint() {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Add("Vary", "Accept")
			protocol := r.Header.Get("Mcp-Protocol-Version") != "" || r.Header.Get("Mcp-Session-Id") != ""
			if protocol || r.Header.Get("Authorization") != "" || !wantsHTML(r.Header.Values("Accept")) {
				next.ServeHTTP(w, r)
				return
			}
			endpoint := setupURL(card, r)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_ = connectionGuide.Execute(w, map[string]any{
				"Title": title, "Description": meta.Description, "Website": meta.WebsiteURL,
				"Name": info.name, "Endpoint": endpoint, "Code": info.settings.mode == "code",
				"Offers": offers, "Skills": hasSkills,
				"Bearer": authMode == authModeBearer || authMode == authModeForward,
				"OAuth":  authMode == authModeOAuth || authMode == authModeForward,
			})
		})
	}
}

// Prefer the operator's canonical URL. An untrusted forwarding header must
// never redirect somebody copying a client configuration to another host.
func setupURL(card *ServerCard, r *http.Request) string {
	if card.PublicURL != "" {
		return card.PublicURL
	}
	scheme := "http"
	if r.TLS != nil || firstHeaderValue(r.Header.Get("X-Forwarded-Proto")) == "https" {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: r.Host, Path: card.endpoint()}).String()
}

func wantsHTML(headers []string) bool {
	html := false
	for _, header := range headers {
		for part := range strings.SplitSeq(header, ",") {
			media, params, err := mime.ParseMediaType(strings.TrimSpace(part))
			if err != nil {
				continue
			}
			if raw, ok := params["q"]; ok {
				q, err := strconv.ParseFloat(raw, 64)
				if err != nil || !(q > 0 && q <= 1) {
					continue
				}
			}
			switch media {
			case "application/json", "text/event-stream":
				return false
			case "text/html":
				html = true
			}
		}
	}
	return html
}

// Escape the two JSON string values before html/template applies HTML escaping.
// The surrounding JSON syntax stays readable in both the page and its source.
func jsonStringContent(text string) string {
	b, _ := json.Marshal(text)
	return string(b[1 : len(b)-1])
}

var connectionGuide = template.Must(template.New("connect").Funcs(template.FuncMap{
	"jsonString": jsonStringContent,
}).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Connect to the {{.Title}} MCP server</title>
</head>
<body>
<main>
<h1>Connect to the {{.Title}} MCP server</h1>
<p>{{.Description}}</p>
<p>{{if .Code}}This endpoint offers code mode. Search for operations with <code>search</code> and run JavaScript with <code>execute</code>.{{if .Skills}} It also offers skills for your assistant.{{end}}{{else if eq .Offers "skills"}}This endpoint offers skills for your assistant.{{else}}This endpoint lists individual {{.Offers}} for your assistant.{{end}}</p>
<ol>
<li>Open your assistant's MCP settings and add a remote server named <strong>{{.Title}}</strong>.</li>
<li>Choose <strong>Streamable HTTP</strong> and enter this server URL.<br><code>{{.Endpoint}}</code></li>
{{if .OAuth}}<li>Sign in if your client prompts you.</li>{{end}}
{{if .Bearer}}<li>For token access, set the <code>Authorization</code> header to <code>Bearer &lt;your token&gt;</code> in your client's secure settings. Keep credentials out of URLs and chat.</li>{{end}}
<li>Connect and check that your client can list the available {{.Offers}}.</li>
</ol>
<h2>Cursor configuration</h2>
<p>Use this entry in your client's <code>mcp.json</code> file. Keep any existing server entries.</p>
<pre><code>{
  "mcpServers": {
    "{{jsonString .Name}}": {
      "url": "{{jsonString .Endpoint}}"
    }
  }
}</code></pre>
{{if .Website}}<p><a href="{{.Website}}">Read the {{.Title}} documentation</a></p>{{end}}
</main>
</body>
</html>
`))
