package reader

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

var errEmptyToc = fmt.Errorf("%w：未能解析目录", ErrUnsupported)
var errEmptyChapter = fmt.Errorf("%w：未能解析章节正文", ErrUnsupported)

// openLocation only accepts locations verified by openTicket or read from the
// library's saved alternatives, and rechecks the current source rules and URL.
func (e *Engine) openLocation(ctx context.Context, title, author string, loc bookLocation) (Book, error) {
	return e.openLocationWithCache(ctx, title, author, loc, false)
}

func (e *Engine) openLocationFresh(ctx context.Context, title, author string, loc bookLocation) (Book, error) {
	return e.openLocationWithCache(ctx, title, author, loc, true)
}

func (e *Engine) openLocationWithCache(ctx context.Context, title, author string, loc bookLocation, bypassCache bool) (Book, error) {
	r, origin, err := e.load(loc.sourceID)
	if err != nil {
		return Book{}, err
	}
	u, err := resolve(origin, loc.address)
	if err != nil {
		return Book{}, err
	}
	key := newCatalogCacheKey(loc.sourceID, u.String(), r)
	if !bypassCache {
		if book, ok := e.catalogCache.get(key, time.Now()); ok {
			book.Title, book.Author = title, author
			return book, nil
		}
	}
	ctx, release, err := e.acquireDomainJob(ctx, u, isBackgroundSource(ctx))
	if err != nil {
		return Book{}, err
	}
	defer release()
	book, err := e.openSourceAt(ctx, r, origin, u, title, author, loc.sourceID, maxChapters)
	if err == nil && ctx.Err() == nil {
		e.catalogCache.put(key, book, time.Now())
	}
	return book, err
}

// openSourceAt also serves the bounded probe, which already owns a network slot
// and uses a single snapshot of the source rules.
func (e *Engine) openSourceAt(ctx context.Context, r rules, origin, u *url.URL, title, author, sourceID string, limit int) (Book, error) {
	b := Book{Title: title, Author: author, Format: "在线", SourceID: sourceID}
	doc, current, err := e.document(ctx, u)
	if err != nil {
		return Book{}, err
	}
	b.coverURL = coverFromDetail(ctx, doc, current, r)
	if pageURL := valueRule(ctx, doc.Selection, r.Info.Toc, false); pageURL != "" {
		next, err := resolve(current, pageURL)
		if err != nil || !sameSite(origin, next) {
			if probingSource(ctx) {
				return Book{}, ErrFetch
			}
		} else if next.String() != current.String() {
			doc, current, err = e.document(ctx, next)
			if err != nil {
				return Book{}, err
			}
		}
	}
	seenChapter, seenPage := map[string]bool{}, map[string]bool{}
	blockedLink := false
	for n := 0; n < 3 && len(b.Chapters) < limit; n++ {
		seenPage[current.String()] = true
		list := strings.TrimSpace(r.Toc.List)
		reverse := strings.HasPrefix(list, "-")
		if reverse {
			list = strings.TrimPrefix(list, "-")
		}
		rows := selectRule(ctx, doc.Selection, list)
		for j := 0; j < rows.Length() && len(b.Chapters) < limit; j++ {
			if err := ctx.Err(); err != nil {
				return Book{}, err
			}
			i := j
			if reverse {
				i = rows.Length() - 1 - j
			}
			item := rows.Eq(i)
			title := label(valueRule(ctx, item, r.Toc.Name, false), "", 120)
			address := valueRule(ctx, item, r.Toc.URL, false)
			u, err := resolve(current, address)
			blockedLink = blockedLink || (address != "" && (err != nil || !sameSite(origin, u)))
			if err != nil || title == "" || !sameSite(origin, u) || seenChapter[u.String()] {
				continue
			}
			seenChapter[u.String()] = true
			b.Chapters = append(b.Chapters, Chapter{Title: title, URL: u.String()})
		}
		if len(b.Chapters) >= limit {
			b.tocPartial = true
			break
		}
		address := valueRule(ctx, doc.Selection, r.Toc.Next, false)
		next, err := resolve(current, address)
		blockedLink = blockedLink || (address != "" && (err != nil || !sameSite(origin, next)))
		if err != nil || !sameSite(origin, next) || seenPage[next.String()] {
			break
		}
		if n == 2 {
			b.tocPartial = true
			break
		}
		nDoc, nURL, err := e.document(ctx, next)
		if err != nil {
			if probingSource(ctx) && len(b.Chapters) == 0 {
				return Book{}, err
			}
			b.tocPartial = true
			break
		}
		if seenPage[nURL.String()] {
			break
		}
		doc, current = nDoc, nURL
	}
	if len(b.Chapters) == 0 {
		if probingSource(ctx) && blockedLink {
			return Book{}, ErrFetch
		}
		return Book{}, errEmptyToc
	}
	for i := 1; i < len(b.Chapters); i++ {
		b.Chapters[i-1].nextURL = b.Chapters[i].URL
	}
	return b, nil
}

func (e *Engine) ReadChapter(ctx context.Context, sourceID string, c Chapter) (Chapter, error) {
	if c.URL == "" {
		return c, nil
	}
	r, origin, err := e.load(sourceID)
	if err != nil {
		return Chapter{}, err
	}
	u, err := resolve(origin, c.URL)
	if err != nil {
		return Chapter{}, err
	}
	ctx, release, err := e.acquireDomainJob(ctx, u, isBackgroundSource(ctx))
	if err != nil {
		return Chapter{}, err
	}
	defer release()
	return e.readSourceChapter(ctx, r, u, c)
}

func (e *Engine) readSourceChapter(ctx context.Context, r rules, u *url.URL, c Chapter) (Chapter, error) {
	const maxParts = 8
	// A source can return its next chapter from this rule once the current
	// chapter has no more parts. The TOC boundary prevents merging chapters.
	after, _ := resolve(u, c.nextURL)
	if after != nil && strings.TrimSpace(r.Content.Next) != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 14*time.Second)
		defer cancel()
	}
	key := func(link *url.URL) string {
		return strings.ToLower(link.Hostname()) + link.EscapedPath() + "?" + link.Query().Encode()
	}
	var text strings.Builder
	seen := map[string]bool{}
	for part, requested := 0, u; ; part++ {
		if part >= maxParts {
			return Chapter{}, fmt.Errorf("%w：正文分段过多", ErrUnsupported)
		}
		doc, current, err := e.document(ctx, requested)
		if err != nil {
			return Chapter{}, err
		}
		currentKey := key(current)
		if part > 0 && (after != nil && currentKey == key(after) || seen[currentKey]) {
			break
		}
		seen[currentKey] = true
		seen[key(requested)] = true
		body := strings.TrimSpace(applyReplace(valueRule(ctx, doc.Selection, r.Content.Text, true), r.Content.Replace))
		if body == "" {
			return Chapter{}, errEmptyChapter
		}
		if text.Len()+len(body)+min(1, part) > maxChapterText {
			return Chapter{}, fmt.Errorf("%w：正文超过长度上限", ErrUnsupported)
		}
		if text.Len() > 0 {
			text.WriteByte('\n')
		}
		text.WriteString(body)
		if after == nil || strings.TrimSpace(r.Content.Next) == "" {
			break
		}
		link := valueRule(ctx, doc.Selection, r.Content.Next, false)
		next, err := resolve(current, link)
		if err != nil || !sameSite(u, next) || key(next) == key(after) || seen[key(next)] {
			break
		}
		requested = next
	}
	c.Text = text.String()
	c.URL = ""
	c.nextURL = ""
	return c, nil
}
