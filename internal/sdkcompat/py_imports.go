package sdkcompat

import (
	"regexp"
	"strings"
)

// References come from the emitted annotations and expressions. Literal values,
// docstrings and qualified attribute names must not pull in unrelated symbols.
var pyReference = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|[.]?[A-Za-z_]\w*`)

// Keep imports local to the files that use them. In particular, importing
// every model and helper from every module breaks lazy loading and linting.
func pyImports(b *source, candidates, body string) {
	names := make(map[string]bool)
	for _, token := range pyReference.FindAllString(body, -1) {
		if token[0] != '"' && token[0] != '.' {
			names[token] = true
		}
	}
	for line := range strings.SplitSeq(candidates, "\n") {
		if line == "" {
			continue
		}
		prefix, items, from := strings.Cut(line, " import ")
		if !from {
			items = strings.TrimPrefix(line, "import ")
		}
		var keep []string
		for item := range strings.SplitSeq(items, ", ") {
			name := item
			if _, alias, ok := strings.Cut(item, " as "); ok {
				name = alias
			}
			if names[name] {
				keep = append(keep, item)
			}
		}
		if len(keep) > 0 {
			if from {
				b.WriteString(prefix + " ")
			}
			b.line("import %s", strings.Join(keep, ", "))
		}
	}
}
