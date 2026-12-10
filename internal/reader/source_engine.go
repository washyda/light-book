package reader

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"light-book/internal/catalog"
)

var ErrUnsupported = errors.New("此书源需要 LightBook 暂不支持的 Legado 规则")
var ErrFetch = errors.New("书源暂时不可用")
var ErrNetworkBusy = errors.New("书源请求过多，请稍后重试")

type Engine struct {
	catalog      *catalog.Store
	client       *http.Client
	key          [32]byte
	slots        chan struct{}
	background   chan struct{}
	parser       chan struct{}
	parserSearch chan struct{}
	domains      sourceDomainLimiter
	search       *aggregateState
	covers       *coverState
	catalogCache catalogCache
}

func NewEngine(c *catalog.Store) *Engine {
	e := &Engine{
		catalog: c, slots: make(chan struct{}, sourceJobLimit), background: make(chan struct{}, sourceBackgroundLimit),
		parser: make(chan struct{}, 4), parserSearch: make(chan struct{}, 3),
		search: newAggregateState(), covers: newCoverState(),
	}
	if _, err := rand.Read(e.key[:]); err != nil {
		panic(err)
	}
	e.client = &http.Client{
		Transport: &http.Transport{
			DialContext:            dialPublic,
			DisableCompression:     true,
			ForceAttemptHTTP2:      true,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:    5 * time.Second,
			ResponseHeaderTimeout:  8 * time.Second,
			IdleConnTimeout:        30 * time.Second,
			MaxIdleConns:           sourceJobLimit,
			MaxIdleConnsPerHost:    sourceDomainLimit,
			MaxConnsPerHost:        sourceDomainLimit,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: checkSourceRedirect,
		Timeout:       12 * time.Second,
	}
	return e
}

func compatible(source catalog.Source, raw json.RawMessage) (rules, bool) {
	var r rules
	if !source.Enabled || json.Unmarshal(raw, &r) != nil || r.SourceType != 0 ||
		!keyTemplate.MatchString(r.SearchURL) || r.Search.List == "" || r.Search.Name == "" || r.Search.URL == "" ||
		r.Toc.List == "" || r.Toc.Name == "" || r.Toc.URL == "" || r.Content.Text == "" {
		return r, false
	}
	origin, _ := url.Parse(source.URL)
	if _, err := sourceSearchTemplate(r, origin); err != nil {
		return r, false
	}
	for _, rule := range []string{r.Search.List, r.Search.Name, r.Search.URL, r.Info.Toc, r.Toc.List, r.Toc.Name, r.Toc.URL, r.Toc.Next, r.Content.Text, r.Content.Next} {
		if rule != "" && unsupported.MatchString(strings.SplitN(rule, "##", 2)[0]) {
			return r, false
		}
	}
	return r, true
}

func (e *Engine) Sources(ctx context.Context) []catalog.Source {
	candidates := e.searchCandidates(ctx)
	out := make([]catalog.Source, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.source)
	}
	return out
}

func (e *Engine) load(id string) (rules, *url.URL, error) {
	item, raw, err := e.catalog.Get(id)
	if err != nil {
		return rules{}, nil, ErrNotFound
	}
	r, ok := compatible(item, raw)
	if !ok {
		return rules{}, nil, ErrUnsupported
	}
	base, err := url.Parse(item.URL)
	if err != nil {
		return rules{}, nil, ErrUnsupported
	}
	return r, base, nil
}
