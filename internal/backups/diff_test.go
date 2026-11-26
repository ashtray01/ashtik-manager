package backups

import (
	"strings"
	"testing"
)

func TestUnifiedDiffMarksChanges(t *testing.T) {
	a := "/ip firewall filter\nadd chain=input action=accept\nadd chain=forward action=drop\n"
	b := "/ip firewall filter\nadd chain=input action=accept\nadd chain=forward action=accept\n"

	diff := UnifiedDiff("before.rsc", "after.rsc", a, b, 3)
	if !strings.Contains(diff, "--- before.rsc") || !strings.Contains(diff, "+++ after.rsc") {
		t.Fatalf("diff is missing file headers:\n%s", diff)
	}
	if !strings.Contains(diff, "-add chain=forward action=drop") {
		t.Fatalf("removed line is missing:\n%s", diff)
	}
	if !strings.Contains(diff, "+add chain=forward action=accept") {
		t.Fatalf("added line is missing:\n%s", diff)
	}
	if strings.Contains(diff, "-add chain=input action=accept") {
		t.Fatalf("unchanged line reported as removed:\n%s", diff)
	}
}

func TestUnifiedDiffIdentical(t *testing.T) {
	text := "/system identity\nset name=gw\n"
	if diff := UnifiedDiff("a", "b", text, text, 3); diff != "" {
		t.Fatalf("expected empty diff for identical exports, got:\n%s", diff)
	}
}

func TestUnifiedDiffKeepsOrder(t *testing.T) {
	// Firewall rules are order sensitive: a reordering is a real change and must
	// show up as both a removal and an addition.
	a := "/ip firewall filter\nadd action=drop\nadd action=accept\n"
	b := "/ip firewall filter\nadd action=accept\nadd action=drop\n"

	diff := UnifiedDiff("a", "b", a, b, 3)
	if !strings.Contains(diff, "-add action=drop") || !strings.Contains(diff, "+add action=drop") {
		t.Fatalf("reordering was not detected:\n%s", diff)
	}
}

func TestBuildDiffLinesClassifiesChanges(t *testing.T) {
	a := "line one\nline two\n"
	b := "line one\nline two changed\n"

	lines := BuildDiffLines("a", "b", diffEdits(splitLines(a), splitLines(b)), 3)
	if len(lines) == 0 {
		t.Fatal("expected diff lines")
	}
	var added, removed bool
	for _, l := range lines {
		switch l.Kind {
		case DiffAdd:
			added = true
		case DiffDelete:
			removed = true
		}
	}
	if !added || !removed {
		t.Fatalf("expected both an addition and a removal, got %+v", lines)
	}
}

func TestDiffLinesJSONMatchesUnifiedDiff(t *testing.T) {
	a := "keep\nremove me\n"
	b := "keep\nkeep me\n"

	diff := UnifiedDiff("a", "b", a, b, 3)
	lines := DiffLinesJSON(diff)
	if len(lines) < 4 {
		t.Fatalf("expected headers plus changes, got %d lines", len(lines))
	}
	if lines[0].Kind != DiffFile || !strings.HasPrefix(lines[0].Text, "--- a") {
		t.Fatalf("first line should be the source header, got %+v", lines[0])
	}

	var kinds []DiffKind
	for _, l := range lines {
		kinds = append(kinds, l.Kind)
	}
	found := func(k DiffKind) bool {
		for _, got := range kinds {
			if got == k {
				return true
			}
		}
		return false
	}
	if !found(DiffAdd) || !found(DiffDelete) {
		t.Fatalf("changes are missing from the decoded diff: %v", kinds)
	}
}

func TestNormalizeExportDropsVolatileHeader(t *testing.T) {
	content := "# nov/26/2026 03:00:05 by RouterOS 7.16.1\n# software id = ABCD-1234\n" +
		"/system identity\nset name=gw\n"
	normalized := NormalizeExport(content)

	if strings.Contains(normalized, "nov/26/2026") {
		t.Fatalf("export timestamp survived normalisation:\n%s", normalized)
	}
	if !strings.Contains(normalized, "/system identity") || !strings.Contains(normalized, "set name=gw") {
		t.Fatalf("configuration content was lost:\n%s", normalized)
	}
}

func TestNormalizeExportKeepsComments(t *testing.T) {
	// Ordinary comments are configuration and must survive: only export headers
	// are dropped.
	content := "/interface ethernet\n# port for the uplink\nset [ find name=ether1 ] comment=uplink\n"
	normalized := NormalizeExport(content)
	if !strings.Contains(normalized, "# port for the uplink") {
		t.Fatalf("meaningful comment was removed:\n%s", normalized)
	}
}
