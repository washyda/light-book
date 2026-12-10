package reader

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

const (
	maxSourceResponseBytes   = 3 << 20
	maxSourceDecodedBytes    = 6 << 20
	maxSourceTreeNodes       = 50000
	maxSourceTreeDepth       = 128
	maxSourceFormattingDepth = 48
)

var denyIPs = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}
var publicV6 = netip.MustParsePrefix("2000::/3")

func allowedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.Zone() == "" && ip.IsGlobalUnicast() && !ip.IsPrivate() && (!ip.Is6() || publicV6.Contains(ip)) &&
		!slices.ContainsFunc(denyIPs, func(p netip.Prefix) bool { return p.Contains(ip) })
}

func dialPublic(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || (port != "80" && port != "443") {
		return nil, ErrFetch
	}
	host, ok := sourceDNSName(host)
	if !ok {
		return nil, ErrFetch
	}
	// A fully qualified lookup never expands a source name with resolver
	// search suffixes, even if the deployment uses a large ndots value.
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
	if err != nil {
		var dnsErr *net.DNSError
		if probingSource(ctx) && errors.As(err, &dnsErr) && dnsErr.IsNotFound && !dnsErr.IsTemporary && !dnsErr.IsTimeout {
			if _, confirmErr := sourcePublicDNS.lookup(ctx, host); confirmErr == errDNSNameError {
				return nil, &sourceDNSMissingError{host: host}
			}
		}
		return nil, ErrFetch
	}
	ips, err = safeSourceAddresses(ctx, host, ips, sourcePublicDNS.lookup)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, ErrFetch
}

func sourceDNSName(host string) (string, bool) {
	host, err := idna.Lookup.ToASCII(host)
	if err != nil {
		return "", false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) > 253 || !strings.Contains(host, ".") {
		return "", false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return "", false
	}
	for _, suffix := range []string{".localhost", ".local", ".localdomain", ".internal", ".home.arpa", ".lan", ".home", ".onion"} {
		if strings.HasSuffix(host, suffix) {
			return "", false
		}
	}
	looksLikeAddress := true
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' ||
			strings.ContainsFunc(label, func(c rune) bool { return (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' }) {
			return "", false
		}
		if looksLikeAddress {
			digits, hex := strings.CutPrefix(label, "0x")
			looksLikeAddress = digits != "" && !strings.ContainsFunc(digits, func(c rune) bool {
				return (c < '0' || c > '9') && (!hex || c < 'a' || c > 'f')
			})
		}
	}
	// Some name resolution stacks accept shortened or hexadecimal IPv4
	// spellings. Do not treat an entirely numeric address as a DNS name.
	return host, !looksLikeAddress
}

func safeURL(u *url.URL) bool {
	if u == nil || u.User != nil || u.Opaque != "" || (u.Scheme != "https" && u.Scheme != "http") || len(u.String()) > 4096 {
		return false
	}
	if _, ok := sourceDNSName(u.Hostname()); !ok || strings.HasSuffix(u.Host, ":") {
		return false
	}
	return u.Port() == "" || (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80")
}

func sameSite(base, next *url.URL) bool {
	if !safeURL(base) || !safeURL(next) || (base.Scheme == "https" && next.Scheme != "https") {
		return false
	}
	baseName, _ := sourceDNSName(base.Hostname())
	nextName, _ := sourceDNSName(next.Hostname())
	if baseName == nextName {
		return true
	}
	a, e1 := publicsuffix.EffectiveTLDPlusOne(baseName)
	b, e2 := publicsuffix.EffectiveTLDPlusOne(nextName)
	return e1 == nil && e2 == nil && a == b
}

func checkSourceRedirect(r *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) > 4 || !sameSite(via[0].URL, r.URL) || !sameSite(via[len(via)-1].URL, r.URL) {
		return ErrFetch
	}
	// net/http adds this header automatically, including the full search
	// query in the URL. Never forward it even to an allowed sibling host.
	r.Header.Del("Referer")
	return nil
}

func resolve(base *url.URL, path string) (*url.URL, error) {
	if base == nil || strings.TrimSpace(path) == "" {
		return nil, ErrFetch
	}
	u, err := base.Parse(strings.TrimSpace(path))
	if err != nil || !sameSite(base, u) {
		return nil, ErrFetch
	}
	u.Fragment = ""
	return u, nil
}

func (e *Engine) document(ctx context.Context, u *url.URL) (*goquery.Document, *url.URL, error) {
	if !safeURL(u) {
		return nil, nil, ErrFetch
	}
	if probingSource(ctx) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, ErrFetch
	}
	req.Header.Set("User-Agent", "LightBook/1.0")
	req.Header.Set("Accept", "text/html, application/xhtml+xml")
	if req.Header.Get("Accept-Encoding") == "" {
		req.Header.Set("Accept-Encoding", "gzip")
	}
	resp, err := e.doSource(req)
	if err != nil {
		var dnsMissing *sourceDNSMissingError
		if probingSource(ctx) && errors.As(err, &dnsMissing) {
			return nil, nil, dnsMissing
		}
		if probingSource(ctx) && errors.Is(err, ErrNetworkBusy) {
			return nil, nil, ErrNetworkBusy
		}
		return nil, nil, ErrFetch
	}
	defer resp.Body.Close()
	current := u
	if resp.Request != nil && resp.Request.URL != nil {
		current = resp.Request.URL
	}
	if probingSource(ctx) && strings.EqualFold(resp.Header.Get("Cf-Mitigated"), "challenge") {
		return nil, nil, errSourceChallenge
	}
	if resp.StatusCode != 200 {
		return nil, nil, &sourceHTTPError{status: resp.StatusCode, host: current.Hostname()}
	}
	if t := resp.Header.Get("Content-Type"); t != "" {
		media, _, err := mime.ParseMediaType(t)
		if err != nil || (media != "text/html" && media != "application/xhtml+xml" && media != "text/plain") {
			return nil, nil, ErrUnsupported
		}
	}
	raw, err := readBoundedResponseBody(resp, maxSourceResponseBytes, maxSourceResponseBytes)
	_ = resp.Body.Close()
	if err != nil {
		return nil, nil, ErrFetch
	}
	releaseParser, err := takeSourceBudget(ctx, e.parser, e.parserSearch, true)
	if err != nil {
		return nil, nil, ErrFetch
	}
	defer releaseParser()
	charReader, err := charset.NewReader(bytes.NewReader(raw), resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, nil, ErrFetch
	}
	decoded, err := io.ReadAll(io.LimitReader(sourceDocumentReader{ctx, charReader}, maxSourceDecodedBytes+1))
	if err != nil || len(decoded) > maxSourceDecodedBytes || ctx.Err() != nil || !withinSourceHTMLTokenLimits(ctx, decoded) {
		return nil, nil, ErrFetch
	}
	tree, err := html.Parse(bytes.NewReader(decoded))
	if err != nil || ctx.Err() != nil || !withinSourceTreeLimits(ctx, tree) {
		return nil, nil, ErrFetch
	}
	doc := goquery.NewDocumentFromNode(tree)
	if probingSource(ctx) {
		if looksLikeAccessChallenge(doc) {
			return nil, nil, errSourceChallenge
		}
		if looksLikeMissingContent(doc) {
			return nil, nil, errSourceMissingContent
		}
	}
	return doc, current, nil
}

type sourceDocumentReader struct {
	context context.Context
	io.Reader
}

func (r sourceDocumentReader) Read(p []byte) (int, error) {
	if err := r.context.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func readBoundedResponseBody(resp *http.Response, maxDecoded, maxRaw int64) ([]byte, error) {
	ctx := context.Background()
	if resp.Request != nil {
		ctx = resp.Request.Context()
	}
	values := resp.Header.Values("Content-Encoding")
	if len(values) > 1 {
		return nil, ErrFetch
	}
	encoding := ""
	if len(values) == 1 {
		encoding = strings.TrimSpace(values[0])
	}
	switch {
	case encoding == "", strings.EqualFold(encoding, "identity"):
		limit := min(maxDecoded, maxRaw)
		data, err := io.ReadAll(io.LimitReader(sourceDocumentReader{ctx, resp.Body}, limit+1))
		if err != nil || int64(len(data)) > limit || ctx.Err() != nil {
			return nil, ErrFetch
		}
		return data, nil
	case strings.EqualFold(encoding, "gzip"):
		rawLimited := &io.LimitedReader{R: sourceDocumentReader{ctx, resp.Body}, N: maxRaw + 1}
		gz, err := gzip.NewReader(rawLimited)
		if err != nil {
			return nil, ErrFetch
		}
		defer gz.Close()
		data, err := io.ReadAll(io.LimitReader(sourceDocumentReader{ctx, gz}, maxDecoded+1))
		if err != nil || rawLimited.N == 0 || int64(len(data)) > maxDecoded || ctx.Err() != nil {
			return nil, ErrFetch
		}
		return data, nil
	default:
		return nil, ErrFetch
	}
}

func isHTMLVoidTag(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr":
		return true
	default:
		return false
	}
}

func isHTMLFormattingTag(tag string) bool {
	switch tag {
	case "a", "b", "big", "code", "em", "font", "i", "nobr", "s", "small", "strike", "strong", "tt", "u":
		return true
	default:
		return false
	}
}

func isHTMLFormattingMarker(tag string) bool {
	switch tag {
	case "applet", "marquee", "object", "table", "td", "th", "caption", "template":
		return true
	default:
		return false
	}
}

func shouldAutoCloseTop(stack []string, next string) bool {
	if len(stack) == 0 {
		return false
	}
	top := stack[len(stack)-1]
	switch top {
	case "p":
		switch next {
		case "p", "div", "section", "article", "ul", "ol", "li", "dl", "dt", "dd", "table", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "header", "footer", "main", "nav", "form", "pre":
			return true
		}
	case "li", "option", "tr":
		return next == top
	case "dd", "dt":
		return next == "dd" || next == "dt"
	case "td", "th":
		return next == "td" || next == "th"
	}
	return false
}

// withinSourceHTMLTokenLimits rejects oversized token streams, excessive nesting,
// and deeply stacked HTML5 active formatting elements before html.Parse allocates a DOM.
func withinSourceHTMLTokenLimits(ctx context.Context, data []byte) bool {
	z := html.NewTokenizer(bytes.NewReader(data))
	var stack []string
	var openFormatting []string
	activeFormatting, startTags, tags, tokens := 0, 0, 0, 0
	clearToMarker := func() {
		for len(openFormatting) > 0 {
			last := openFormatting[len(openFormatting)-1]
			openFormatting = openFormatting[:len(openFormatting)-1]
			if last == "" {
				return
			}
			activeFormatting--
		}
	}
	popElement := func() {
		closed := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if isHTMLFormattingMarker(closed) {
			clearToMarker()
		}
	}
	for {
		tokens++
		if tokens > maxSourceTreeNodes*3 || (tokens%256 == 0 && ctx.Err() != nil) {
			return false
		}
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return errors.Is(z.Err(), io.EOF)
		case html.SelfClosingTagToken:
			startTags++
			tags++
			if startTags > maxSourceTreeNodes || tags > maxSourceTreeNodes*2 {
				return false
			}
		case html.StartTagToken:
			startTags++
			tags++
			if startTags > maxSourceTreeNodes || tags > maxSourceTreeNodes*2 {
				return false
			}
			name, _ := z.TagName()
			tag := string(name)
			if isHTMLVoidTag(tag) {
				continue
			}
			if shouldAutoCloseTop(stack, tag) {
				popElement()
			}
			if len(stack) >= maxSourceTreeDepth {
				return false
			}
			stack = append(stack, tag)
			if isHTMLFormattingMarker(tag) {
				openFormatting = append(openFormatting, "")
			} else if isHTMLFormattingTag(tag) {
				openFormatting = append(openFormatting, tag)
				activeFormatting++
				if activeFormatting > maxSourceFormattingDepth {
					return false
				}
			}
		case html.EndTagToken:
			tags++
			if tags > maxSourceTreeNodes*2 {
				return false
			}
			name, _ := z.TagName()
			tag := string(name)
			if isHTMLVoidTag(tag) {
				continue
			}
			if isHTMLFormattingTag(tag) {
				for i := len(openFormatting) - 1; i >= 0 && openFormatting[i] != ""; i-- {
					if openFormatting[i] == tag {
						openFormatting = slices.Delete(openFormatting, i, i+1)
						activeFormatting--
						break
					}
				}
			}
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i] == tag {
					for len(stack) > i {
						popElement()
					}
					break
				}
			}
		}
	}
}

func withinSourceTreeLimits(ctx context.Context, root *html.Node) bool {
	// CSS selectors may walk descendants repeatedly. Bound the tree before
	// applying any source rules rather than relying only on the byte limit.
	left := maxSourceTreeNodes
	var visit func(*html.Node, int) bool
	visit = func(node *html.Node, depth int) bool {
		left--
		if left < 0 || depth > maxSourceTreeDepth || (left%256 == 0 && ctx.Err() != nil) {
			return false
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if !visit(child, depth+1) {
				return false
			}
		}
		return true
	}
	return root != nil && visit(root, 0)
}
