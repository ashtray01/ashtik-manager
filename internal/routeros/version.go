package routeros

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Version is a parsed RouterOS version such as "7.16.2", "7.17beta4" or
// "6.49.13". Prerelease builds sort before the corresponding release.
type Version struct {
	Major   int
	Minor   int
	Patch   int
	PreKind string // "", "alpha", "beta", "rc", "dev"
	PreNum  int
	Raw     string
}

var versionRe = regexp.MustCompile(`(?i)^v?(\d+)\.(\d+)(?:\.(\d+))?(?:(alpha|beta|rc|dev)(\d+)?)?$`)

// ParseVersion parses a RouterOS version string. A trailing channel in
// parentheses, e.g. "7.16.2 (stable)", is accepted and ignored.
func ParseVersion(s string) (Version, error) {
	original := strings.TrimSpace(s)
	if i := strings.Index(original, "("); i >= 0 {
		original = strings.TrimSpace(original[:i])
	}
	if original == "" {
		return Version{}, fmt.Errorf("empty version")
	}
	m := versionRe.FindStringSubmatch(original)
	if m == nil {
		return Version{}, fmt.Errorf("unrecognised RouterOS version %q", s)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch := 0
	if m[3] != "" {
		patch, _ = strconv.Atoi(m[3])
	}
	preNum := 0
	if m[5] != "" {
		preNum, _ = strconv.Atoi(m[5])
	}
	return Version{
		Major:   major,
		Minor:   minor,
		Patch:   patch,
		PreKind: strings.ToLower(m[4]),
		PreNum:  preNum,
		Raw:     strings.TrimSpace(s),
	}, nil
}

// String renders the normalised version.
func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.PreKind != "" {
		s = fmt.Sprintf("%d.%d%s%d", v.Major, v.Minor, v.PreKind, v.PreNum)
	}
	return s
}

func preRank(kind string) int {
	switch kind {
	case "":
		return 100
	case "dev":
		return 1
	case "alpha":
		return 2
	case "beta":
		return 3
	case "rc":
		return 4
	}
	return 0
}

// Compare returns -1, 0 or 1 for v < o, v == o, v > o.
func (v Version) Compare(o Version) int {
	if v.Major != o.Major {
		return cmpInt(v.Major, o.Major)
	}
	if v.Minor != o.Minor {
		return cmpInt(v.Minor, o.Minor)
	}
	if v.Patch != o.Patch {
		return cmpInt(v.Patch, o.Patch)
	}
	if rv, ro := preRank(v.PreKind), preRank(o.PreKind); rv != ro {
		return cmpInt(rv, ro)
	}
	return cmpInt(v.PreNum, o.PreNum)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// CompareVersions compares two version strings.
func CompareVersions(a, b string) (int, error) {
	va, err := ParseVersion(a)
	if err != nil {
		return 0, err
	}
	vb, err := ParseVersion(b)
	if err != nil {
		return 0, err
	}
	return va.Compare(vb), nil
}

// ValidChannel reports whether a release channel is supported.
func ValidChannel(channel string) bool {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "long-term", "stable", "testing", "development":
		return true
	}
	return false
}

// NormalizeChannel lowercases and validates a channel name.
func NormalizeChannel(channel string) (string, error) {
	c := strings.ToLower(strings.TrimSpace(channel))
	if !ValidChannel(c) {
		return "", fmt.Errorf("unsupported release channel %q", channel)
	}
	return c, nil
}

// IsDowngrade reports whether target is older than installed.
func IsDowngrade(installed, target string) (bool, error) {
	cmp, err := CompareVersions(target, installed)
	if err != nil {
		return false, err
	}
	return cmp < 0, nil
}

// SameMajor reports whether both versions share the major number.
func SameMajor(a, b string) (bool, error) {
	va, err := ParseVersion(a)
	if err != nil {
		return false, err
	}
	vb, err := ParseVersion(b)
	if err != nil {
		return false, err
	}
	return va.Major == vb.Major, nil
}
