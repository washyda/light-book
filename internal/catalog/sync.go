package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

type Syncer struct {
	store    *Store
	client   *http.Client
	endpoint string
}

func NewSyncer(store *Store) *Syncer {
	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = dialer.DialContext
	transport.ResponseHeaderTimeout = 20 * time.Second
	transport.MaxResponseHeaderBytes = 32 << 10
	return &Syncer{
		store: store, endpoint: UpstreamURL,
		client: &http.Client{
			Timeout:       45 * time.Second,
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (s *Store) SyncState() SyncState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return SyncState{
		Repository: UpstreamRepo, URL: UpstreamURL, Running: s.running,
		LastSuccess: cloneTime(s.state.LastSuccess), History: append([]SyncRun{}, s.state.History...),
	}
}

func formatSyncError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "连接 GitHub 上游超时"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return "连接 GitHub 上游超时"
		}
		return "无法连接 GitHub 上游"
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return "连接 GitHub 上游超时"
		}
		return "无法连接 GitHub 上游"
	}
	return boundedReason(err.Error())
}

func (s *Syncer) Run(ctx context.Context) (SyncRun, error) {
	if err := ctx.Err(); err != nil {
		return SyncRun{}, err
	}
	st := s.store
	st.mu.Lock()
	if st.running {
		st.mu.Unlock()
		return SyncRun{}, ErrBusy
	}
	st.running = true
	etag := st.state.ETag
	st.mu.Unlock()
	acquired := true
	clearRunning := func() {
		if !acquired {
			return
		}
		st.mu.Lock()
		st.running = false
		st.mu.Unlock()
		acquired = false
	}
	defer clearRunning()

	entries, newTag, unchanged, err := s.fetch(ctx, etag)
	if ctx.Err() != nil {
		return SyncRun{}, ctx.Err()
	}

	st.writeMu.Lock()
	defer st.writeMu.Unlock()
	prev, upstream, local, _, health := st.readWriteBase()
	next := prev
	nextUpstream := upstream
	run := SyncRun{At: time.Now().UTC().Round(0), Count: len(next.Upstream)}
	switch {
	case err != nil:
		run.Status, run.Error = "failed", formatSyncError(err)
	case unchanged:
		run.Status, next.LastSuccess = "unchanged", &run.At
	default:
		for id, item := range entries {
			if prior, ok := next.Upstream[id]; !ok {
				run.Added++
			} else if !bytes.Equal(prior, item.raw) {
				run.Updated++
			}
		}
		for id := range next.Upstream {
			if _, ok := entries[id]; !ok {
				run.Removed++
			}
		}
		run.Count, run.Status = len(entries), "success"
		next.ETag, next.LastSuccess = newTag, &run.At
		if run.Added+run.Updated+run.Removed == 0 {
			run.Status = "unchanged"
		} else {
			rawUpstream := make(map[string]json.RawMessage, len(entries))
			for id, item := range entries {
				rawUpstream[id] = item.raw
			}
			next.Upstream = rawUpstream
			nextUpstream = entries
		}
	}

	prior := next.History
	if len(prior) >= 20 {
		prior = prior[:19]
	}
	next.History = append([]SyncRun{run}, prior...)
	if err != nil || run.Status == "unchanged" {
		if saveErr := st.writeSnapshot(ctx, prev, next, nil); saveErr != nil {
			if ctx.Err() != nil {
				return SyncRun{}, ctx.Err()
			}
			return SyncRun{}, errors.Join(err, fmt.Errorf("无法保存同步记录: %w", saveErr))
		}
		st.mu.Lock()
		st.state = next
		st.running = false
		acquired = false
		st.mu.Unlock()
	} else {
		if _, saveErr := st.commitLocked(ctx, prev, next, nextUpstream, local, health); saveErr != nil {
			if ctx.Err() != nil {
				return SyncRun{}, ctx.Err()
			}
			return SyncRun{}, fmt.Errorf("无法保存同步结果: %w", saveErr)
		}
		clearRunning()
	}
	return run, err
}

func (s *Syncer) fetch(ctx context.Context, etag string) (data map[string]entry, newTag string, unchanged bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoint, nil)
	if err != nil {
		return nil, "", false, err
	}
	req.Header.Set("Accept", "application/json, text/plain")
	req.Header.Set("User-Agent", "LightBook/1.0")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, "", false, fmt.Errorf("无法连接 GitHub 上游: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && etag != "" {
		return nil, etag, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", false, fmt.Errorf("GitHub 上游返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxImportBytes+1))
	if err != nil {
		return nil, "", false, fmt.Errorf("无法读取上游书源: %w", err)
	}
	if len(raw) > MaxImportBytes {
		return nil, "", false, errors.New("上游文件超过 32 MiB")
	}
	data, err = parseEntryList(raw, "upstream")
	if err != nil {
		return nil, "", false, fmt.Errorf("上游数据格式无效: %w", err)
	}
	if len(data) == 0 {
		return nil, "", false, errors.New("上游书源列表为空，已保留现有数据")
	}
	return data, resp.Header.Get("ETag"), false, nil
}
