package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
)

type parameter struct {
	name     string
	in       string
	style    string
	explode  bool
	required bool
	value    any
}

func absent(v any) bool {
	if v == nil {
		return true
	}
	if optional, ok := v.(interface{ IsSet() bool }); ok {
		return !optional.IsSet()
	}
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice:
		return value.IsNil()
	}
	return false
}

// wireValue honors JSON tags and custom marshalers. UseNumber keeps large
// integers exact when serializing them outside a JSON request body.
func wireValue(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	err = decoder.Decode(&out)
	return out, err
}

func scalar(v any) string {
	switch v := v.(type) {
	case []any, map[string]any:
		data, _ := json.Marshal(v)
		return string(data)
	case nil:
		return "null"
	default:
		return fmt.Sprint(v)
	}
}

// encodeParameters returns an escaped path, query and headers. Each path
// argument is escaped separately so a slash cannot introduce a new segment.
func encodeParameters(path string, params []parameter) (string, url.Values, http.Header, error) {
	query := make(url.Values)
	req := &http.Request{Header: make(http.Header)}
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#") {
		return "", nil, nil, fmt.Errorf("invalid operation path %q", path)
	}
	for _, p := range params {
		if absent(p.value) {
			if p.required {
				return "", nil, nil, fmt.Errorf("missing %s parameter %q", p.in, p.name)
			}
			continue
		}
		v, err := wireValue(p.value)
		if err != nil {
			return "", nil, nil, fmt.Errorf("encode parameter %q: %w", p.name, err)
		}
		switch p.in {
		case "path":
			value := p.join(v, true)
			if value == "" || value == "." || value == ".." {
				return "", nil, nil, fmt.Errorf("invalid path parameter %q", p.name)
			}
			path = strings.ReplaceAll(path, "{"+p.name+"}", value)
		case "query":
			p.addQuery(query, v)
		case "header":
			req.Header.Set(p.name, p.join(v, false))
		case "cookie":
			values := make(url.Values)
			p.addQuery(values, v)
			for _, name := range slices.Sorted(maps.Keys(values)) {
				for _, item := range values[name] {
					req.AddCookie(&http.Cookie{Name: name, Value: url.QueryEscape(item)})
				}
			}
		default:
			return "", nil, nil, fmt.Errorf("unknown parameter location %q", p.in)
		}
	}
	if strings.ContainsAny(path, "{}") {
		return "", nil, nil, fmt.Errorf("unresolved path parameter in %q", path)
	}
	return path, query, req.Header, nil
}

func (p parameter) addQuery(q url.Values, v any) {
	switch x := v.(type) {
	case []any:
		if p.explode {
			for _, item := range x {
				q.Add(p.name, scalar(item))
			}
			return
		}
	case map[string]any:
		if p.explode || p.style == "deepObject" {
			for _, key := range slices.Sorted(maps.Keys(x)) {
				name := key
				if p.style == "deepObject" {
					name = p.name + "[" + key + "]"
				}
				q.Add(name, scalar(x[key]))
			}
			return
		}
	}
	q.Add(p.name, p.join(v, false))
}

func (p parameter) join(value any, escape bool) string {
	encode := func(item any) string {
		s := scalar(item)
		if escape {
			return url.PathEscape(s)
		}
		return s
	}
	sep, prefix := ",", ""
	switch p.style {
	case "spaceDelimited":
		sep = " "
	case "pipeDelimited":
		sep = "|"
	case "label":
		prefix = "."
		if p.explode {
			sep = "."
		}
	case "matrix":
		prefix = ";" + url.PathEscape(p.name) + "="
		if p.explode {
			sep = prefix
		}
	}
	var parts []string
	switch v := value.(type) {
	case []any:
		for _, x := range v {
			parts = append(parts, encode(x))
		}
	case map[string]any:
		if p.style == "matrix" && p.explode {
			sep, prefix = ";", ";"
		}
		for _, key := range slices.Sorted(maps.Keys(v)) {
			if p.explode {
				parts = append(parts, encode(key)+"="+encode(v[key]))
			} else {
				parts = append(parts, encode(key), encode(v[key]))
			}
		}
	default:
		return prefix + encode(v)
	}
	return prefix + strings.Join(parts, sep)
}
