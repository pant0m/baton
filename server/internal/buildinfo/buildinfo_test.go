package buildinfo_test

import (
	"testing"

	"baton/server/internal/buildinfo"
)

func TestCompareVersionsAndIsNewer(t *testing.T) {
	cases := []struct {
		candidate string
		current   string
		wantCmp   int
		wantOK    bool
		wantNewer bool
	}{
		{"0.1.0", "0.1.0", 0, true, false},
		{"v0.1.0", "0.1.0", 0, true, false},
		{"0.2.0", "0.1.0", 1, true, true},
		{"v0.1.1", "0.1.0", 1, true, true},
		{"1.0.0", "0.9.9", 1, true, true},
		{"0.1.0", "0.2.0", -1, true, false},
		{"0.2.0", "0.2.0-rc.1", 1, true, true},
		{"0.2.0-rc.2", "0.2.0-rc.1", 1, true, true},
		{"0.2.0-alpha.1", "0.2.0", -1, true, false},
		{"0.2.0+build.5", "0.2.0+build.1", 0, true, false},
		{"dev", "0.1.0", 0, false, false},
		{"0.1", "0.1.0", 0, false, false},
		{"01.1.0", "0.1.0", 0, false, false},
	}
	for _, tc := range cases {
		cmp, ok := buildinfo.CompareVersions(tc.candidate, tc.current)
		if cmp != tc.wantCmp || ok != tc.wantOK {
			t.Errorf("CompareVersions(%q, %q) = (%d, %v), want (%d, %v)",
				tc.candidate, tc.current, cmp, ok, tc.wantCmp, tc.wantOK)
		}
		if got := buildinfo.IsNewer(tc.candidate, tc.current); got != tc.wantNewer {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.candidate, tc.current, got, tc.wantNewer)
		}
	}
}
