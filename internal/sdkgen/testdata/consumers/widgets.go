package widgets_test

import (
	"os"
	"testing"

	"example.com/widgets"
)

// Exercise the existing Go client against the exact HTTP contract used by
// the Rust and Ruby consumers for public calls, retries, pagination and SSE.
func TestSharedContract(t *testing.T) {
	client, err := widgets.New(widgets.WithBaseURL(os.Getenv("SDK_URL")), widgets.WithBearerToken("secret"))
	if err != nil {
		t.Fatal(err)
	}
	params := widgets.WidgetsGetParams{WidgetID: "a b+c/d", Verbose: "true"}
	item, err := client.Widgets.Get(t.Context(), params, widgets.WithHeader("X-Call", "yes"))
	if err != nil || item.ID != "w+1" {
		t.Fatalf("get: %v, %v", item, err)
	}
	list := widgets.WidgetsListParams{Limit: widgets.Ptr(int32(2)), Tags: []string{"a", "b"}}
	pages := 0
	for page, err := range client.Widgets.ListPages(t.Context(), list) {
		if err != nil || page.HasMore != (pages == 0) {
			t.Fatalf("page %d: %v, %v", pages, page, err)
		}
		pages++
	}
	if pages != 2 {
		t.Fatalf("expected 2 pages, got %d", pages)
	}
	events, err := client.Widgets.Events.Stream(t.Context(), widgets.WidgetsEventsStreamParams{WidgetID: "42"})
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	if !events.Next() || events.Value().Type != "café" || events.Next() || events.Err() != nil {
		t.Fatalf("stream: %v", events.Err())
	}
}
