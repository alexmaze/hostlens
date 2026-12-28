package xray

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"
)

// These are systemd unit counters. Both legs of a forwarded connection count.
type Volume struct {
	In  uint64 `json:"in"`
	Out uint64 `json:"out"`
}
type Traffic struct {
	At          int64             `json:"at"`
	Days        map[string]Volume `json:"days"`
	Rate        Volume            `json:"rate"`
	Today       string            `json:"today"`
	Month       uint64            `json:"month"`
	Previous    uint64            `json:"previous"`
	Connections *int              `json:"connections,omitempty"`
}
type measurements struct {
	Instance   string
	Invocation string
	Last       Volume
	Traffic
}

func (m *measurements) sample(now time.Time, invocation string, v Volume, reset int) {
	if reset < 1 || reset > 28 {
		reset = 1
	}
	if m.Days == nil {
		m.Days = map[string]Volume{}
	}
	m.Today = now.Format(time.DateOnly)
	elapsed := now.Unix() - m.At
	delta := v
	m.Rate = Volume{}
	if m.Invocation == invocation && v.In >= m.Last.In && v.Out >= m.Last.Out {
		delta = Volume{v.In - m.Last.In, v.Out - m.Last.Out}
		if elapsed > 0 {
			m.Rate = Volume{delta.In / uint64(elapsed), delta.Out / uint64(elapsed)}
		}
	}
	// Start from the first observation, without assigning earlier traffic to today.
	if m.At == 0 {
		delta = Volume{}
	}
	m.Last = v
	m.Invocation = invocation
	m.At = now.Unix()
	day := m.Days[m.Today]
	day.In += delta.In
	day.Out += delta.Out
	m.Days[m.Today] = day
	current := time.Date(now.Year(), now.Month(), reset, 0, 0, 0, 0, now.Location())
	if current.After(now) {
		current = current.AddDate(0, -1, 0)
	}
	previous := current.AddDate(0, -1, 0).Format(time.DateOnly)
	start := current.Format(time.DateOnly)
	cutoff := now.AddDate(0, 0, -92).Format(time.DateOnly)
	m.Month = 0
	m.Previous = 0
	for k, d := range m.Days {
		switch {
		case k >= start:
			m.Month += d.In + d.Out
		case k >= previous:
			m.Previous += d.In + d.Out
		case k < cutoff:
			delete(m.Days, k)
		}
	}
}

func (m *Manager) readTraffic(id string) measurements {
	var data measurements
	b, e := os.ReadFile(m.dir + "/traffic.json")
	if e != nil || json.Unmarshal(b, &data) != nil || data.Instance != id {
		return measurements{Instance: id}
	}
	return data
}

func (m *Manager) TrackTraffic(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			m.sampleTraffic(ctx, now)
		}
	}
}
func (m *Manager) sampleTraffic(ctx context.Context, now time.Time) {
	if !m.mu.TryLock() {
		return
	}
	defer m.mu.Unlock()
	if m.busy {
		return
	}
	r, e := m.load()
	if e != nil || r.Pending != nil || r.Current == nil || !r.Current.Current.Settings.Accounting || !same(m.unit, m.unitData(r.Current.Current)) {
		return
	}
	settings := r.Current.Current.Settings
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, e := m.run(ctx, "systemctl", "show", "--property=IPIngressBytes,IPEgressBytes,InvocationID,ActiveState,FragmentPath,DropInPaths", "xray.service")
	if e != nil {
		return
	}
	fields := map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		k, v, _ := strings.Cut(line, "=")
		fields[k] = v
	}
	in, e1 := strconv.ParseUint(fields["IPIngressBytes"], 10, 63)
	sent, e2 := strconv.ParseUint(fields["IPEgressBytes"], 10, 63)
	if fields["ActiveState"] != "active" || fields["FragmentPath"] != m.unit || fields["DropInPaths"] != "" || e1 != nil || e2 != nil || fields["InvocationID"] == "" {
		return
	}
	data := m.readTraffic(r.Current.ID)
	data.sample(now, fields["InvocationID"], Volume{in, sent}, settings.ResetDay)
	data.Connections = nil
	if lines, e := m.run(ctx, "ss", "-Htn", "state", "established", "sport", "=", ":"+strconv.Itoa(settings.Port)); e == nil {
		count := 0
		if lines != "" {
			count = strings.Count(lines, "\n") + 1
		}
		data.Connections = &count
	}
	b, _ := json.Marshal(data)
	_ = atomicWrite(m.dir+"/traffic.json", b, 0600)
}
