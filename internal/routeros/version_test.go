package routeros

import "testing"

func TestParseVersion(t *testing.T) {
	cases := []struct {
		in      string
		major   int
		minor   int
		patch   int
		preKind string
		preNum  int
	}{
		{"7.16.2", 7, 16, 2, "", 0},
		{"7.16.2 (stable)", 7, 16, 2, "", 0},
		{"7.17beta4", 7, 17, 0, "beta", 4},
		{"7.17rc1", 7, 17, 0, "rc", 1},
		{"7.18alpha", 7, 18, 0, "alpha", 0},
		{"6.49.13", 6, 49, 13, "", 0},
		{"7.16", 7, 16, 0, "", 0},
		{"v7.20.1", 7, 20, 1, "", 0},
	}
	for _, c := range cases {
		v, err := ParseVersion(c.in)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if v.Major != c.major || v.Minor != c.minor || v.Patch != c.patch || v.PreKind != c.preKind || v.PreNum != c.preNum {
			t.Fatalf("%q parsed as %+v", c.in, v)
		}
	}
	for _, bad := range []string{"", "long-term", "7", "7.x", "stable"} {
		if _, err := ParseVersion(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"7.16.2", "7.16.2", 0},
		{"7.16.3", "7.16.2", 1},
		{"7.9", "7.10", -1},
		{"7.17beta4", "7.17", -1},
		{"7.17beta4", "7.17beta3", 1},
		{"7.17rc1", "7.17beta9", 1},
		{"7.18", "7.17.9", 1},
		{"6.49.13", "7.0", -1},
		{"7.16.2 (stable)", "7.16.2 (long-term)", 0},
		{"7.16.2", "7.16", 1},
	}
	for _, c := range cases {
		got, err := CompareVersions(c.a, c.b)
		if err != nil {
			t.Fatalf("%s vs %s: %v", c.a, c.b, err)
		}
		if got != c.want {
			t.Fatalf("%s vs %s = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestDowngradeDetection(t *testing.T) {
	down, err := IsDowngrade("7.17.1", "7.16.2")
	if err != nil || !down {
		t.Fatalf("expected downgrade: %v %v", down, err)
	}
	down, err = IsDowngrade("7.16.2", "7.16.3")
	if err != nil || down {
		t.Fatalf("expected upgrade: %v %v", down, err)
	}
}

func TestSameMajor(t *testing.T) {
	ok, err := SameMajor("7.16.2", "7.20.1")
	if err != nil || !ok {
		t.Fatalf("expected same major: %v %v", ok, err)
	}
	ok, _ = SameMajor("6.49.13", "7.16.2")
	if ok {
		t.Fatal("expected different major")
	}
}

func TestNormalizeChannel(t *testing.T) {
	if c, err := NormalizeChannel("Long-Term"); err != nil || c != "long-term" {
		t.Fatalf("got %q %v", c, err)
	}
	if _, err := NormalizeChannel("nightly"); err == nil {
		t.Fatal("expected error")
	}
}
