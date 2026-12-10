package reader

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"light-book/internal/catalog"

	"github.com/PuerkitoBio/goquery"
)

const probeSourceBudget = 14 * time.Second

type sourceProbeKey struct{}

func probingSource(ctx context.Context) bool { return ctx.Value(sourceProbeKey{}) != nil }

type sourceHTTPError struct {
	status int
	host   string
}

func (e *sourceHTTPError) Error() string { return fmt.Sprintf("%s (HTTP %d)", ErrFetch, e.status) }
func (e *sourceHTTPError) Unwrap() error { return ErrFetch }

type sourceDNSMissingError struct{ host string }

func (e *sourceDNSMissingError) Error() string { return ErrFetch.Error() }
func (e *sourceDNSMissingError) Unwrap() error { return ErrFetch }

var errSourceChallenge = fmt.Errorf("%w：站点要求访问验证", ErrFetch)
var errSourceMissingContent = fmt.Errorf("%w：页面内容不可用", ErrFetch)

func looksLikeAccessChallenge(doc *goquery.Document) bool {
	if doc.Find("#challenge-form, #cf-please-wait, [id^=cf-chl], form[action*='captcha'], iframe[src*='challenges.cloudflare.com']").Length() != 0 {
		return true
	}
	for _, heading := range []string{doc.Find("title").First().Text(), doc.Find("h1").First().Text()} {
		heading = strings.ToLower(strings.TrimSpace(heading))
		for _, clue := range []string{
			"just a moment", "attention required", "access denied", "verify you are human", "security check",
			"checking your browser", "too many requests", "unauthorized", "forbidden", "sign in", "log in", "login required",
			"安全验证", "访问验证", "人机验证", "请输入验证码", "访问受限", "禁止访问", "请先登录", "登录后", "会员专享", "订阅后",
		} {
			if strings.HasPrefix(heading, clue) {
				return true
			}
		}
		if heading == "登录" || heading == "用户登录" || heading == "登录页面" ||
			(heading == "login" && doc.Find("input[type=password]").Length() != 0) {
			return true
		}
	}
	return false
}

func looksLikeMissingContent(doc *goquery.Document) bool {
	for _, heading := range []string{doc.Find("title").First().Text(), doc.Find("h1").First().Text()} {
		heading = strings.ToLower(strings.TrimSpace(heading))
		for _, clue := range []string{"404 not found", "page not found", "页面不存在", "书籍不存在", "该书已下架", "小说不存在", "章节不存在"} {
			if strings.HasPrefix(heading, clue) {
				return true
			}
		}
	}
	return false
}

type probeKeyword struct {
	value      string
	known      bool
	configured bool
}

func probeKeywords(checkKeyword string, known []string) []probeKeyword {
	const maxKeywords = 3
	var keywords []probeKeyword
	seen := map[string]bool{}
	add := func(raw string, known, configured bool) {
		key, err := searchKeyword(raw)
		normalized := normalizeTitle(key)
		if err != nil || len(keywords) == maxKeywords || normalized == "" || seen[normalized] ||
			strings.ContainsAny(key, "\r\n\t") || (configured && unsupported.MatchString(key)) {
			return
		}
		seen[normalized] = true
		keywords = append(keywords, probeKeyword{value: key, known: known, configured: configured})
	}
	for _, title := range known {
		add(title, true, false)
		if len(keywords) == 2 {
			break
		}
	}
	add(checkKeyword, false, true)
	add("西游记", false, false)
	add("三国演义", false, false)
	return keywords
}

func probeHit(keyword probeKeyword, hits []searchHit) (searchHit, bool) {
	want := normalizeTitle(keyword.value)
	for _, hit := range hits {
		if normalizeTitle(hit.title) == want {
			return hit, true
		}
	}
	if !keyword.known {
		for _, hit := range hits {
			if keyword.configured || strings.Contains(normalizeTitle(hit.title), want) {
				return hit, true
			}
		}
	}
	return searchHit{}, false
}

func sameProbeHost(a, b string) bool {
	aName, aOK := sourceDNSName(a)
	bName, bOK := sourceDNSName(b)
	return aOK && bOK && aName == bName
}

func probeHTTPGone(err error, host string) bool {
	var status *sourceHTTPError
	return errors.As(err, &status) && status.status == http.StatusGone && sameProbeHost(status.host, host)
}

func (e *Engine) sourceGoneReason(ctx context.Context, err error, origin, search *url.URL) string {
	if !sameProbeHost(origin.Hostname(), search.Hostname()) {
		return ""
	}
	var missing *sourceDNSMissingError
	if errors.As(err, &missing) && sameProbeHost(missing.host, origin.Hostname()) {
		return "公共 DNS 的 IPv4 和 IPv6 查询均确认源站域名不存在（NXDOMAIN）。"
	}
	if !probeHTTPGone(err, origin.Hostname()) {
		return ""
	}
	// Removing an API endpoint or one book is not evidence that the source
	// itself is gone. Corroborate 410 with a different URL on the origin.
	home := *origin
	home.RawQuery, home.ForceQuery = "", false
	home.Fragment, home.RawFragment = "", ""
	if home.Path == "" {
		home.Path = "/"
	}
	searchPath := search.Path
	if searchPath == "" {
		searchPath = "/"
	}
	if home.Path == searchPath {
		return ""
	}
	_, _, confirmErr := e.document(ctx, &home)
	if probeHTTPGone(confirmErr, origin.Hostname()) {
		return "源站的搜索入口和首页均明确返回 HTTP 410（已移除）。"
	}
	return ""
}

func probeProse(text string) bool {
	trimmed := strings.TrimSpace(text)
	if utf8.RuneCountInString(trimmed) <= 240 {
		for _, clue := range []string{"请先登录", "登录后阅读", "登录后查看", "请订阅", "订阅后阅读", "请购买", "本章未解锁", "解锁后阅读", "获取验证码", "请完成安全验证", "本章内容加载失败"} {
			if strings.Contains(trimmed, clue) {
				return false
			}
		}
	}
	letters := 0
	for _, ch := range trimmed {
		if unicode.IsLetter(ch) {
			letters++
			if letters >= 24 {
				return true
			}
		}
	}
	return false
}

// ProbeSource observes one rule revision and never changes the source itself.
// An empty outcome means the caller canceled or the shared request slots
// were already busy. Neither is an observation about the source.
func (e *Engine) ProbeSource(ctx context.Context, target catalog.SourceHealthTarget) catalog.HealthObservation {
	parent := ctx
	if parent.Err() != nil {
		return catalog.HealthObservation{}
	}
	// Disabled sources may still be manually tested by an administrator.
	source := target.Source
	source.Enabled = true
	r, supported := compatible(source, target.Raw)
	if !supported {
		return catalog.HealthObservation{Outcome: catalog.HealthIncompatible, Reason: "当前阅读引擎不支持这套书源规则，未判为废弃。"}
	}
	origin, _ := url.Parse(source.URL)
	if !e.probeSlotsAvailable() {
		return catalog.HealthObservation{}
	}
	bgCtx := context.WithValue(backgroundSourceContext(parent), sourceProbeKey{}, true)
	probe, cancel := context.WithTimeout(bgCtx, probeSourceBudget)
	defer cancel()

	var readable []string
	var busy, temporary, restricted, searchAnswered, hitSeen bool
	var emptyToc, emptyChapter int
	tried := map[string]bool{}
	noteError := func(err error) {
		if errors.Is(err, ErrNetworkBusy) {
			busy = true
			return
		}
		if errors.Is(err, errSourceMissingContent) {
			return
		}
		temporary = true
		var status *sourceHTTPError
		restricted = restricted || errors.Is(err, errSourceChallenge) ||
			(errors.As(err, &status) && (status.status == http.StatusUnauthorized || status.status == http.StatusForbidden || status.status == http.StatusTooManyRequests))
	}
	for _, keyword := range probeKeywords(r.Search.CheckKeyword, target.Health.KnownBooks) {
		if probe.Err() != nil || restricted {
			break
		}
		search, err := searchSourceURL(keyword.value, r, origin)
		if err != nil {
			noteError(err)
			continue
		}
		hits, err := e.searchSourceHits(probe, r, origin, search)
		if err != nil {
			if !searchAnswered {
				if reason := e.sourceGoneReason(probe, err, origin, search); reason != "" && probe.Err() == nil {
					return catalog.HealthObservation{Outcome: catalog.HealthDeadEvidence, Reason: reason}
				}
			}
			noteError(err)
			continue
		}
		searchAnswered = true
		hit, ok := probeHit(keyword, hits)
		if !ok || tried[hit.address.String()] {
			continue
		}
		tried[hit.address.String()] = true
		hitSeen = true
		book, err := e.openSourceAt(probe, r, origin, hit.address, hit.title, hit.author, source.ID, 2)
		if err != nil {
			if keyword.known && errors.Is(err, errEmptyToc) {
				emptyToc++
			} else if !errors.Is(err, errEmptyToc) {
				noteError(err)
			}
			continue
		}
		var verified bool
		empty := 0
		for _, chapter := range book.Chapters {
			if probe.Err() != nil || restricted {
				break
			}
			address, err := resolve(origin, chapter.URL)
			if err != nil {
				noteError(err)
				continue
			}
			content, err := e.readSourceChapter(probe, r, address, chapter)
			if errors.Is(err, errEmptyChapter) {
				empty++
			} else if err != nil {
				noteError(err)
			} else if probeProse(content.Text) {
				verified = true
				break
			}
		}
		if verified {
			readable = append(readable, hit.title)
			if len(readable) >= 2 || len(target.Health.KnownBooks) >= 2 {
				break
			}
		} else if keyword.known && empty == len(book.Chapters) {
			emptyChapter++
		}
	}
	switch {
	case parent.Err() != nil:
		return catalog.HealthObservation{}
	case len(readable) > 0:
		return catalog.HealthObservation{Outcome: catalog.HealthReadable, Reason: "已通过真实搜索、目录和正文读取验证。", KnownBooks: readable}
	case restricted:
		return catalog.HealthObservation{Outcome: catalog.HealthTemporaryError, Reason: "检测遇到限流、登录或访问验证，未自动判为废弃。"}
	case emptyToc >= 2:
		return catalog.HealthObservation{Outcome: catalog.HealthRuleError, Reason: "两本以往已读通的书仍可搜到，但均无法解析目录。"}
	case emptyChapter >= 2:
		return catalog.HealthObservation{Outcome: catalog.HealthRuleError, Reason: "两本以往已读通的书仍可搜到并打开目录，但均无法解析正文。"}
	case busy && !searchAnswered && !temporary:
		return catalog.HealthObservation{}
	case temporary || probe.Err() != nil:
		return catalog.HealthObservation{Outcome: catalog.HealthTemporaryError, Reason: "本次检测遇到网络异常、超时或访问限制，证据不足。"}
	case hitSeen:
		return catalog.HealthObservation{Outcome: catalog.HealthNoMatch, Reason: "找到探测样本，但未验证出可读正文，不作为废弃证据。"}
	default:
		return catalog.HealthObservation{Outcome: catalog.HealthNoMatch, Reason: "探测关键词没有匹配到合适的书，不作为废弃证据。"}
	}
}
