package unions_test

import (
	"encoding/json"
	"os"
	"testing"

	"example.com/unions"
)

func TestUnionRoundTrip(t *testing.T) {
	client, err := unions.New(unions.WithBaseURL(os.Getenv("SDK_URL")))
	if err != nil {
		t.Fatal(err)
	}
	message := unions.Message{
		Pet:      unions.Pet{AsDog: &unions.Dog{Tag: "dog", Name: "Spot"}},
		Values:   []unions.Scalar{{AsString: unions.Ptr("seven")}, {AsInt: unions.Ptr(7)}, {AsBool: unions.Ptr(false)}},
		Units:    unions.Units{AsHours: &unions.Hours{Unit: unions.HoursUnitHour, Amount: 2}},
		Implicit: unions.ByName{AsDog: &unions.Dog{Tag: "Dog", Name: "Scout"}},
		Detail:   unions.Detail{AsScore: &unions.Score{Points: 42}},
		Color:    "red",
		Tool:     unions.Tool{AsProviderTool: &unions.ProviderTool{Kind: "openai:web_search"}},
	}
	got, err := client.Messages.Echo(t.Context(), unions.MessagesEchoParams{Body: message})
	if err != nil {
		t.Fatal(err)
	}
	if got.Pet.AsCat == nil || got.Pet.AsDog != nil || got.Pet.AsCat.Tag != "kitten" || got.Implicit.AsDog == nil || got.Implicit.AsDog.Name != "Scout" {
		t.Fatalf("discriminators: %+v", got)
	}
	if friends := got.Pet.AsCat.Friends; got.Color != "#ff0000" || len(friends) != 2 || friends[0].AsDog == nil || friends[0].AsDog.Name != "Jo" || len(friends[1].Raw) == 0 {
		t.Fatalf("nested variants: %+v", got)
	}
	if got.Tool.AsProviderTool == nil || got.Tool.AsProviderTool.Kind != "openai:web_search" {
		t.Fatal("wrong provider branch")
	}
	if got.Units.AsHours.Amount != 2 || got.Detail.AsScore.Points != 42 || *got.Values[0].AsString != "seven" || *got.Values[1].AsInt != 7 || *got.Values[2].AsBool {
		t.Fatalf("wrong value: %+v", got)
	}
	future, err := client.Messages.Future(t.Context())
	if err != nil || future.AsCat != nil || future.AsDog != nil || len(future.Raw) == 0 {
		t.Fatalf("unknown variant: %v %v", future, err)
	}
	if _, err := json.Marshal(unions.Pet{AsDog: &unions.Dog{Tag: "cat"}}); err == nil {
		t.Fatal("mismatched tag accepted")
	}
}
