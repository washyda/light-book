package httpapi

import (
	"testing"

	"light-book/internal/reader"
)

func TestSearchChangesOnlyIncludesChangedResults(t *testing.T) {
	first := reader.GroupedSearchResult{ID: "book-one", Title: "山间旧书", Variants: []reader.SearchVariant{{SourceID: "one", Ticket: "v1"}}}
	second := reader.GroupedSearchResult{ID: "book-two", Title: "窗外树影", Variants: []reader.SearchVariant{{SourceID: "two", Ticket: "v2"}}}
	patch, previous := searchChanges(nil, []reader.GroupedSearchResult{first})
	if len(patch) != 1 || patch[0].ID != first.ID {
		t.Fatalf("initial patch = %+v", patch)
	}
	patch, previous = searchChanges(previous, []reader.GroupedSearchResult{first, second})
	if len(patch) != 1 || patch[0].ID != second.ID {
		t.Fatalf("append patch = %+v", patch)
	}
	patch, previous = searchChanges(previous, []reader.GroupedSearchResult{second, first})
	if len(patch) != 0 {
		t.Fatalf("order alone must not resend books: %+v", patch)
	}
	first.Variants = append([]reader.SearchVariant{{SourceID: "first", Ticket: "new-ticket"}}, first.Variants...)
	patch, _ = searchChanges(previous, []reader.GroupedSearchResult{first, second})
	if len(patch) != 1 || patch[0].ID != first.ID || len(patch[0].Variants) != 2 {
		t.Fatalf("updated source patch = %+v", patch)
	}
}
