package xray

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSampling(t *testing.T) {
	var data measurements
	now := time.Date(2026, 12, 14, 23, 57, 0, 0, time.UTC)
	data.sample(now, "a", Volume{200, 500}, 15)
	data.sample(now.Add(time.Minute), "a", Volume{320, 560}, 15)
	if data.Month != 180 || data.Rate != (Volume{2, 1}) {
		t.Fatal(data)
	}
	data.sample(now.Add(3*time.Minute), "b", Volume{500, 120}, 15)
	if data.Previous != 180 || data.Month != 620 || data.Rate != (Volume{}) {
		t.Fatal(data)
	}
	data.sample(now.Add(4*time.Minute), "b", Volume{1, 10}, 15)
	if data.Month != 631 {
		t.Fatal(data)
	}
}
func TestAccountingOptIn(t *testing.T) {
	m := lab(t)
	s := setting(t)
	if strings.Contains(string(m.unitData(snapshot{Settings: s})), "IPAccounting") {
		t.Fatal("unexpected change to existing service")
	}
	s.Accounting = true
	info := operation(t, m, Request{Action: "install", Settings: s}, "success")
	if !info.SupportsTraffic || !strings.Contains(string(m.unitData(snapshot{Settings: s})), "IPAccounting=yes") {
		t.Fatal(info)
	}
	prev := m.run
	m.run = func(ctx context.Context, cmd string, args ...string) (string, error) {
		if len(args) > 1 && strings.Contains(args[1], "IPIngressBytes") {
			return "ActiveState=active\nFragmentPath=" + m.unit + "\nIPIngressBytes=12\nIPEgressBytes=8\nInvocationID=id", nil
		}
		return prev(ctx, cmd, args...)
	}
	m.sampleTraffic(t.Context(), time.Now())
	out, e := m.Execute(t.Context(), Request{Action: "info"})
	if e != nil || out.Info.Traffic == nil || out.Info.Traffic.At == 0 {
		t.Fatal(out.Info, e)
	}
}
