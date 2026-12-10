package reader

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type searchHitRef struct{ source, row int }

type unsignedSearchGroup struct {
	result   GroupedSearchResult
	variants []searchHitRef
	cover    searchHitRef
	hasCover bool
}

func groupSearchResults(sources []searchCandidate, items [][]searchHit, query searchQuery, sign func(searchHitRef) SearchResult) []GroupedSearchResult {
	known := make(map[bookIdentity]int)
	groups := make([]unsignedSearchGroup, 0)
	for i, source := range sources {
		seen := make(map[int]bool)
		for row, item := range items[i] {
			ref := searchHitRef{i, row}
			id := source.source.ID + ":" + strconv.Itoa(row)
			key, knownAuthor := identifyBook(item.title, item.author)
			if knownAuthor {
				if index, exists := known[key]; exists {
					current := &groups[index]
					if !seen[index] && len(current.variants) < maxSearchVariants {
						current.variants = append(current.variants, ref)
					}
					seen[index] = true
					if current.result.Intro == "" {
						current.result.Intro = item.intro
					}
					if !current.hasCover && item.cover != "" {
						current.cover, current.hasCover = ref, true
					}
					continue
				}
				known[key] = len(groups)
				seen[len(groups)] = true
				hash := sha256.Sum256([]byte(key.title + "\x00" + key.author))
				id = hex.EncodeToString(hash[:16])
			}
			groups = append(groups, unsignedSearchGroup{
				result: GroupedSearchResult{ID: id, Title: item.title, Author: item.author, Intro: item.intro,
					Relevance: query.relevance(key)},
				variants: []searchHitRef{ref}, cover: ref, hasCover: item.cover != "",
			})
		}
	}
	slices.SortStableFunc(groups, func(a, b unsignedSearchGroup) int {
		if n := cmp.Compare(b.result.Relevance, a.result.Relevance); n != 0 {
			return n
		}
		return cmp.Compare(len(b.variants), len(a.variants))
	})
	visible := groups[:min(len(groups), maxSearchGroups)]
	out := make([]GroupedSearchResult, 0, len(visible))
	for _, group := range visible {
		result := group.result
		if group.hasCover {
			result.Cover = sign(group.cover).Cover
		}
		result.Variants = make([]SearchVariant, 0, len(group.variants))
		for _, ref := range group.variants {
			source := sources[ref.source].source
			result.Variants = append(result.Variants, SearchVariant{SourceID: source.ID, SourceName: label(source.Name, "书源", 120), Ticket: sign(ref).Ticket})
		}
		out = append(out, result)
	}
	return out
}

// Search tolerates punctuation and spacing differences without loosening
// the stricter title+author identity used to merge different sites.
func compactSearchLabel(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) {
			return r
		}
		return -1
	}, s)
}

type searchQuery struct{ title, compact string }

func newSearchQuery(keyword string) searchQuery {
	title := normalizeTitle(keyword)
	return searchQuery{title, compactSearchLabel(title)}
}

func (q searchQuery) matchesTitle(title string) bool {
	return q.title != "" && (q.title == title || q.compact != "" && q.compact == compactSearchLabel(title))
}

func (query searchQuery) relevance(book bookIdentity) int {
	if query.title == "" {
		return 0
	}
	if book.title == query.title {
		return 100
	}
	q, t, a := query.compact, compactSearchLabel(book.title), compactSearchLabel(book.author)
	if q == "" {
		return 0
	}
	switch {
	case q == t:
		return 98
	case t != "" && a != "" && (q == t+a || q == a+t):
		return 96
	case strings.HasPrefix(t, q):
		return 85
	case q == a:
		return 80
	case strings.Contains(t, q):
		return 75
	case strings.HasPrefix(a, q):
		return 60
	case strings.Contains(a, q):
		return 50
	default:
		return 0
	}
}
