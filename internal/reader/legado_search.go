package reader

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var keyTemplate = regexp.MustCompile("{{\\s*key\\s*\\}\\}")
var pageTemplate = regexp.MustCompile("{{\\s*page\\s*\\}\\}")
var siteTemplate = regexp.MustCompile("{{\\s*source\\.getKey\\(\\)\\s*\\}\\}")

const (
	searchKeyMarker      = "lightbook-search-key-marker"
	maxTicketBytes       = 10000
	sourceRequestTimeout = 12 * time.Second
)

type SearchResult struct {
	Title  string `json:"title"`
	Author string `json:"author"`
	Intro  string `json:"intro"`
	Cover  string `json:"cover,omitempty"`
	Ticket string `json:"ticket"`
}

type searchHit struct {
	title   string
	author  string
	intro   string
	cover   string
	address *url.URL
}

type ticketData struct {
	UID     string
	Source  string
	URL     string
	Title   string
	Author  string
	Cover   string `json:",omitempty"`
	Expires int64
}

func (e *Engine) ticket(t ticketData) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(t)
	raw := bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
	mac := hmac.New(sha256.New, e.key[:])
	_, _ = mac.Write(raw)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (e *Engine) openTicket(uid, ticket string) (ticketData, error) {
	var t ticketData
	raw64, sig64, ok := strings.Cut(ticket, ".")
	if !ok || len(ticket) > maxTicketBytes {
		return t, ErrInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(raw64)
	if err != nil {
		return t, ErrInvalid
	}
	signature, err := base64.RawURLEncoding.DecodeString(sig64)
	if err != nil {
		return t, ErrInvalid
	}
	mac := hmac.New(sha256.New, e.key[:])
	_, _ = mac.Write(raw)
	if !hmac.Equal(signature, mac.Sum(nil)) || json.Unmarshal(raw, &t) != nil || t.UID != uid || time.Now().Unix() > t.Expires {
		return t, ErrInvalid
	}
	return t, nil
}

func (e *Engine) Search(ctx context.Context, uid, sourceID, keyword string) ([]SearchResult, error) {
	keyword, err := searchKeyword(keyword)
	if err != nil {
		return nil, err
	}
	r, origin, err := e.load(sourceID)
	if err != nil {
		return nil, err
	}
	u, err := searchSourceURL(keyword, r, origin)
	if err != nil {
		return nil, err
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, sourceRequestTimeout)
		defer cancel()
	}
	ctx = backgroundSourceContext(ctx)
	ctx, release, err := e.acquireDomainJob(ctx, u, false)
	if err != nil {
		return nil, err
	}
	defer release()
	hits, err := e.searchSourceHits(ctx, r, origin, u)
	if err != nil {
		return nil, err
	}
	return e.signSearchHits(uid, sourceID, hits), nil
}

func (e *Engine) signSearchHits(uid, sourceID string, hits []searchHit) []SearchResult {
	out := make([]SearchResult, 0, len(hits))
	expires := time.Now().Add(15 * time.Minute).Unix()
	for _, h := range hits {
		out = append(out, e.signSearchHit(uid, sourceID, h, expires))
	}
	return out
}

func (e *Engine) signSearchHit(uid, sourceID string, h searchHit, expires int64) SearchResult {
	data := ticketData{
		UID: uid, Source: sourceID, URL: h.address.String(), Title: h.title, Author: h.author, Cover: h.cover, Expires: expires,
	}
	signed := e.ticket(data)
	if len(signed) > maxTicketBytes && data.Cover != "" {
		data.Cover = ""
		signed = e.ticket(data)
	}
	return SearchResult{Title: h.title, Author: h.author, Intro: h.intro, Cover: e.coverTicket(uid, sourceID, h.cover, expires), Ticket: signed}
}

func searchSourceURL(keyword string, r rules, origin *url.URL) (*url.URL, error) {
	search, err := sourceSearchTemplate(r, origin)
	if err != nil {
		return nil, err
	}
	search = keyTemplate.ReplaceAllStringFunc(search, func(string) string { return url.QueryEscape(keyword) })
	u, err := resolve(origin, search)
	if err != nil {
		return nil, ErrUnsupported
	}
	return u, nil
}

func sourceSearchTemplate(r rules, origin *url.URL) (string, error) {
	if !safeURL(origin) || strings.ContainsAny(r.SearchURL, "\r\n") {
		return "", ErrUnsupported
	}
	search := strings.TrimSpace(r.SearchURL)
	search = siteTemplate.ReplaceAllStringFunc(search, func(string) string { return origin.String() })
	search = pageTemplate.ReplaceAllString(search, "1")
	marked := keyTemplate.ReplaceAllString(search, searchKeyMarker)
	if unsupported.MatchString(marked) {
		return "", ErrUnsupported
	}
	probe, err := resolve(origin, marked)
	if err != nil || strings.Contains(strings.ToLower(probe.Host), searchKeyMarker) ||
		(!strings.Contains(probe.EscapedPath(), searchKeyMarker) && !strings.Contains(probe.RawQuery, searchKeyMarker)) {
		return "", ErrUnsupported
	}
	return search, nil
}

func (e *Engine) searchSourceHits(ctx context.Context, r rules, origin, u *url.URL) ([]searchHit, error) {
	doc, current, err := e.document(ctx, u)
	if err != nil {
		return nil, err
	}
	rows := selectRule(ctx, doc.Selection, r.Search.List)
	out := []searchHit{}
	seen := map[string]bool{}
	for i := 0; i < min(rows.Length(), 80); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s := rows.Eq(i)
		title := label(valueRule(ctx, s, r.Search.Name, false), "", 120)
		address, err := resolve(current, valueRule(ctx, s, r.Search.URL, false))
		if title == "" || err != nil || !sameSite(origin, address) || seen[address.String()] {
			continue
		}
		seen[address.String()] = true
		author := label(valueRule(ctx, s, r.Search.Author, false), "", 90)
		intro := label(valueRule(ctx, s, r.Search.Intro, false), "", 300)
		out = append(out, searchHit{title: title, author: author, intro: intro, cover: coverAddress(current, valueRule(ctx, s, r.Search.Cover, false)), address: address})
	}
	return out, nil
}
