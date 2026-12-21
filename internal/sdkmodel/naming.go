package sdkmodel

import (
	"fmt"
	"strings"
	"unicode"
)

// pascal joins the words of s as a PascalCase identifier. Words are split on
// anything that is not a letter or digit; a word's own capitals are kept, so
// "APIKey" and "api_key" give "APIKey" and "ApiKey".
func pascal(s string) string {
	var b strings.Builder
	upper := true
	for _, r := range s {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			upper = true
		case upper:
			b.WriteRune(unicode.ToUpper(r))
			upper = false
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// typeName is pascal for a name that has to stand alone as an identifier.
func typeName(s string) string {
	name := pascal(s)
	if name == "" {
		return "Type"
	}
	if unicode.IsDigit(rune(name[0])) {
		return "T" + name
	}
	return name
}

// escapePointer escapes one JSON pointer token (RFC 6901).
func escapePointer(token string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(token)
}

// loc is where a schema sits: the origin key a declared type made from it is
// recorded under, and the name such a type is given.
type loc struct {
	origin string
	name   string
}

func (l loc) child(token, word string) loc {
	return loc{origin: l.origin + "/" + escapePointer(token), name: l.name + pascal(word)}
}

func (l loc) property(name string) loc {
	return loc{origin: l.origin + "/properties/" + escapePointer(name), name: l.name + pascal(name)}
}

func (l loc) items() loc { return l.child("items", "Item") }

func (l loc) additional() loc { return l.child("additionalProperties", "Value") }

// through moves the origin into a keyword without changing the name: a schema
// that only wraps another one gives its name to what it wraps.
func (l loc) through(tokens ...string) loc {
	origin := l.origin
	for _, token := range tokens {
		origin += "/" + escapePointer(token)
	}
	return loc{origin: origin, name: l.name}
}

// namer hands out declared names, each to one origin.
type namer struct {
	// locked are the names a lock file pins, by origin.
	locked map[string]string
	// assigned are the names given so far, by origin.
	assigned map[string]string
	// owner is the origin holding each name.
	owner map[string]string
}

func newNamer(locked map[string]string) (*namer, error) {
	n := &namer{locked: locked, assigned: map[string]string{}, owner: map[string]string{}}
	// A locked name is taken from the start, so a new type cannot claim it
	// before the type it belongs to is reached.
	for _, origin := range sortedKeys(locked) {
		name := locked[origin]
		if name == "" {
			return nil, fmt.Errorf("locked name for %s is empty", origin)
		}
		if other, taken := n.owner[name]; taken {
			return nil, fmt.Errorf("locked name %q is given to both %s and %s", name, other, origin)
		}
		n.owner[name] = origin
	}
	return n, nil
}

// name returns the declared name for the type at origin: its locked name, the
// name it was given before, or else proposed, made unique.
func (n *namer) name(origin, proposed string) string {
	if name, ok := n.assigned[origin]; ok {
		return name
	}
	if name, ok := n.locked[origin]; ok {
		n.assigned[origin] = name
		return name
	}
	name := typeName(proposed)
	for i := 2; n.owner[name] != ""; i++ {
		name = fmt.Sprintf("%s%d", typeName(proposed), i)
	}
	n.owner[name] = origin
	n.assigned[origin] = name
	return name
}
