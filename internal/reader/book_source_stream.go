package reader

import (
	"context"
	"time"
)

const bookSourceProbeWorkers = 8

type SourceProbeUpdate struct {
	SourceID string `json:"sourceId"`
	State    string `json:"state"`
	Chapters int    `json:"chapters,omitempty"`
	Partial  bool   `json:"partial,omitempty"`
}

type BookSourceUpdate struct {
	SourceID       string              `json:"sourceId"`
	SourceRevision int64               `json:"sourceRevision"`
	Sources        []SourceChoice      `json:"sources,omitempty"`
	Checks         []SourceProbeUpdate `json:"checks,omitempty"`
	Notice         string              `json:"notice,omitempty"`
	Complete       bool                `json:"complete"`
}

type bookSourceDiscovery struct {
	locations []bookLocation
	notice    string
}

// StreamBookSources emits the saved choices first and then updates only the
// rows whose catalog checks finished. Discovery is optional on the same stream.
// Discovered choices are written to the caller's own bookshelf before exposure.
func (e *Engine) StreamBookSources(ctx context.Context, s *Store, username, uid, id string, refresh bool, emit func(BookSourceUpdate) error) error {
	item, locations, err := s.bookLocations(ctx, username, id)
	if err != nil {
		return err
	}
	update := func(sources []SourceChoice, checks []SourceProbeUpdate, notice string, complete bool) error {
		return emit(BookSourceUpdate{item.SourceID, item.SourceRevision, sources, checks, notice, complete})
	}
	if err := update(e.bookSourceChoices(item, locations).Sources, nil, "", item.SourceID == ""); err != nil || item.SourceID == "" {
		return err
	}
	requestCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, 28*time.Second)
	defer cancel()

	type checked struct {
		location bookLocation
		update   SourceProbeUpdate
	}
	probes := make(chan bookLocation)
	defer close(probes)
	checkedRows := make(chan checked, bookSourceProbeWorkers)
	workersStarted := false
	startWorkers := func() {
		if workersStarted {
			return
		}
		workersStarted = true
		for range bookSourceProbeWorkers {
			go func() {
				for loc := range probes {
					probe, cancel := context.WithTimeout(backgroundSourceContext(ctx), 5*time.Second)
					book, err := e.openLocation(probe, item.Title, item.Author, loc)
					cancel()
					status := SourceProbeUpdate{SourceID: loc.sourceID, State: "unavailable"}
					if err == nil {
						status.State, status.Chapters, status.Partial = "ready", len(book.Chapters), book.tocPartial
					}
					select {
					case checkedRows <- checked{loc, status}:
					case <-ctx.Done():
						return
					}
				}
			}()
		}
	}
	known := make(map[string]bookLocation, len(locations))
	inFlight := make(map[string]int, len(locations))
	var pending []bookLocation
	for _, loc := range locations {
		known[loc.sourceID] = loc
		if loc.sourceID == item.SourceID || len(pending) >= MaxOnlineAlternatives {
			continue
		}
		if _, available := e.sourceChoice(loc.sourceID); available {
			pending = append(pending, loc)
			inFlight[loc.sourceID]++
		}
	}
	probeBudget := MaxOnlineAlternatives - len(pending)
	var discovery <-chan bookSourceDiscovery
	if refresh && SameBook(item.Title, item.Author, item.Title, item.Author) {
		results := make(chan bookSourceDiscovery)
		discovery = results
		go e.streamDiscoveredBookSources(ctx, uid, item, results)
	}
	var running int
	for len(pending) != 0 || running != 0 || discovery != nil {
		var next bookLocation
		var queue chan<- bookLocation
		if len(pending) != 0 {
			startWorkers()
			queue, next = probes, pending[0]
		}
		select {
		case queue <- next:
			pending = pending[1:]
			running++
		case row := <-checkedRows:
			running--
			inFlight[row.location.sourceID]--
			if known[row.location.sourceID] == row.location {
				if err := update(nil, []SourceProbeUpdate{row.update}, "", false); err != nil {
					return err
				}
			}
		case found, ok := <-discovery:
			if !ok {
				discovery = nil
				continue
			}
			var add []SourceChoice
			var reset []SourceProbeUpdate
			var save []bookLocation
			for _, loc := range found.locations {
				old, had := known[loc.sourceID]
				if loc.sourceID == item.SourceID || had && old == loc {
					continue
				}
				choice, available := e.sourceChoice(loc.sourceID)
				if !available {
					continue
				}
				if probeBudget == 0 && had && inFlight[loc.sourceID] > 0 {
					continue
				}
				known[loc.sourceID] = loc
				save = append(save, loc)
				if !had {
					add = append(add, choice)
				}
				if probeBudget > 0 {
					pending = append(pending, loc)
					inFlight[loc.sourceID]++
					probeBudget--
					if had {
						reset = append(reset, SourceProbeUpdate{SourceID: loc.sourceID, State: "pending"})
					}
				}
			}
			if len(save) != 0 {
				if err := s.saveBookLocations(ctx, username, id, save); err != nil {
					if requestCtx.Err() != nil {
						return requestCtx.Err()
					}
					return update(nil, nil, "暂时无法保存新找到的书源。", true)
				}
			}
			if len(add) != 0 || len(reset) != 0 || found.notice != "" {
				if err := update(add, reset, found.notice, false); err != nil {
					return err
				}
			}
		case <-ctx.Done():
			if err := requestCtx.Err(); err != nil {
				return err
			}
			return update(nil, nil, "部分书源未能及时响应。", true)
		}
	}
	return update(nil, nil, "", true)
}

func (e *Engine) streamDiscoveredBookSources(ctx context.Context, uid string, item ShelfItem, results chan<- bookSourceDiscovery) {
	defer close(results)
	keyword := []rune(item.Title)
	seen := make(map[bookLocation]bool)
	_, err := e.SearchAllUpdates(ctx, uid, string(keyword[:min(80, len(keyword))]), func(update SearchUpdate) error {
		var fresh []bookLocation
		for _, loc := range e.discoveredBookLocations(uid, item, update.Results) {
			if !seen[loc] {
				seen[loc] = true
				fresh = append(fresh, loc)
			}
		}
		if len(fresh) != 0 {
			select {
			case results <- bookSourceDiscovery{locations: fresh}:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	if err != nil && ctx.Err() == nil {
		select {
		case results <- bookSourceDiscovery{notice: "暂时无法查找更多书源，仍可使用已列出的来源。"}:
		case <-ctx.Done():
		}
	}
}
