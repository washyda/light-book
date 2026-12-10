package reader

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

func chapterKey(title string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, norm.NFKC.String(title))
}

var chapterPrefix = regexp.MustCompile(`^(?:第\s*([0-9零〇一二两兩三四五六七八九十百千]+)\s*([章回节節话話])|(?:chapter\s+|ch\.\s*)([0-9]+)\b)`)

type chapterNumber struct {
	number int
	kind   string
	tail   string
}

func chapterOrdinal(title string) chapterNumber {
	title = strings.ToLower(strings.TrimSpace(norm.NFKC.String(title)))
	c := chapterPrefix.FindStringSubmatch(title)
	if c == nil {
		return chapterNumber{}
	}
	digits, kind := c[1], c[2]
	switch kind {
	case "":
		digits, kind = c[3], "章"
	case "節":
		kind = "节"
	case "話":
		kind = "话"
	}
	number, err := strconv.Atoi(digits)
	if err != nil {
		number = chineseOrdinal(digits)
	}
	if number <= 0 {
		return chapterNumber{}
	}
	return chapterNumber{number, kind, chapterKey(title[len(c[0]):])}
}

func chineseOrdinal(s string) int {
	digits := "零一二三四五六七八九"
	if !strings.ContainsAny(s, "十百千") {
		n := 0
		for _, r := range s {
			i := strings.IndexRune(digits, r) / len("零")
			switch r {
			case '零', '〇':
				i = 0
			case '两', '兩':
				i = 2
			default:
				if i <= 0 {
					return 0
				}
			}
			n = n*10 + i
			if n > maxChapters*10 {
				return 0
			}
		}
		return n
	}
	total, current := 0, 0
	hasDigit, sawZero := false, false
	for _, r := range s {
		if r == '零' || r == '〇' {
			if hasDigit || sawZero {
				return 0
			}
			current = 0
			sawZero = true
			continue
		}
		if i := strings.IndexRune(digits, r); i > 0 {
			if hasDigit {
				return 0
			}
			current = i / len("零")
			hasDigit = true
			sawZero = false
			continue
		}
		if r == '两' || r == '兩' {
			if hasDigit {
				return 0
			}
			current = 2
			hasDigit = true
			sawZero = false
			continue
		}
		scale := 0
		switch r {
		case '十':
			scale = 10
		case '百':
			scale = 100
		case '千':
			scale = 1000
		default:
			return 0
		}
		if sawZero {
			return 0
		}
		if !hasDigit {
			current = 1
		}
		total += current * scale
		current = 0
		hasDigit = false
	}
	if sawZero {
		return 0
	}
	return total + current
}

func matchChapter(p Progress, title string, chapters []Chapter) Progress {
	matched, _ := matchChapterRank(p, title, chapters)
	return matched
}

func matchChapterRank(p Progress, title string, chapters []Chapter) (Progress, int) {
	key, ordinal := chapterKey(title), chapterOrdinal(title)
	index, rank, distance := min(p.Chapter, len(chapters)-1), 0, 0
	for i, c := range chapters {
		currentRank := 0
		if key != "" && chapterKey(c.Title) == key {
			currentRank = 3
		} else if ordinal.number > 0 {
			o := chapterOrdinal(c.Title)
			if ordinal.kind == o.kind && ordinal.number == o.number {
				currentRank = 1
				if ordinal.tail == o.tail {
					currentRank = 2
				}
			}
		}
		currentDistance := max(i-p.Chapter, p.Chapter-i)
		if currentRank > rank || currentRank != 0 && currentRank == rank && currentDistance < distance {
			index, rank, distance = i, currentRank, currentDistance
		}
	}
	position := 0.0
	if rank >= 2 {
		position = p.Position
	}
	return Progress{Chapter: index, Position: position}, rank
}
