package catalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const UpstreamURL = "https://raw.githubusercontent.com/luanmuc/legado-book-sources/main/books.json"
const UpstreamRepo = "https://github.com/luanmuc/legado-book-sources"
const MaxImportBytes = 32 << 20
const MaxSourceBytes = 2 << 20

var (
	ErrNotFound = errors.New("书源不存在")
	ErrConflict = errors.New("相同 URL 的书源已存在")
	ErrBusy     = errors.New("正在同步，请稍后再试")
)

type InvalidError struct{ Message string }

func (e *InvalidError) Error() string          { return e.Message }
func invalid(format string, args ...any) error { return &InvalidError{fmt.Sprintf(format, args...)} }

type Source struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	Groups  []string `json:"groups"`
	Enabled bool     `json:"enabled"`
	Origin  string   `json:"origin"`
}

type entry struct {
	Source
	raw            json.RawMessage
	search         string
	healthRevision string
}

type fields struct {
	Name    string `json:"bookSourceName"`
	URL     string `json:"bookSourceUrl"`
	Group   string `json:"bookSourceGroup"`
	Enabled *bool  `json:"enabled"`
}

func parse(raw json.RawMessage) (entry, error) {
	return parseWithLimit(raw, true)
}

func parseWithLimit(raw json.RawMessage, enforceLimit bool) (entry, error) {
	if enforceLimit && len(raw) > MaxSourceBytes {
		return entry{}, invalid("单个书源不能超过 2 MiB")
	}
	var f fields
	if err := json.Unmarshal(raw, &f); err != nil {
		return entry{}, invalid("书源必须是 Legado JSON 对象，名称、URL、分组为字符串，启用状态为布尔值")
	}
	name, address := strings.TrimSpace(f.Name), strings.TrimSpace(f.URL)
	if name == "" || address == "" {
		return entry{}, invalid("书源必须包含 bookSourceName 和 bookSourceUrl")
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || !validURLPort(u) {
		return entry{}, invalid("bookSourceUrl 必须是有效的 HTTP(S) URL")
	}
	if f.URL != address {
		return entry{}, invalid("bookSourceUrl 不能包含首尾空白")
	}

	groups := []string{}
	seen := make(map[string]bool)
	for _, group := range strings.FieldsFunc(f.Group, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；'
	}) {
		if g := strings.TrimSpace(group); g != "" && !seen[g] {
			seen[g] = true
			groups = append(groups, g)
		}
	}

	sum := sha256.Sum256([]byte(address))
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return entry{}, invalid("无效的书源 JSON")
	}
	source := Source{ID: hex.EncodeToString(sum[:]), Name: name, URL: address, Groups: groups, Enabled: f.Enabled == nil || *f.Enabled}
	search := strings.ToLower(strings.Join(append([]string{name, address}, groups...), "\n"))
	return entry{Source: source, raw: compact.Bytes(), search: search, healthRevision: sourceHealthRevision(compact.Bytes())}, nil
}

func validURLPort(u *url.URL) bool {
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	port := u.Port()
	if port == "" {
		return true
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func parseEntryList(raw []byte, origin string) (map[string]entry, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil || list == nil {
		return nil, invalid("导入内容必须是 Legado 书源 JSON 数组")
	}
	out := make(map[string]entry, len(list))
	for i, item := range list {
		e, err := parse(item)
		if err != nil {
			return nil, invalid("第 %d 条书源无效：%v", i+1, err)
		}
		if _, exists := out[e.ID]; exists {
			return nil, invalid("第 %d 条书源的 URL 重复", i+1)
		}
		e.Origin = origin
		out[e.ID] = e
	}
	return out, nil
}

func parseStoredLayer(data map[string]json.RawMessage, origin string) (map[string]entry, error) {
	parsed := make(map[string]entry, len(data))
	for id, raw := range data {
		e, err := parseWithLimit(raw, false)
		if err != nil || e.ID != id {
			return nil, fmt.Errorf("书源数据库记录无效 (%s)", id)
		}
		e.Origin = origin
		parsed[id] = e
	}
	return parsed, nil
}

type SyncRun struct {
	At      time.Time `json:"at"`
	Status  string    `json:"status"`
	Added   int       `json:"added"`
	Updated int       `json:"updated"`
	Removed int       `json:"removed"`
	Count   int       `json:"count"`
	Error   string    `json:"error,omitempty"`
}

type SyncState struct {
	Repository  string     `json:"repository"`
	URL         string     `json:"url"`
	Running     bool       `json:"running"`
	LastSuccess *time.Time `json:"lastSuccess"`
	History     []SyncRun  `json:"history"`
}

type snapshot struct {
	Upstream    map[string]json.RawMessage
	Local       map[string]json.RawMessage
	Hidden      map[string]bool
	ETag        string
	LastSuccess *time.Time
	History     []SyncRun
}

type Group struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type Stats struct {
	Total    int     `json:"total"`
	Enabled  int     `json:"enabled"`
	Disabled int     `json:"disabled"`
	Groups   []Group `json:"groups"`
}

type Store struct {
	writeMu        sync.Mutex // Always acquire before mu; serializes SQLite writes.
	mu             sync.RWMutex
	db             *sql.DB
	state          snapshot
	upstream       map[string]entry
	local          map[string]entry
	byID           map[string]entry
	sorted         []entry
	stats          Stats
	running        bool
	health         map[string]storedHealth
	searchRevision uint64
}

type index struct {
	byID   map[string]entry
	sorted []entry
	stats  Stats
}

func buildIndexFromEntries(next snapshot, upstreamParsed, localParsed map[string]entry) index {
	idx := index{byID: make(map[string]entry, len(next.Upstream)+len(next.Local))}
	for id := range next.Upstream {
		if next.Hidden[id] {
			continue
		}
		if _, overridden := next.Local[id]; overridden {
			continue
		}
		if e, ok := upstreamParsed[id]; ok {
			e.Origin = "upstream"
			idx.byID[id] = e
		}
	}
	for id := range next.Local {
		if next.Hidden[id] {
			continue
		}
		if e, ok := localParsed[id]; ok {
			e.Origin = "local"
			idx.byID[id] = e
		}
	}
	groups := map[string]int{}
	idx.sorted = make([]entry, 0, len(idx.byID))
	idx.stats = Stats{Total: len(idx.byID), Groups: []Group{}}
	for _, source := range idx.byID {
		idx.sorted = append(idx.sorted, source)
		if source.Enabled {
			idx.stats.Enabled++
		} else {
			idx.stats.Disabled++
		}
		for _, name := range source.Groups {
			groups[name]++
		}
	}
	sort.Slice(idx.sorted, func(i, j int) bool {
		a, b := idx.sorted[i], idx.sorted[j]
		if a.Origin != b.Origin {
			return a.Origin == "local"
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.URL < b.URL
	})
	for name, count := range groups {
		idx.stats.Groups = append(idx.stats.Groups, Group{Name: name, Count: count})
	}
	sort.Slice(idx.stats.Groups, func(i, j int) bool {
		a, b := idx.stats.Groups[i], idx.stats.Groups[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Name < b.Name
	})
	return idx
}

func (s *Store) readWriteBase() (snapshot, map[string]entry, map[string]entry, map[string]entry, map[string]storedHealth) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state, s.upstream, s.local, s.byID, s.health
}

func staleHealthIDs(health map[string]storedHealth, current map[string]entry) []string {
	var stale []string
	for id, record := range health {
		if e, ok := current[id]; !ok || e.healthRevision != record.Revision {
			stale = append(stale, id)
		}
	}
	return stale
}

// commitLocked persists next and swaps the in-memory index.
// Callers must hold s.writeMu and must not hold s.mu.
func (s *Store) commitLocked(ctx context.Context, prev, next snapshot, nextUpstream, nextLocal map[string]entry, health map[string]storedHealth) (index, error) {
	idx := buildIndexFromEntries(next, nextUpstream, nextLocal)
	stale := staleHealthIDs(health, idx.byID)
	if err := s.writeSnapshot(ctx, prev, next, stale); err != nil {
		return index{}, err
	}
	s.mu.Lock()
	for _, id := range stale {
		delete(s.health, id)
	}
	s.state, s.upstream, s.local = next, nextUpstream, nextLocal
	s.byID, s.sorted, s.stats = idx.byID, idx.sorted, idx.stats
	s.searchRevision++
	s.mu.Unlock()
	return idx, nil
}

type Filter struct {
	Query, Group, Origin string
	Enabled              *bool
}

func (f Filter) matches(e entry, query string) bool {
	if query != "" && !strings.Contains(e.search, query) {
		return false
	}
	if f.Origin != "" && e.Origin != f.Origin {
		return false
	}
	if f.Enabled != nil && e.Enabled != *f.Enabled {
		return false
	}
	if f.Group != "" {
		for _, g := range e.Groups {
			if g == f.Group {
				return true
			}
		}
		return false
	}
	return true
}

type Page struct {
	Items    []Source `json:"items"`
	Total    int      `json:"total"`
	Page     int      `json:"page"`
	PageSize int      `json:"pageSize"`
}

func cloneSource(src Source) Source {
	// Preserve a non-nil empty slice so JSON output matches [] consistently.
	src.Groups = append([]string{}, src.Groups...)
	return src
}

func pageBounds(page, size, totalEntries int) (normPage, normSize, start int, inRange bool) {
	if page < 1 {
		page = 1
	}
	if size <= 0 {
		return page, 0, 0, false
	}
	if page-1 > totalEntries/size {
		return page, size, 0, false
	}
	return page, size, (page - 1) * size, true
}

func (s *Store) List(f Filter, page, size int) Page {
	query := strings.ToLower(strings.TrimSpace(f.Query))
	s.mu.RLock()
	defer s.mu.RUnlock()
	page, size, start, inRange := pageBounds(page, size, len(s.sorted))
	result := Page{Items: []Source{}, Page: page, PageSize: size}
	for _, e := range s.sorted {
		if !f.matches(e, query) {
			continue
		}
		if inRange && result.Total >= start && len(result.Items) < size {
			result.Items = append(result.Items, cloneSource(e.Source))
		}
		result.Total++
	}
	return result
}

func (s *Store) Get(id string) (Source, json.RawMessage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.byID[id]
	if !ok {
		return Source{}, nil, ErrNotFound
	}
	return cloneSource(e.Source), bytes.Clone(e.raw), nil
}

// SearchSource contains the immutable catalog data needed to prepare a search.
type SearchSource struct {
	Source
	Raw       json.RawMessage
	Suspected bool
}

// SearchSources returns one consistent snapshot when the reader's copy is
// stale. Revision zero requests the initial snapshot, including an empty one.
func (s *Store) SearchSources(revision uint64) ([]SearchSource, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if revision == s.searchRevision {
		return nil, revision
	}
	out := make([]SearchSource, 0, s.stats.Enabled)
	for _, e := range s.sorted {
		if e.Enabled {
			out = append(out, SearchSource{Source: cloneSource(e.Source), Raw: e.raw, Suspected: s.healthState(e) == HealthSuspected})
		}
	}
	return out, s.searchRevision
}

func (s *Store) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	stats := s.stats
	stats.Groups = append([]Group{}, stats.Groups...)
	return stats
}

func (s *Store) Export(f Filter) []json.RawMessage {
	query := strings.ToLower(strings.TrimSpace(f.Query))
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]json.RawMessage, 0, len(s.sorted))
	for _, e := range s.sorted {
		if f.matches(e, query) {
			out = append(out, bytes.Clone(e.raw))
		}
	}
	return out
}

func (s *Store) Save(id string, raw json.RawMessage) (Source, error) {
	return s.SaveContext(context.Background(), id, raw)
}

func (s *Store) SaveContext(ctx context.Context, id string, raw json.RawMessage) (Source, error) {
	if err := ctx.Err(); err != nil {
		return Source{}, err
	}
	e, err := parse(raw)
	if err != nil {
		return Source{}, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.saveLocked(ctx, id, e)
}

func (s *Store) saveLocked(ctx context.Context, id string, e entry) (Source, error) {
	prev, upstream, local, byID, health := s.readWriteBase()
	if id != "" {
		if _, exists := byID[id]; !exists {
			return Source{}, ErrNotFound
		}
	}
	if _, exists := byID[e.ID]; exists && e.ID != id {
		return Source{}, ErrConflict
	}
	next := prev
	next.Local = clone(prev.Local)
	next.Hidden = clone(prev.Hidden)
	nextLocal := clone(local)
	if id != "" && id != e.ID {
		delete(next.Local, id)
		delete(nextLocal, id)
		if _, inUpstream := next.Upstream[id]; inUpstream {
			next.Hidden[id] = true
		} else {
			delete(next.Hidden, id)
		}
	}
	e.Origin = "local"
	next.Local[e.ID] = e.raw
	nextLocal[e.ID] = e
	delete(next.Hidden, e.ID)
	idx, err := s.commitLocked(ctx, prev, next, upstream, nextLocal, health)
	if err != nil {
		return Source{}, err
	}
	return cloneSource(idx.byID[e.ID].Source), nil
}

func (s *Store) SetEnabled(id string, enabled bool) (Source, error) {
	return s.SetEnabledContext(context.Background(), id, enabled)
}

func (s *Store) SetEnabledContext(ctx context.Context, id string, enabled bool) (Source, error) {
	if err := ctx.Err(); err != nil {
		return Source{}, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	e, exists := s.byID[id]
	s.mu.RUnlock()
	if !exists {
		return Source{}, ErrNotFound
	}
	if e.Enabled == enabled {
		return cloneSource(e.Source), nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(e.raw, &obj); err != nil {
		return Source{}, err
	}
	for k := range obj {
		if strings.EqualFold(k, "enabled") {
			delete(obj, k)
		}
	}
	if enabled {
		obj["enabled"] = json.RawMessage("true")
	} else {
		obj["enabled"] = json.RawMessage("false")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return Source{}, err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	updated, err := parseWithLimit(raw, false)
	if err != nil {
		return Source{}, err
	}
	return s.saveLocked(ctx, id, updated)
}

func (s *Store) Delete(id string) error {
	return s.DeleteContext(context.Background(), id)
}

func (s *Store) DeleteContext(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	prev, upstream, local, byID, health := s.readWriteBase()
	if _, exists := byID[id]; !exists {
		return ErrNotFound
	}
	next := prev
	next.Local = clone(prev.Local)
	next.Hidden = clone(prev.Hidden)
	nextLocal := clone(local)
	delete(next.Local, id)
	delete(nextLocal, id)
	if _, inUpstream := next.Upstream[id]; inUpstream {
		next.Hidden[id] = true
	} else {
		delete(next.Hidden, id)
	}
	_, err := s.commitLocked(ctx, prev, next, upstream, nextLocal, health)
	return err
}

type ImportResult struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

func (s *Store) Import(raw []byte, overwrite bool) (ImportResult, error) {
	return s.ImportContext(context.Background(), raw, overwrite)
}

func (s *Store) ImportContext(ctx context.Context, raw []byte, overwrite bool) (ImportResult, error) {
	if err := ctx.Err(); err != nil {
		return ImportResult{}, err
	}
	items, err := parseEntryList(raw, "local")
	if err != nil {
		return ImportResult{}, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	prev, upstream, local, byID, health := s.readWriteBase()
	next := prev
	next.Local, next.Hidden = clone(prev.Local), clone(prev.Hidden)
	nextLocal := clone(local)
	var result ImportResult
	for id, item := range items {
		if e, exists := byID[id]; exists {
			if !overwrite || bytes.Equal(e.raw, item.raw) {
				result.Skipped++
				continue
			}
			result.Updated++
		} else {
			result.Added++
		}
		next.Local[id] = item.raw
		nextLocal[id] = item
		delete(next.Hidden, id)
	}
	if result.Added+result.Updated == 0 {
		return result, nil
	}
	if _, err := s.commitLocked(ctx, prev, next, upstream, nextLocal, health); err != nil {
		return ImportResult{}, err
	}
	return result, nil
}

func clone[V any](src map[string]V) map[string]V {
	out := make(map[string]V, len(src))
	for key, val := range src {
		out[key] = val
	}
	return out
}
