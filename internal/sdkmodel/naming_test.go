package sdkmodel

import "testing"

func TestPascal(t *testing.T) {
	for in, want := range map[string]string{
		"api_key":           "ApiKey",
		"APIKey":            "APIKey",
		"list-all things":   "ListAllThings",
		"text/event-stream": "TextEventStream",
		"get /v2/a/{id}":    "GetV2AId",
		"":                  "",
	} {
		if got := pascal(in); got != want {
			t.Errorf("pascal(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTypeName(t *testing.T) {
	for in, want := range map[string]string{"widget": "Widget", "2fa_code": "T2faCode", "--": "Type"} {
		if got := typeName(in); got != want {
			t.Errorf("typeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLowerFirst(t *testing.T) {
	for in, want := range map[string]string{
		"ListWidgets": "listWidgets",
		"APIKeys":     "apiKeys",
		"ID":          "id",
		"X":           "x",
		"already":     "already",
	} {
		if got := lowerFirst(in); got != want {
			t.Errorf("lowerFirst(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEncodingOf(t *testing.T) {
	for in, want := range map[string]Encoding{
		"application/json":                  EncodingJSON,
		"application/problem+json":          EncodingJSON,
		"application/json; charset=utf-8":   EncodingJSON,
		"multipart/form-data":               EncodingMultipart,
		"application/x-www-form-urlencoded": EncodingForm,
		"text/event-stream":                 EncodingEventStream,
		"application/jsonl":                 EncodingJSONLines,
		"application/x-ndjson":              EncodingJSONLines,
		"text/csv":                          EncodingText,
		"application/octet-stream":          EncodingBinary,
		"audio/mpeg":                        EncodingBinary,
		"application/xml":                   EncodingOther,
	} {
		if got := encodingOf(in); got != want {
			t.Errorf("encodingOf(%q) = %q, want %q", in, got, want)
		}
	}
}
