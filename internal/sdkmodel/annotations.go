package sdkmodel

import (
	"encoding/json"
	"strings"
)

// SDK annotations are read from x-sdk-<key> first and from the Speakeasy
// extension that means the same second, so a document annotated for Speakeasy
// generates the same SDK surface before it is migrated.
//
//	x-sdk-group         <- x-speakeasy-group
//	x-sdk-name          <- x-speakeasy-name-override
//	x-sdk-type          <- x-speakeasy-type-override
//	x-sdk-ignore        <- x-speakeasy-ignore
//	x-sdk-sse-sentinel  <- x-speakeasy-sse-sentinel
//	x-sdk-timeout       <- x-speakeasy-timeout
//
// x-sdk-<language> holds a name, group, or ignore
// that applies to that language only.
const (
	annGroup    = "group"
	annName     = "name"
	annType     = "type"
	annIgnore   = "ignore"
	annSentinel = "sse-sentinel"
	annTimeout  = "timeout"
)

var speakeasyKeys = map[string]string{
	annGroup:    "x-speakeasy-group",
	annName:     "x-speakeasy-name-override",
	annType:     "x-speakeasy-type-override",
	annIgnore:   "x-speakeasy-ignore",
	annSentinel: "x-speakeasy-sse-sentinel",
	annTimeout:  "x-speakeasy-timeout",
}

// Languages are the SDK languages a per-language annotation can name.
var Languages = []string{"go", "typescript", "python", "rust", "ruby", "php", "java", "kotlin", "csharp", "unity", "swift", "dart", "elixir"}

// annotation returns the value of an SDK annotation and whether it is set.
func annotation(ext map[string]any, key string) (any, bool) {
	for _, name := range []string{"x-sdk-" + key, speakeasyKeys[key]} {
		if value, ok := ext[name]; ok && value != nil {
			return decoded(value), true
		}
	}
	return nil, false
}

// decoded unwraps a value the loader left as raw JSON.
func decoded(value any) any {
	raw, ok := value.(json.RawMessage)
	if !ok {
		return value
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func annotationString(ext map[string]any, key string) string {
	value, _ := annotation(ext, key)
	s, _ := value.(string)
	return strings.TrimSpace(s)
}

// annotationTrue reports whether a flag annotation is set to true. Unlike
// bartolo's own ignore flags, whose presence is enough, an SDK flag is read
// by value: Speakeasy documents write `x-speakeasy-ignore: false`.
func annotationTrue(ext map[string]any, key string) bool {
	value, _ := annotation(ext, key)
	return truthy(value)
}

func truthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true")
	}
	return false
}

// ignored reports whether an element is left out of the SDK: by an SDK ignore
// flag, or by bartolo's shared ignore, which removes it from every surface.
func ignored(ext map[string]any) bool {
	for _, shared := range []string{"x-bartolo-ignore", "x-cli-ignore"} {
		if value, ok := ext[shared]; ok && value != nil {
			return true
		}
	}
	return annotationTrue(ext, annIgnore)
}

// groupPath reads a group annotation: a dotted string ("agents.responses") or
// a list of names.
func groupPath(value any) []string {
	var parts []string
	switch v := value.(type) {
	case string:
		parts = strings.Split(v, ".")
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
	}
	var out []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// overrides reads the per-language annotations on an operation.
func overrides(ext map[string]any) map[string]Override {
	var out map[string]Override
	for _, language := range Languages {
		value, ok := ext["x-sdk-"+language]
		if !ok {
			continue
		}
		settings, ok := decoded(value).(map[string]any)
		if !ok {
			continue
		}
		override := Override{Group: groupPath(settings[annGroup]), Ignore: truthy(settings[annIgnore])}
		override.Name, _ = settings[annName].(string)
		if out == nil {
			out = map[string]Override{}
		}
		out[language] = override
	}
	return out
}
