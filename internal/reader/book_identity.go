package reader

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type bookIdentity struct{ title, author string }

// SameBook deliberately excludes unknown authors. Two unrelated books can
// have the same title and must not be offered as interchangeable editions.
func SameBook(aTitle, aAuthor, bTitle, bAuthor string) bool {
	a, ok := identifyBook(aTitle, aAuthor)
	b, valid := identifyBook(bTitle, bAuthor)
	return ok && valid && a == b
}

func identifyBook(title, author string) (bookIdentity, bool) {
	key := bookIdentity{normalizeTitle(title), normalizeAuthor(author)}
	return key, key.title != "" && key.author != ""
}

func foldBookWords(value string) []string {
	value = cases.Fold().String(norm.NFKC.String(value))
	value = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, value)
	return strings.Fields(value)
}

func joinBookWords(words []string) string {
	// Ignore spaces inserted between CJK characters, but distinguish Latin
	// words so title identity does not equate "The Man" with "Theman".
	var out strings.Builder
	var previous rune
	for i, word := range words {
		first, _ := utf8.DecodeRuneInString(word)
		if i > 0 && !(unicode.Is(unicode.Han, previous) && unicode.Is(unicode.Han, first)) {
			out.WriteByte(' ')
		}
		out.WriteString(word)
		previous, _ = utf8.DecodeLastRuneInString(word)
	}
	return out.String()
}

func normalizeBookLabel(value string) string {
	return joinBookWords(foldBookWords(value))
}

func normalizeTitle(value string) string {
	value = normalizeBookLabel(value)
	if strings.HasPrefix(value, "《") && strings.HasSuffix(value, "》") {
		return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(value, "《"), "》"))
	}
	return value
}

func normalizeAuthor(value string) string {
	value = strings.Join(foldBookWords(value), " ")
	if prefix, author, found := strings.Cut(value, ":"); found {
		switch strings.ReplaceAll(strings.TrimSpace(prefix), " ", "") {
		case "作者", "作家", "著者", "author", "by":
			value = strings.TrimSpace(author)
		}
	} else {
		value = strings.TrimPrefix(value, "by ")
	}
	words := strings.Fields(value)
	if len(words) > 1 && words[len(words)-1] == "著" {
		words = words[:len(words)-1]
	}
	value = joinBookWords(words)
	switch value {
	case "", "未知", "佚名", "无名氏", "匿名", "未署名", "不详", "暂无", "unknown", "anonymous", "-", "—", "--", "n/a":
		return ""
	default:
		return value
	}
}
