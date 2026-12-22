package version

import "testing"

func TestCompareSemVer(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"0.5.0", "0.4.0", 1},
		{"v0.5.0", "0.4.9", 1},
		{"0.5.0", "0.5.0", 0},
		{"v0.5.0", "0.5.0", 0},
		{"0.4.0", "0.5.0", -1},
		{"0.5.0", "0.5.0-dev.abc1234", 1},
		{"0.5.0-dev.abc1234", "0.4.0", 1},
		{"0.5.0-dev.abc1234", "0.5.0", -1},
		{"0.5.0", "dev", 1},
		{"1.0.0", "0.99.99", 1},
	}
	for _, tc := range tests {
		if got := CompareSemVer(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemVer(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestIsNewer(t *testing.T) {
	if !IsNewer("v0.5.0", "0.4.0") {
		t.Fatal("expected v0.5.0 to be newer than 0.4.0")
	}
	if !IsNewer("0.5.0", "0.5.0-dev.1234567") {
		t.Fatal("expected 0.5.0 to be newer than 0.5.0-dev.1234567")
	}
	if IsNewer("0.5.0", "0.5.0") {
		t.Fatal("expected 0.5.0 not to be newer than 0.5.0")
	}
	if IsNewer("0.4.0", "0.5.0") {
		t.Fatal("expected 0.4.0 not to be newer than 0.5.0")
	}
}
