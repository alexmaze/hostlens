package collector

import (
	"testing"
	"time"
)

func TestParseDiskStatsWithSysBlock(t *testing.T) {
	sample := `   7       0 loop0 21 0 48 0 0 0 0 0 0 0 0 0 0 0 0 0 0
 253       0 vda 100 0 2000 0 50 0 4000 0 0 0 0 0 0 0 0 0 0
 253       1 vda1 10 0 200 0 5 0 400 0 0 0 0 0 0 0 0 0 0
 253       2 vda2 90 0 1800 0 45 0 3600 0 0 0 0 0 0 0 0 0 0
 259       0 nvme0n1 10 0 1000 0 20 0 500 0 0 0 0 0 0 0 0 0 0
 259       1 nvme0n1p1 10 0 1000 0 20 0 500 0 0 0 0 0 0 0 0 0 0
  11       0 sr0 41 0 324 10 0 0 0 0 0 13 10 0 0 0 0 0 0
 252       0 dm-0 90 0 1800 0 45 0 3600 0 0 0 0 0 0 0 0 0 0
`
	whole := map[string]bool{
		"loop0":   true,
		"vda":     true,
		"nvme0n1": true,
		"sr0":     true,
		"dm-0":    true,
	}
	r, w, ok := parseDiskStats(sample, whole)
	if !ok {
		t.Fatalf("expected ok=true")
	}
	wantR := uint64(3000) * 512
	wantW := uint64(4500) * 512
	if r != wantR || w != wantW {
		t.Fatalf("got read=%d write=%d, want read=%d write=%d", r, w, wantR, wantW)
	}
}

func TestParseDiskStatsFallbackWithoutSysBlock(t *testing.T) {
	sample := ` 253       0 vda 100 0 100 0 50 0 200 0 0 0 0
 253       1 vda1 10 0 100 0 5 0 200 0 0 0 0
 259       0 nvme0n1 10 0 300 0 20 0 400 0 0 0 0
 259       1 nvme0n1p1 10 0 300 0 20 0 400 0 0 0 0
`
	r, w, ok := parseDiskStats(sample, nil)
	if !ok {
		t.Fatalf("expected ok=true")
	}
	wantR := uint64(400) * 512
	wantW := uint64(600) * 512
	if r != wantR || w != wantW {
		t.Fatalf("got read=%d write=%d, want read=%d write=%d", r, w, wantR, wantW)
	}
}

func TestParseNetDev(t *testing.T) {
	sample := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 990379276  802776    0    0    0     0          0         0 990379276  802776    0    0    0     0       0          0
  ens5: 1000000 1000    0    0    0     0          0         0 2000000 1000    0    0    0     0       0          0
  eth0:500000 500 0 0 0 0 0 0 750000 500 0 0 0 0 0 0
docker0:  828037   14020    0    0    0     0          0         0 160227237   24491    0   13    0     0       0          0
br-28ad5df1f9a5: 5309453641 2888441 0 0 0 0 0 0 1942134509 2600421 0 1 0 0 0 0
vethd84a015: 108479532 438844 0 0 0 0 0 0 310222559 379861 0 0 0 0 0 0
tailscale0: 86 1 0 0 0 0 0 0 3120 65 0 0 0 0 0 0
`
	rx, tx, ok := parseNetDev(sample)
	if !ok {
		t.Fatalf("expected ok=true")
	}
	if rx != 1500000 || tx != 2750000 {
		t.Fatalf("got rx=%d tx=%d, want rx=1500000 tx=2750000", rx, tx)
	}
}

func TestComputeDiskAndNetRates(t *testing.T) {
	hc := &HostCollector{}
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	// First sample primes baseline and returns nil.
	if got := hc.computeDiskIORate(1000, 2000, t0); got != nil {
		t.Fatalf("expected nil on first disk sample, got %+v", got)
	}
	if got := hc.computeNetIORate(5000, 6000, t0); got != nil {
		t.Fatalf("expected nil on first net sample, got %+v", got)
	}

	// Too-short interval returns nil without overwriting baseline.
	if got := hc.computeDiskIORate(1500, 2500, t0.Add(20*time.Millisecond)); got != nil {
		t.Fatalf("expected nil on short disk interval, got %+v", got)
	}
	if got := hc.computeNetIORate(5500, 6500, t0.Add(20*time.Millisecond)); got != nil {
		t.Fatalf("expected nil on short net interval, got %+v", got)
	}

	// Normal 5s interval.
	t1 := t0.Add(5 * time.Second)
	d := hc.computeDiskIORate(11000, 22000, t1)
	if d == nil || d.ReadBytesPerSec != 2000 || d.WriteBytesPerSec != 4000 {
		t.Fatalf("unexpected disk rate: %+v", d)
	}
	n := hc.computeNetIORate(15000, 31000, t1)
	if n == nil || n.RxBytesPerSec != 2000 || n.TxBytesPerSec != 5000 {
		t.Fatalf("unexpected net rate: %+v", n)
	}

	// Counter decrease (e.g., interface removed) clamps to 0 without underflow.
	t2 := t1.Add(5 * time.Second)
	d2 := hc.computeDiskIORate(500, 500, t2)
	if d2 == nil || d2.ReadBytesPerSec != 0 || d2.WriteBytesPerSec != 0 {
		t.Fatalf("expected zero on counter decrease, got %+v", d2)
	}
	n2 := hc.computeNetIORate(100, 100, t2)
	if n2 == nil || n2.RxBytesPerSec != 0 || n2.TxBytesPerSec != 0 {
		t.Fatalf("expected zero on counter decrease, got %+v", n2)
	}
}
