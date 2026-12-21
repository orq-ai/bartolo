package cli

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Deliberately looser than openapi3.FormatOfStringForUUIDOfRFC4122, which pins
// the version nibble to 1-5 and would warn on a UUIDv7 — a common choice for
// new APIs. For a check that only warns, the shape is the part worth asserting.
var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// screamingSnake is how protobuf names enum values: INSIGHT_RUN_STATUS_COMPLETED.
var screamingSnake = regexp.MustCompile(`^[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)*$`)

// ValidateEnum reports whether value is exactly one of allowed. An empty
// allowed list means the schema did not constrain the value. It stays an exact
// match, as JSON Schema defines enums: CLIs generated before ResolveEnum send
// the value they validated, so accepting more here would send the wrong one.
func ValidateEnum(label, value string, allowed []string) error {
	if len(allowed) == 0 || slices.Contains(allowed, value) {
		return nil
	}
	return fmt.Errorf("%s: %q is not one of [%s]", label, value, strings.Join(allowed, ", "))
}

// ResolveEnum maps what the user typed to the canonical allowed value, which is
// the one to send. Proto-derived APIs publish enums such as
// INSIGHT_RUN_STATUS_COMPLETED, and nobody types that, so after an exact match
// it tries, in order:
//
//   - when every allowed value is SCREAMING_SNAKE_CASE, a case-insensitive match
//     with the `_`-delimited prefix they all share left off ("completed" for
//     INSIGHT_RUN_STATUS_COMPLETED), which is the form help lists, and
//   - a case-insensitive match of the whole value.
//
// The short form goes first so every value help lists resolves to the value it
// was listed for: in [SORT_ASC, SORT_DESC, SORT_SORT_ASC] help lists
// SORT_SORT_ASC as "sort_asc", and that is what "sort_asc" picks. A value that
// matches more than one allowed value within one step is an error rather than
// a guess. An empty allowed list means the schema did not constrain the value.
func ResolveEnum(label, value string, allowed []string) (string, error) {
	if len(allowed) == 0 {
		return value, nil
	}

	if slices.Contains(allowed, value) {
		return value, nil
	}

	prefix := enumCommonPrefix(allowed)
	var matches []string
	if prefix != "" {
		matches = enumMatches(allowed, value, func(candidate string) string { return strings.TrimPrefix(candidate, prefix) })
	}
	if len(matches) == 0 {
		matches = enumMatches(allowed, value, func(candidate string) string { return candidate })
	}

	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%s: %q is not one of [%s]", label, value, strings.Join(EnumDisplayValues(allowed), ", "))
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("%s: %q is ambiguous, it matches [%s]; use one of [%s]",
			label, value, strings.Join(displayEnumValues(matches, prefix), ", "), strings.Join(EnumDisplayValues(allowed), ", "))
	}
}

func enumMatches(allowed []string, value string, form func(string) string) []string {
	var matches []string
	for _, candidate := range allowed {
		if strings.EqualFold(form(candidate), value) {
			matches = append(matches, candidate)
		}
	}
	return matches
}

// enumCommonPrefix is the longest run of leading `_`-delimited words, trailing
// underscore included, that every allowed value starts with. It is empty unless
// there are at least two values and all of them are SCREAMING_SNAKE_CASE, and it
// always leaves each value at least one word.
func enumCommonPrefix(allowed []string) string {
	if len(allowed) < 2 || slices.ContainsFunc(allowed, func(candidate string) bool { return !screamingSnake.MatchString(candidate) }) {
		return ""
	}

	shared := strings.Split(allowed[0], "_")
	shared = shared[:len(shared)-1]
	for _, candidate := range allowed[1:] {
		words := strings.Split(candidate, "_")
		limit := min(len(shared), len(words)-1)
		n := 0
		for n < limit && shared[n] == words[n] {
			n++
		}
		shared = shared[:n]
	}

	if len(shared) == 0 {
		return ""
	}
	return strings.Join(shared, "_") + "_"
}

// EnumDisplayValues is how an enum is listed in help text and completed in the
// shell: the shortest form ResolveEnum accepts, lowercased, when the values
// share a prefix, with the proto `<PREFIX>UNSPECIFIED` placeholder left out, and
// the values untouched when they do not. ResolveEnum still accepts the
// placeholder.
func EnumDisplayValues(allowed []string) []string {
	prefix := enumCommonPrefix(allowed)
	if prefix == "" {
		return allowed
	}

	display := make([]string, 0, len(allowed))
	for _, candidate := range allowed {
		if candidate == prefix+"UNSPECIFIED" {
			continue
		}
		display = append(display, strings.ToLower(strings.TrimPrefix(candidate, prefix)))
	}
	return display
}

// displayEnumValues is a subset of allowed, shown the way EnumDisplayValues
// shows the whole list, except that nothing is left out.
func displayEnumValues(values []string, prefix string) []string {
	if prefix == "" {
		return values
	}

	display := make([]string, len(values))
	for i, candidate := range values {
		display[i] = strings.ToLower(strings.TrimPrefix(candidate, prefix))
	}
	return display
}

// ValidateFormat checks value against an OpenAPI string `format`. Unknown
// formats pass: the list of formats in the wild is open-ended, and a format we
// do not understand is not evidence that the value is wrong.
func ValidateFormat(label, value, format string) error {
	switch format {
	case "uuid":
		if !uuidPattern.MatchString(value) {
			return fmt.Errorf("%s: %q is not a UUID", label, value)
		}
	case "uri", "url":
		parsed, err := url.Parse(value)
		if err != nil {
			return fmt.Errorf("%s: %q is not a valid URI: %w", label, value, err)
		}
		if parsed.Scheme == "" {
			return fmt.Errorf("%s: %q is not an absolute URI", label, value)
		}
	}

	return nil
}

// CheckParam applies whichever constraints the schema declared for a parameter
// and refuses the request if the value does not meet them, as a usage error so
// the CLI exits 2. Request-body fields are checked the same way, in
// ApplyBodyFlags.
//
// Exported with no caller here: current templates reach it through
// NormalizeParam, but CLIs generated before that change still call it.
//
// A schema that is stricter than the API it describes — `format: uuid` on an
// API that issues prefixed IDs, an enum list that lags the deployed server —
// would make this reject a request the server would have accepted. That is what
// `x-cli-no-validate` is for: it drops the constraint at generation time, so
// there is no runtime branch to get wrong.
func CheckParam(label, value, format string, allowed []string) error {
	if err := ValidateEnum(label, value, allowed); err != nil {
		return NewValueError(err)
	}

	if err := ValidateFormat(label, value, format); err != nil {
		return NewValueError(err)
	}

	return nil
}

// resolveParam checks a parameter like CheckParam, but resolves an enum value
// the way ResolveEnum does and hands back the canonical one.
func resolveParam(label, value, format string, allowed []string) (string, error) {
	resolved, err := ResolveEnum(label, value, allowed)
	if err != nil {
		return "", NewValueError(err)
	}

	if err := ValidateFormat(label, resolved, format); err != nil {
		return "", NewValueError(err)
	}

	return resolved, nil
}

// NormalizeParam checks a parameter and returns the value to send, and is the
// only call path in generated code: a format that accepts wider input than it
// sends is normalized first, an enum is resolved to its canonical value, every
// other one handed back unchanged.
func NormalizeParam(label, value, format string, allowed []string) (string, error) {
	if format == "date-time" {
		normalized, err := NormalizeDateTime(value)
		if err != nil {
			return "", NewValueError(fmt.Errorf("%s: %w", label, err))
		}
		value = normalized
	}

	if format == ProtoDurationFormat {
		normalized, err := NormalizeDuration(value)
		if err != nil {
			return "", NewValueError(fmt.Errorf("%s: %w", label, err))
		}
		value = normalized
	}

	return resolveParam(label, value, format, allowed)
}
