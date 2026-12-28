package subhub

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Quota struct {
	Used   *uint64 `json:"used,omitempty"`
	Total  uint64  `json:"total,omitempty"`
	Expire uint64  `json:"expire,omitempty"`
}

func quota(raw string) Quota {
	var q Quota
	fields := map[string]uint64{}
	for _, part := range strings.Split(raw, ";") {
		k, v, ok := strings.Cut(part, "=")
		n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 53)
		if ok && err == nil {
			fields[strings.ToLower(strings.TrimSpace(k))] = n
		}
	}
	q.Total = fields["total"]
	if ts := fields["expire"]; ts < 253402300800 {
		q.Expire = ts
	}
	up, a := fields["upload"]
	down, b := fields["download"]
	if a || b {
		used := up + down
		q.Used = &used
	}
	return q
}

type Update struct {
	At       int64    `json:"at"`
	Duration int64    `json:"duration"`
	Error    string   `json:"error,omitempty"`
	Added    []string `json:"added,omitempty"`
	Removed  []string `json:"removed,omitempty"`
}

func changes(before, after []proxy) []string {
	counts := map[string]int{}
	for _, p := range before {
		counts[field(p, "name")]++
	}
	var diff []string
	for _, p := range after {
		name := field(p, "name")
		if counts[name] == 0 {
			diff = append(diff, name)
		} else {
			counts[name]--
		}
	}
	return diff
}
func (src *source) logUpdate(start time.Time, nodes []proxy, err error) {
	u := Update{At: time.Now().Unix(), Duration: time.Since(start).Milliseconds()}
	if err != nil {
		u.Error = err.Error()
	} else {
		u.Added = changes(src.Nodes, nodes)
		u.Removed = changes(nodes, src.Nodes)
	}
	src.History = append([]Update{u}, src.History[:min(9, len(src.History))]...)
}
func (s *Service) RunUpdates(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			s.mu.RLock()
			sources := s.data.Sources
			s.mu.RUnlock()
			for _, src := range sources {
				if src.due(now) {
					_ = s.refresh(ctx, src.ID, true)
				}
			}
		}
	}
}
func (src source) due(now time.Time) bool {
	if !src.Enabled || !src.Remote || !slices.Contains([]int{1, 6, 12, 24, 48, 168}, src.Hours) {
		return false
	}
	last := src.Updated
	if len(src.History) > 0 {
		last = max(last, src.History[0].At)
	}
	return now.Unix()-last >= int64(src.Hours)*3600
}
