package reader

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"light-book/internal/catalog"
)

const publicNovelText = "混沌未分天地乱，茫茫渺渺无人见。自从盘古破鸿蒙，开辟从兹清浊辨。覆载群生仰至仁，发明万物皆成善。"

func probeFixture(t *testing.T) (*Engine, catalog.SourceHealthTarget) {
	t.Helper()
	e := newSearchTestEngine(t)
	src := addSearchSource(t, e.catalog, "探测示例", "books.example", true)
	target, err := e.catalog.HealthTarget(src.ID)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Search map[string]string `json:"ruleSearch"`
	}
	if err := json.Unmarshal(target.Raw, &raw); err != nil {
		t.Fatal(err)
	}
	raw.Search["checkKeyWord"] = "试读一"
	var decoded map[string]any
	if err := json.Unmarshal(target.Raw, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded["ruleSearch"] = raw.Search
	if target.Raw, err = json.Marshal(decoded); err != nil {
		t.Fatal(err)
	}
	return e, target
}

func TestProbeReadsActualChapterUsingConfiguredAndFallbackKeywords(t *testing.T) {
	e, target := probeFixture(t)
	target.Source.Enabled = false // manual diagnosis doesn't reenable the source
	var requests []string
	e.client.Transport = fakeHTTP(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.RequestURI())
		body := ""
		switch r.URL.Path {
		case "/search":
			title := r.URL.Query().Get("q")
			switch title {
			case "试读一":
				body = searchRow("/one", title, "作者甲", "")
			case "西游记":
				body = searchRow("/two", title, "吴承恩", "")
			default:
				t.Fatalf("unexpected query: %q", title)
			}
		case "/one", "/two":
			body = fmt.Sprintf(`<div id="chapters"><a href="%s/chapter">第一回</a></div>`, r.URL.Path)
		case "/one/chapter", "/two/chapter":
			body = `<main id="text">` + publicNovelText + `</main>`
		default:
			t.Fatalf("unexpected URL %s", r.URL)
		}
		return searchHTML(200, body, r), nil
	})
	o := e.ProbeSource(context.Background(), target)
	if o.Outcome != catalog.HealthReadable || !slices.Equal(o.KnownBooks, []string{"试读一", "西游记"}) || len(requests) != 6 {
		t.Fatalf("probe = %+v, requests = %v", o, requests)
	}
}

func TestProbeNeverTreatsMissingSamplesAsRuleFailure(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		known     []string
		searchHit func(string) bool
		bookHTML  string
		prose     string
		want      catalog.HealthOutcome
	}{
		{"empty search despite two historical titles", []string{"旧书甲", "旧书乙"}, func(string) bool { return false }, "", "", catalog.HealthNoMatch},
		{"two matched historical titles lack TOCs", []string{"旧书甲", "旧书乙"}, func(q string) bool { return strings.HasPrefix(q, "旧书") }, "<main>图书详情</main>", "", catalog.HealthRuleError},
		{"two matched historical titles lack prose", []string{"旧书甲", "旧书乙"}, func(q string) bool { return strings.HasPrefix(q, "旧书") }, `<div id="chapters"><a href="/chapter">第一章</a></div>`, "<main>正文布局改版了</main>", catalog.HealthRuleError},
		{"one historical title with broken TOC", []string{"旧书甲"}, func(q string) bool { return q == "旧书甲" }, "<main>图书详情</main>", "", catalog.HealthNoMatch},
		{"newly discovered titles with broken TOCs", nil, func(string) bool { return true }, "<main>图书详情</main>", "", catalog.HealthNoMatch},
		{"chapter paywall text is not readable", nil, func(string) bool { return true }, `<div id="chapters"><a href="/chapter">第一章</a></div>`, `<main id="text">本章内容仅向会员开放，请购买本章后再继续阅读，感谢您的支持和理解。</main>`, catalog.HealthNoMatch},
		{"private-link policy is not rule failure", []string{"旧书甲", "旧书乙"}, func(q string) bool { return strings.HasPrefix(q, "旧书") }, `<div id="chapters"><a href="http://127.0.0.1">第一章</a></div>`, "", catalog.HealthTemporaryError},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			e, target := probeFixture(t)
			target.Health.KnownBooks = scenario.known
			e.client.Transport = fakeHTTP(func(r *http.Request) (*http.Response, error) {
				body := "<main></main>"
				switch {
				case r.URL.Path == "/search":
					q := r.URL.Query().Get("q")
					if scenario.searchHit(q) {
						body = searchRow(fmt.Sprintf("/title/%x", []byte(q)), q, "作者甲", "")
					}
				case strings.HasPrefix(r.URL.Path, "/title/"):
					body = scenario.bookHTML
				case r.URL.Path == "/chapter":
					body = scenario.prose
				default:
					t.Fatalf("unexpected URL %s", r.URL)
				}
				return searchHTML(200, body, r), nil
			})
			o := e.ProbeSource(context.Background(), target)
			if o.Outcome != scenario.want {
				t.Fatalf("probe = %+v, want %s", o, scenario.want)
			}
		})
	}
}

func TestProbeOnlyUsesCorroboratedOriginRemovalAsHardEvidence(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		probe      int
		home       int
		body       string
		dnsHost    string
		want       catalog.HealthOutcome
		reasonPart string
	}{
		{"rate limited", 429, 0, "", "", catalog.HealthTemporaryError, "限流"},
		{"HTTP authentication", 401, 0, "", "", catalog.HealthTemporaryError, "登录"},
		{"forbidden", 403, 0, "", "", catalog.HealthTemporaryError, "访问验证"},
		{"captcha HTML", 200, 0, `<title>Just a moment...</title><form id="challenge-form"></form>`, "", catalog.HealthTemporaryError, "访问验证"},
		{"not found", 404, 0, "", "", catalog.HealthTemporaryError, ""},
		{"search removed but host still alive", 410, 200, "<html><body>主页</body></html>", "", catalog.HealthTemporaryError, ""},
		{"search and home removed", 410, 410, "", "", catalog.HealthDeadEvidence, "HTTP 410"},
		{"confirmed DNS of configured host", 0, 0, "", "books.example", catalog.HealthDeadEvidence, "NXDOMAIN"},
		{"confirmed DNS of redirect host", 0, 0, "", "m.books.example", catalog.HealthTemporaryError, ""},
		{"foreign redirect cannot be probed", 302, 0, "", "", catalog.HealthTemporaryError, ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			e, target := probeFixture(t)
			e.client.Transport = fakeHTTP(func(r *http.Request) (*http.Response, error) {
				if scenario.dnsHost != "" {
					return nil, &sourceDNSMissingError{host: scenario.dnsHost}
				}
				switch r.URL.Path {
				case "/search":
					resp := searchHTML(scenario.probe, scenario.body, r)
					if scenario.probe == 302 {
						resp.Header.Set("Location", "https://other.example/")
					}
					return resp, nil
				case "/":
					if scenario.home == 0 {
						t.Fatalf("unexpected home fetch %s", r.URL)
					}
					return searchHTML(scenario.home, scenario.body, r), nil
				default:
					t.Fatalf("unexpected request %s", r.URL)
					return nil, nil
				}
			})
			o := e.ProbeSource(context.Background(), target)
			if o.Outcome != scenario.want || !strings.Contains(o.Reason, scenario.reasonPart) {
				t.Fatalf("probe = %+v, want %s with %q", o, scenario.want, scenario.reasonPart)
			}
		})
	}
}

func TestProbeReturnsNoEvidenceOnCancellationOrLocalBusy(t *testing.T) {
	e, target := probeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	e.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		cancel()
		return nil, req.Context().Err()
	})
	if o := e.ProbeSource(ctx, target); o.Outcome != "" {
		t.Fatalf("recorded canceled check as evidence: %+v", o)
	}
	for range cap(e.slots) {
		e.slots <- struct{}{}
	}
	if o := e.ProbeSource(context.Background(), target); o.Outcome != "" {
		t.Fatalf("recorded local overload as evidence: %+v", o)
	}
}

func TestProbeConfirmsGoneAgainstConfiguredHomePath(t *testing.T) {
	e, target := probeFixture(t)
	target.Source.URL += "/novels"
	e.client.Transport = fakeHTTP(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/search":
			return searchHTML(410, "", r), nil
		case "/novels":
			return searchHTML(200, "<main>书城仍然运行</main>", r), nil
		default:
			t.Fatalf("check used an unrelated path: %s", r.URL)
			return nil, nil
		}
	})
	if o := e.ProbeSource(context.Background(), target); o.Outcome != catalog.HealthTemporaryError {
		t.Fatalf("partial 410 should stay inconclusive: %+v", o)
	}
}

func TestSearchRanksSuspectedSourceLastWithoutDisablingIt(t *testing.T) {
	e := newSearchTestEngine(t)
	flagged := addSearchSource(t, e.catalog, "A 疑似", "flagged.example", true)
	normal := addSearchSource(t, e.catalog, "Z 正常", "normal.example", true)
	if before := e.searchCandidates(t.Context()); len(before) != 2 || before[0].source.ID != flagged.ID {
		t.Fatalf("unexpected initial candidate order: %+v", before)
	}
	target, err := e.catalog.HealthTarget(flagged.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, offset := range []time.Duration{-50 * time.Hour, -25 * time.Hour, 0} {
		if _, err := e.catalog.RecordHealth(flagged.ID, target.Revision, now.Add(offset), catalog.HealthObservation{
			Outcome: catalog.HealthDeadEvidence,
		}); err != nil {
			t.Fatal(err)
		}
	}
	e.search.record(flagged.ID, true, false) // durable status wins over recent signals
	if ordered := e.search.order(e.searchCandidates(context.Background())); len(ordered) != 2 || ordered[1].source.ID != flagged.ID {
		t.Fatalf("unexpected dispatch ordering: %+v", ordered)
	}
	e.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/search":
			return searchHTML(200, searchRow("/still-readable", "共同书名", "共同作者", ""), req), nil
		case "/still-readable":
			return searchHTML(200, `<div id="chapters"><a href="/chapter">第一章</a></div>`, req), nil
		default:
			return nil, fmt.Errorf("unexpected URL: %s", req.URL)
		}
	})
	ctx := context.Background()
	result, err := e.SearchAll(ctx, "reader", "共同书名")
	if err != nil || result.Available != 2 || len(result.Results) != 1 || len(result.Results[0].Variants) != 2 {
		t.Fatalf("search result = %+v, err = %v", result, err)
	}
	variants := result.Results[0].Variants
	if variants[0].SourceID != normal.ID || variants[1].SourceID != flagged.ID {
		t.Fatalf("suspected mirror displaced normal source: %+v", variants)
	}
	ticket, err := e.openTicket("reader", variants[1].Ticket)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := e.openLocation(ctx, ticket.Title, ticket.Author, bookLocation{sourceID: ticket.Source, address: ticket.URL}); err != nil || b.SourceID != flagged.ID || len(b.Chapters) != 1 {
		t.Fatalf("suspected mirror became unreadable: %+v, %v", b, err)
	}
}
