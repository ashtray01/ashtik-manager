package backups

import (
	"fmt"
	"strings"
	"time"
)

// DiffKind classifies a diff line for the UI.
type DiffKind string

const (
	DiffContext DiffKind = "context"
	DiffAdd     DiffKind = "add"
	DiffDelete  DiffKind = "delete"
	DiffHunk    DiffKind = "hunk"
	DiffFile    DiffKind = "file"
)

// DiffLine is one line of a unified diff with its numbers.
type DiffLine struct {
	Kind  DiffKind `json:"kind"`
	Text  string   `json:"text"`
	OldNo int      `json:"old_no,omitempty"`
	NewNo int      `json:"new_no,omitempty"`
}

type edit struct {
	kind byte // ' ', '-', '+'
	text string
}

// UnifiedDiff produces a unified diff between two texts.
func UnifiedDiff(nameA, nameB, a, b string, contextLines int) string {
	if contextLines < 0 {
		contextLines = 3
	}
	linesA := splitLines(a)
	linesB := splitLines(b)
	edits := diffEdits(linesA, linesB)
	lines := BuildDiffLines(nameA, nameB, edits, contextLines)
	var sb strings.Builder
	for _, l := range lines {
		switch l.Kind {
		case DiffFile, DiffHunk:
			sb.WriteString(l.Text)
			sb.WriteByte('\n')
		default:
			prefix := " "
			switch l.Kind {
			case DiffAdd:
				prefix = "+"
			case DiffDelete:
				prefix = "-"
			}
			sb.WriteString(prefix)
			sb.WriteString(l.Text)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// BuildDiffLines converts an edit script into unified diff lines with hunks.
func BuildDiffLines(nameA, nameB string, edits []edit, contextLines int) []DiffLine {
	out := []DiffLine{}
	if len(edits) == 0 {
		return []DiffLine{{Kind: DiffFile, Text: "--- " + nameA}, {Kind: DiffFile, Text: "+++ " + nameB}}
	}

	// Determine which edit indices are changes.
	changed := make([]int, 0)
	for i, e := range edits {
		if e.kind != ' ' {
			changed = append(changed, i)
		}
	}
	if len(changed) == 0 {
		out = append(out,
			DiffLine{Kind: DiffFile, Text: "--- " + nameA},
			DiffLine{Kind: DiffFile, Text: "+++ " + nameB},
		)
		return out
	}

	// Group changes that are within 2*context of each other.
	type span struct{ start, end int }
	spans := []span{}
	for _, idx := range changed {
		start := idx - contextLines
		if start < 0 {
			start = 0
		}
		end := idx + contextLines
		if end >= len(edits) {
			end = len(edits) - 1
		}
		if len(spans) > 0 && start <= spans[len(spans)-1].end+1 {
			if end > spans[len(spans)-1].end {
				spans[len(spans)-1].end = end
			}
			continue
		}
		spans = append(spans, span{start: start, end: end})
	}

	// Precompute line numbers at every edit index.
	oldNo := make([]int, len(edits)+1)
	newNo := make([]int, len(edits)+1)
	o, n := 1, 1
	for i, e := range edits {
		oldNo[i] = o
		newNo[i] = n
		switch e.kind {
		case ' ':
			o++
			n++
		case '-':
			o++
		case '+':
			n++
		}
	}
	oldNo[len(edits)] = o
	newNo[len(edits)] = n

	out = append(out,
		DiffLine{Kind: DiffFile, Text: "--- " + nameA},
		DiffLine{Kind: DiffFile, Text: "+++ " + nameB},
	)
	for _, sp := range spans {
		aStart, bStart := oldNo[sp.start], newNo[sp.start]
		aCount, bCount := 0, 0
		for i := sp.start; i <= sp.end; i++ {
			switch edits[i].kind {
			case ' ':
				aCount++
				bCount++
			case '-':
				aCount++
			case '+':
				bCount++
			}
		}
		out = append(out, DiffLine{Kind: DiffHunk,
			Text: fmt.Sprintf("@@ -%d,%d +%d,%d @@", aStart, aCount, bStart, bCount)})
		for i := sp.start; i <= sp.end; i++ {
			e := edits[i]
			switch e.kind {
			case ' ':
				out = append(out, DiffLine{Kind: DiffContext, Text: e.text, OldNo: oldNo[i], NewNo: newNo[i]})
			case '-':
				out = append(out, DiffLine{Kind: DiffDelete, Text: e.text, OldNo: oldNo[i]})
			case '+':
				out = append(out, DiffLine{Kind: DiffAdd, Text: e.text, NewNo: newNo[i]})
			}
		}
	}
	return out
}

// DiffLinesJSON is a convenience for the API handler.
func DiffLinesJSON(text string) []DiffLine {
	lines := []DiffLine{}
	for _, raw := range strings.Split(text, "\n") {
		if raw == "" {
			continue
		}
		switch {
		case strings.HasPrefix(raw, "--- "), strings.HasPrefix(raw, "+++ "):
			lines = append(lines, DiffLine{Kind: DiffFile, Text: raw})
		case strings.HasPrefix(raw, "@@"):
			lines = append(lines, DiffLine{Kind: DiffHunk, Text: raw})
		case strings.HasPrefix(raw, "+"):
			lines = append(lines, DiffLine{Kind: DiffAdd, Text: raw[1:]})
		case strings.HasPrefix(raw, "-"):
			lines = append(lines, DiffLine{Kind: DiffDelete, Text: raw[1:]})
		default:
			lines = append(lines, DiffLine{Kind: DiffContext, Text: strings.TrimPrefix(raw, " ")})
		}
	}
	return lines
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// diffEdits implements the Myers O(ND) shortest edit script.
func diffEdits(a, b []string) []edit {
	n, m := len(a), len(b)
	max := n + m
	if max == 0 {
		return nil
	}
	// Safety limit: extremely large or completely different files would require
	// enormous trace memory. 20000 combined lines covers real RouterOS exports.
	if max > 20000 {
		return fallbackDiff(a, b)
	}
	v := map[int]int{1: 0}
	trace := []map[int]int{}
	found := false
	for d := 0; d <= max; d++ {
		snapshot := make(map[int]int, len(v))
		for k, val := range v {
			snapshot[k] = val
		}
		trace = append(trace, snapshot)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[k-1] < v[k+1]) {
				x = v[k+1]
			} else {
				x = v[k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[k] = x
			if x >= n && y >= m {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	return backtrack(trace, a, b)
}

func backtrack(trace []map[int]int, a, b []string) []edit {
	x, y := len(a), len(b)
	reversed := []edit{}
	for d := len(trace) - 1; d >= 0; d-- {
		v := trace[d]
		k := x - y
		var prevK int
		if k == -d || (k != d && v[k-1] < v[k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := v[prevK]
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			reversed = append(reversed, edit{kind: ' ', text: a[x-1]})
			x--
			y--
		}
		if d == 0 {
			break
		}
		if x == prevX {
			reversed = append(reversed, edit{kind: '+', text: b[y-1]})
			y--
		} else {
			reversed = append(reversed, edit{kind: '-', text: a[x-1]})
			x--
		}
	}
	out := make([]edit, len(reversed))
	for i := range reversed {
		out[len(reversed)-1-i] = reversed[i]
	}
	return out
}

func fallbackDiff(a, b []string) []edit {
	out := []edit{}
	max := len(a)
	if len(b) > max {
		max = len(b)
	}
	for i := 0; i < max; i++ {
		if i < len(a) && i < len(b) && a[i] == b[i] {
			out = append(out, edit{kind: ' ', text: a[i]})
			continue
		}
		if i < len(a) {
			out = append(out, edit{kind: '-', text: a[i]})
		}
		if i < len(b) {
			out = append(out, edit{kind: '+', text: b[i]})
		}
	}
	return out
}

func timeUnixUTC(unix int64) string {
	return time.Unix(unix, 0).UTC().Format("2006-01-02 15:04:05 UTC")
}
