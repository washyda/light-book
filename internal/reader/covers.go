package reader

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
)

const (
	maxCoverURL        = 1536
	maxCoverInputBytes = 2 << 20
	maxCoverPixels     = 2_000_000
	maxCoverSide       = 640
	maxCoverEntries    = 96
)

func coverAddress(base *url.URL, path string) string {
	path = strings.TrimSpace(path)
	if !safeURL(base) || path == "" || len(path) > maxCoverURL || strings.ContainsAny(path, "\r\n") {
		return ""
	}
	u, err := base.Parse(path)
	// Book covers may be hosted on a CDN. Cross-site candidates must be
	// explicit HTTPS destinations extracted from source HTML, never input to
	// an open proxy. The regular source transport still checks every dial.
	if err != nil || !safeURL(u) || (!sameSite(base, u) && u.Scheme != "https") {
		return ""
	}
	u.Fragment = ""
	if address := u.String(); len(address) <= maxCoverURL {
		return address
	}
	return ""
}

func coverFromDetail(ctx context.Context, doc *goquery.Document, current *url.URL, r rules) string {
	if cover := coverAddress(current, valueRule(ctx, doc.Selection, r.Info.Cover, false)); cover != "" {
		return cover
	}
	for _, selector := range []string{`meta[property="og:image:secure_url"]`, `meta[property="og:image"]`, `meta[name="og:image"]`} {
		if raw, ok := doc.Find(selector).First().Attr("content"); ok {
			if cover := coverAddress(current, raw); cover != "" {
				return cover
			}
		}
	}
	return ""
}

type coverGrant struct {
	User    string `json:"u"`
	Source  string `json:"s"`
	Address string `json:"a"`
	Expires int64  `json:"e"`
}

func (e *Engine) coverSignature(raw []byte) []byte {
	mac := hmac.New(sha256.New, e.key[:])
	_, _ = mac.Write([]byte("reader-cover\x00"))
	_, _ = mac.Write(raw)
	return mac.Sum(nil)
}

func (e *Engine) coverTicket(userID, sourceID, address string, expires int64) string {
	if address == "" {
		return ""
	}
	raw, _ := json.Marshal(coverGrant{userID, sourceID, address, expires})
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(e.coverSignature(raw))
}

func (e *Engine) readCoverGrant(userID, ticket string) (coverGrant, error) {
	var grant coverGrant
	if len(ticket) > 4096 {
		return grant, ErrNotFound
	}
	left, right, ok := strings.Cut(ticket, ".")
	if !ok {
		return grant, ErrNotFound
	}
	raw, err1 := base64.RawURLEncoding.DecodeString(left)
	signature, err2 := base64.RawURLEncoding.DecodeString(right)
	if err1 != nil || err2 != nil || !hmac.Equal(signature, e.coverSignature(raw)) || json.Unmarshal(raw, &grant) != nil ||
		grant.User != userID || time.Now().Unix() > grant.Expires {
		return grant, ErrNotFound
	}
	return grant, nil
}

type coverEntry struct {
	bytes   []byte
	expires time.Time
}

type coverState struct {
	slots chan struct{}
	mu    sync.Mutex
	cache map[string]coverEntry
}

func newCoverState() *coverState {
	return &coverState{slots: make(chan struct{}, 8), cache: make(map[string]coverEntry)}
}

func (s *coverState) get(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.cache[key]
	return entry.bytes, ok && time.Now().Before(entry.expires)
}

func (s *coverState) put(key string, data []byte, ttl time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.cache[key]; !ok && len(s.cache) >= maxCoverEntries {
		var oldest time.Time
		var victim string
		for k, entry := range s.cache {
			if oldest.IsZero() || entry.expires.Before(oldest) {
				oldest, victim = entry.expires, k
			}
		}
		delete(s.cache, victim)
	}
	s.cache[key] = coverEntry{data, time.Now().Add(ttl)}
}

// Acquire the site limiter before non-blocking cover and shared job budgets
// to match acquireDomainJob's global acquisition order.
func (e *Engine) takeCoverSlot(ctx context.Context, endpoint *url.URL) (context.Context, func(), error) {
	domain := sourceDomain(endpoint)
	releaseDomain, err := e.domains.acquire(ctx, domain, isBackgroundSource(ctx))
	if err != nil {
		return ctx, nil, err
	}
	if err := takeSourceSlot(ctx, e.covers.slots, false); err != nil {
		releaseDomain()
		return ctx, nil, err
	}
	releaseJob, err := e.acquireSourceJob(ctx, false)
	if err != nil {
		<-e.covers.slots
		releaseDomain()
		return ctx, nil, err
	}
	return context.WithValue(ctx, heldSourceDomainKey{}, domain), func() {
		releaseJob()
		<-e.covers.slots
		releaseDomain()
	}, nil
}

func (e *Engine) SearchCover(ctx context.Context, userID, ticket string) ([]byte, error) {
	grant, err := e.readCoverGrant(userID, ticket)
	if err != nil {
		return nil, err
	}
	_, origin, err := e.load(grant.Source)
	if err != nil {
		return nil, ErrNotFound
	}
	address := coverAddress(origin, grant.Address)
	return e.imageCover(ctx, address)
}

func (e *Engine) ShelfCover(ctx context.Context, s *Store, username, id string) ([]byte, error) {
	item, locations, err := s.bookLocations(ctx, username, id)
	if err != nil {
		return nil, err
	}
	r, origin, err := e.load(item.SourceID)
	if err != nil {
		return nil, ErrNotFound
	}
	if address := coverAddress(origin, item.coverURL); address != "" {
		return e.imageCover(ctx, address)
	}
	// Older shelf entries carry only the location of the edition's details.
	// Backfill cover metadata on demand for visible books, not in a bulk job.
	var bookURL *url.URL
	for _, loc := range locations {
		if loc.sourceID == item.SourceID {
			bookURL, _ = resolve(origin, loc.address)
			break
		}
	}
	if bookURL == nil {
		return nil, ErrNotFound
	}
	key := "book:" + item.SourceID + ":" + bookURL.String()
	if _, checked := e.covers.get(key); checked {
		return nil, ErrNotFound
	}
	bgCtx := backgroundSourceContext(ctx)
	detailCtx, cancelDetail := context.WithTimeout(bgCtx, 6*time.Second)
	docCtx, release, err := e.takeCoverSlot(detailCtx, bookURL)
	if err != nil {
		cancelDetail()
		return nil, err
	}
	doc, current, err := e.document(docCtx, bookURL)
	release()
	if err != nil {
		timedOutOrCanceled := detailCtx.Err() != nil
		cancelDetail()
		if !timedOutOrCanceled {
			e.covers.put(key, nil, 5*time.Minute)
		}
		return nil, ErrNotFound
	}
	address := coverFromDetail(detailCtx, doc, current, r)
	cancelDetail()
	if address == "" {
		e.covers.put(key, nil, 30*time.Minute)
		return nil, ErrNotFound
	}
	saveCtx, cancelSave := context.WithTimeout(bgCtx, 3*time.Second)
	_, err = s.db.ExecContext(saveCtx, `UPDATE reader_books SET cover_url = ? WHERE id = ? AND source_revision = ? AND cover_url = '' AND user_id = (
		SELECT id FROM reader_accounts WHERE username = ? AND enabled = 1)`, address, id, item.SourceRevision, username)
	cancelSave()
	if err != nil {
		return nil, err
	}
	return e.imageCover(bgCtx, address)
}

func (e *Engine) imageCover(ctx context.Context, address string) ([]byte, error) {
	if address == "" {
		return nil, ErrNotFound
	}
	u, err := url.Parse(address)
	if err != nil || !safeURL(u) {
		return nil, ErrNotFound
	}
	if data, ok := e.covers.get(address); ok {
		return coverBytes(data)
	}
	ctx = backgroundSourceContext(ctx)
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	fetchCtx, release, err := e.takeCoverSlot(ctx, u)
	if err != nil {
		return nil, err
	}
	defer release()
	return e.cachedCover(fetchCtx, address)
}

func coverBytes(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, ErrNotFound
	}
	return data, nil
}

func (e *Engine) cachedCover(ctx context.Context, address string) ([]byte, error) {
	if data, ok := e.covers.get(address); ok {
		return coverBytes(data)
	}
	data := e.fetchCover(ctx, address)
	if ctx.Err() == nil {
		ttl := 6 * time.Hour
		if len(data) == 0 {
			ttl = 5 * time.Minute
		}
		e.covers.put(address, data, ttl)
	}
	return coverBytes(data)
}

func (e *Engine) fetchCover(ctx context.Context, address string) []byte {
	u, err := url.Parse(address)
	if err != nil || !safeURL(u) {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "LightBook/1.0")
	req.Header.Set("Accept", "image/jpeg, image/png, image/gif")
	if req.Header.Get("Accept-Encoding") == "" {
		req.Header.Set("Accept-Encoding", "gzip")
	}
	resp, err := e.doSource(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxCoverInputBytes {
		return nil
	}
	raw, err := readBoundedResponseBody(resp, maxCoverInputBytes, maxCoverInputBytes)
	if err != nil {
		return nil
	}
	return rasterCover(raw)
}

func rasterCover(raw []byte) []byte {
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png" && format != "gif") || config.Width < 24 || config.Height < 24 ||
		config.Width > maxCoverPixels || config.Height > maxCoverPixels/config.Width {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width != config.Width || height != config.Height {
		return nil
	}
	side := max(width, height)
	if side > maxCoverSide {
		width, height = max(1, width*maxCoverSide/side), max(1, height*maxCoverSide/side)
	}
	matte := image.NewRGBA(image.Rect(0, 0, width, height))
	if side <= maxCoverSide {
		draw.Draw(matte, matte.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(matte, matte.Bounds(), img, bounds.Min, draw.Over)
	} else {
		for y := range height {
			for x := range width {
				r, g, b, a := img.At(bounds.Min.X+(2*x+1)*bounds.Dx()/(2*width), bounds.Min.Y+(2*y+1)*bounds.Dy()/(2*height)).RGBA()
				matte.SetRGBA(x, y, color.RGBA{uint8((r + 65535 - a) >> 8), uint8((g + 65535 - a) >> 8), uint8((b + 65535 - a) >> 8), 255})
			}
		}
	}
	// Never serve the origin's bytes, headers, scripts, EXIF, or animation.
	var data bytes.Buffer
	if err := jpeg.Encode(&data, matte, &jpeg.Options{Quality: 84}); err != nil {
		return nil
	}
	return data.Bytes()
}
