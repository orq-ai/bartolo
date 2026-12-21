package shelf_test

import (
	"os"
	"testing"

	"example.com/shelf"
)

func TestFeatured(t *testing.T) {
	client, err := shelf.New(shelf.WithBaseURL(os.Getenv("SDK_URL")))
	if err != nil {
		t.Fatal(err)
	}
	book, err := client.Books.Featured(t.Context())
	if err != nil || book.ID != "b1" || book.Title != "Dune" {
		t.Fatalf("featured: %+v %v", book, err)
	}
}
