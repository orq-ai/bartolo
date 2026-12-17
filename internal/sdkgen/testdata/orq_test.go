package demo_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"example.com/orq"
)

// Exercise the actual methods, names and wire format of testdata/orq, with
// a local server so this test never needs a credential or a live provider.
func TestOrqClient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("expected bearer authentication")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v2/agents":
			if r.URL.Query().Get("limit") != "1" {
				t.Error("missing page size")
			}
			switch r.URL.Query().Get("starting_after") {
			case "":
				fmt.Fprint(w, `{"object":"list","data":[{"_id":"a","key":"alpha"}],"has_more":true}`)
			case "a":
				fmt.Fprint(w, `{"object":"list","data":[{"_id":"b","key":"beta"}],"has_more":false}`)
			default:
				t.Error("unexpected cursor")
			}
		case "POST /v2/router/responses":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["model"] != "example" || body["input"] != "hello" {
				t.Errorf("unexpected request %v", body)
			}
			if r.Header.Get("Accept") == "text/event-stream" {
				if body["stream"] != true {
					t.Error("missing stream flag")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: response.output_text.delta\ndata: "+`{"type":"response.output_text.delta","delta":"hi"}`+"\n\n")
				return
			}
			if _, sent := body["stream"]; sent {
				t.Error("stream flag leaked into a subsequent request")
			}
			fmt.Fprint(w, `{"id":"r1","object":"response","status":"completed","output":[]}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client, err := demo.New(demo.WithBaseURL(server.URL), demo.WithBearerToken("test-token"))
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for page, err := range client.Agents.ListPages(t.Context(), demo.AgentsListParams{Limit: demo.Ptr(1.0)}) {
		if err != nil {
			t.Fatal(err)
		}
		for _, agent := range page.Data {
			keys = append(keys, agent.Key)
		}
	}
	if !slices.Equal(keys, []string{"alpha", "beta"}) {
		t.Fatalf("got agent keys %v", keys)
	}
	params := demo.RouterResponsesCreateParams{Body: demo.CreateResponseRequest{
		Model: "example",
		Input: demo.CreateResponseRequestInput{AsString: demo.Ptr("hello")},
	}}
	stream, err := client.Router.Responses.CreateStream(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Next() || stream.Value().Type != "response.output_text.delta" || stream.Value().AdditionalProperties["delta"] != "hi" {
		t.Fatalf("unexpected stream event %+v, %v", stream.Value(), stream.Err())
	}
	if stream.Next() || stream.Err() != nil {
		t.Fatalf("stream did not end cleanly: %v", stream.Err())
	}
	got, err := client.Router.Responses.Create(t.Context(), params)
	if err != nil || got == nil || got.ID != "r1" || got.Status != "completed" {
		t.Fatalf("response %+v, %v", got, err)
	}
}
