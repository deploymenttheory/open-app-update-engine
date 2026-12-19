package registry

import (
	"testing"
	"time"
)

func TestVersionOrder(t *testing.T) {
	for _, test := range []struct {
		scheme, a, b string
		want         int
	}{
		{"semver", "1.0.0-rc.2", "1.0.0-rc.10", -1},
		{"semver", "1.0.0-rc.10", "1.0.0", -1},
		{"semver", "1.0.0+first", "1.0.0+second", 0},
		{"dotted", "1.2", "1.2.0", 0},
		{"dotted", "0002.3", "2.03", 0},
		{"dotted", "1.999999999999999999999999", "1.10", 1},
		{"calver", "2024.02.29", "2024.03.01", -1},
		{"calver", "2024.11", "2025.01", -1},
	} {
		got, err := CompareVersions(test.scheme, test.a, test.b)
		if err != nil || got != test.want {
			t.Errorf("%s %s vs %s: %d %v", test.scheme, test.a, test.b, got, err)
		}
	}
	for _, test := range [][3]string{
		{"calver", "2026.02.29", "2026.03.01"},
		{"calver", "2026.01", "2026.02.01"},
		{"semver", "1.2", "1.2.0"},
		{"semver", "1.0.0-01", "1.0.0"},
		{"dotted", "1..2", "2"},
		{"opaque", "a", "b"},
		{"unknown", "1", "2"},
	} {
		if _, err := CompareVersions(test[0], test[1], test[2]); err == nil {
			t.Errorf("accepted %v", test)
		}
	}
	if err := CheckVersionKey("dotted", "01.02", []int64{1, 2}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		scheme, version string
		key             []int64
	}{
		{"dotted", "1.2", []int64{1, 3}},
		{"semver", "1.2.0", []int64{1, 2, 0}},
		{"calver", "2024.02", []int64{2024, 2, 1}},
		{"dotted", "9007199254740992", []int64{9007199254740992}},
	} {
		if err := CheckVersionKey(test.scheme, test.version, test.key); err == nil {
			t.Error(test)
		}
	}
	early := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	late := early.Add(time.Hour)
	for _, test := range []struct {
		scheme      string
		values      []VersionCandidate
		want, basis string
	}{
		{"dotted", []VersionCandidate{{Raw: "1.2"}, {Raw: "1.2.0"}, {Raw: "1.1"}}, "", ""},
		{"dotted", []VersionCandidate{{Raw: "1"}, {Raw: "2", Withdrawn: true}}, "1", "computed"},
		{"opaque", []VersionCandidate{{Raw: "z"}}, "", ""},
		{"opaque", []VersionCandidate{{Raw: "z", CurrentAt: early}, {Raw: "a", CurrentAt: late}}, "a", "vendor_stated"},
		{"opaque", []VersionCandidate{{Raw: "z", CurrentAt: early}, {Raw: "a", CurrentAt: late, Withdrawn: true}}, "", ""},
		{"opaque", []VersionCandidate{{Raw: "z", CurrentAt: late}, {Raw: "a", CurrentAt: late}}, "", ""},
	} {
		got, basis, err := LatestVersion(test.scheme, test.values)
		if err != nil || got != test.want || basis != test.basis {
			t.Errorf("%v got %q %q %v", test, got, basis, err)
		}
	}
}

func TestVersionPath(t *testing.T) {
	for raw, want := range map[string]string{"1.0": "1.0", "v1": "~djE", "01.002": "01.002", "../a": "~Li4vYQ"} {
		if got := VersionPath(raw); got != want {
			t.Errorf("%q gave %q, want %q", raw, got, want)
		}
	}
}
