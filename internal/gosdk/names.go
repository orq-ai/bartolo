package gosdk

import (
	"go/token"
	"strconv"
	"strings"
	"unicode"
)

type scope map[string]bool

func (s scope) claim(base string) string {
	name := base
	for n := 2; s[name]; n++ {
		name = base + strconv.Itoa(n)
	}
	s[name] = true
	return name
}

func reservedNames() scope {
	s := scope{}
	for _, name := range strings.Fields(`New APIError File Nullable Null Some Ptr Stream Option
		WithBaseURL WithServer WithHTTPClient WithTimeout WithRetries WithUserAgent WithHeader
		WithRequestHook WithResponseHook WithAuthenticator WithBearerToken WithBasicAuth WithAPIKey WithCredential`) {
		s[name] = true
	}
	return s
}

var initialisms = map[string]string{
	"api": "API", "http": "HTTP", "https": "HTTPS", "id": "ID", "ids": "IDs", "io": "IO",
	"ip": "IP", "json": "JSON", "sdk": "SDK", "sse": "SSE", "url": "URL", "uri": "URI",
	"uuid": "UUID", "xml": "XML", "sql": "SQL", "tcp": "TCP", "ttl": "TTL",
}

// exported handles punctuation, Go initialisms, leading digits, and scripts
// without an uppercase letter. Collisions are handled in the owning scope.
func exported(raw string) string {
	var b strings.Builder
	word := []rune{}
	flush := func() {
		if len(word) == 0 {
			return
		}
		if abbr := initialisms[strings.ToLower(string(word))]; abbr != "" {
			b.WriteString(abbr)
		} else {
			word[0] = unicode.ToUpper(word[0])
			b.WriteString(string(word))
		}
		word = word[:0]
	}
	runes := []rune(raw)
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if len(word) > 0 && unicode.IsUpper(r) {
			prev := word[len(word)-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || nextLower {
				flush()
			}
		}
		word = append(word, r)
	}
	flush()
	name := b.String()
	if !token.IsExported(name) {
		return "X" + name
	}
	return name
}
