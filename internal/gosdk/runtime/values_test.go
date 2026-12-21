package runtime

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTolerantVariantAndExtraFields(t *testing.T) {
	type record struct {
		ID string `json:"id"`
	}
	var decoded record
	var extra map[string]int
	known := []string{"id"}
	if err := decodeObject([]byte(`{"id":"a","new":0,"other":"unknown"}`), &decoded, &extra, known); err != nil {
		t.Fatal(err)
	}
	if decoded.ID != "a" || len(extra) != 1 || extra["new"] != 0 {
		t.Fatalf("decoded: %+v %v", decoded, extra)
	}
	extra["id"] = 7
	data, err := encodeObject(decoded, extra, known)
	if err != nil || string(data) != `{"id":"a","new":0}` {
		t.Fatalf("encoded %s %v", data, err)
	}
	var raw json.RawMessage
	var generic *map[string]any
	var item *record
	cases := []unionCase{{target: &generic}, {target: &item, required: []string{"id"}}}
	if err := decodeUnion(data, &raw, "", cases); err != nil {
		t.Fatal(err)
	}
	if item == nil || item.ID != "a" || generic != nil || raw != nil {
		t.Fatalf("selected %v %v %s", item, generic, raw)
	}
	if got, err := encodeUnion(raw, "", []unionCase{{target: generic}, {target: item}}); err != nil || string(got) != `{"id":"a"}` {
		t.Fatalf("encoded variant %s %v", got, err)
	}
}

func TestDiscriminatorPrecedence(t *testing.T) {
	type tool struct {
		Kind string `json:"kind"`
	}
	const pattern = "^[a-z]+:.+$"
	for _, tc := range []struct{ tag, want string }{
		{"acme:search", "mapped"},
		{"acme:run", "pattern"},
		{"unrecognized", "unknown"},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			var mapped, open *tool
			var raw json.RawMessage
			data, _ := json.Marshal(tool{Kind: tc.tag})
			if err := decodeUnion(data, &raw, "kind", []unionCase{
				{target: &open, pattern: pattern},
				{target: &mapped, tags: []string{"acme:search"}},
			}); err != nil {
				t.Fatal(err)
			}
			if (tc.want == "mapped") != (mapped != nil) || (tc.want == "pattern") != (open != nil) || (tc.want == "unknown") != (len(raw) != 0) {
				t.Fatalf("mapped=%v open=%v raw=%s", mapped, open, raw)
			}
			got, err := encodeUnion(raw, "kind", []unionCase{
				{target: open, pattern: pattern},
				{target: mapped, tags: []string{"acme:search"}},
			})
			if err != nil || string(got) != string(data) {
				t.Fatalf("round trip: %s %v", got, err)
			}
		})
	}
}

func TestStreamReadsUntilErrorAndCloses(t *testing.T) {
	resp := mockResponse(200, "42\n\nbad\n")
	stream := openStream[int](resp, jsonLines, "")
	var sum int
	var terminal error
	for v, err := range stream.All() {
		sum += v
		terminal = err
	}
	if sum != 42 || terminal == nil || !strings.Contains(terminal.Error(), "decode stream event") {
		t.Fatalf("sum %d, error %v", sum, terminal)
	}
	if stream.Next() {
		t.Error("read past terminal error")
	}
}

func TestEventFrame(t *testing.T) {
	type event struct {
		Event string `json:"event"`
		ID    string `json:"id"`
		Retry int    `json:"retry"`
		Data  struct {
			Delta string `json:"delta"`
		} `json:"data"`
	}
	input := "event: update\nid: 7\nretry: 15\ndata: {\"delta\":\"abc\"}\n\ndata: [DONE]\n\n"
	stream := openStream[event](mockResponse(200, input), eventFrame, "[DONE]")
	if !stream.Next() {
		t.Fatal(stream.Err())
	}
	got := stream.Value()
	if got.Event != "update" || got.ID != "7" || got.Retry != 15 || got.Data.Delta != "abc" {
		t.Errorf("frame: %+v", got)
	}
	if stream.Next() || stream.Err() != nil {
		t.Errorf("end: %v", stream.Err())
	}
}
