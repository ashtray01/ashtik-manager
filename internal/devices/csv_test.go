package devices

import (
	"strings"
	"testing"
)

func TestParseCSVWithHeader(t *testing.T) {
	data := []byte(`name,host,port,username,group,tags,description
MT-Gateway,192.168.1.1,22,ashtik,Office,core;vpn,Main gateway
MT-Branch,192.168.2.1,,ashtik,Branch 1,,Branch router
`)
	rows, err := ParseCSV(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if !rows[0].Valid || rows[0].Name != "MT-Gateway" || rows[0].Host != "192.168.1.1" {
		t.Fatalf("unexpected first row: %+v", rows[0])
	}
	if len(rows[0].Tags) != 2 || rows[0].Tags[0] != "core" || rows[0].Tags[1] != "vpn" {
		t.Fatalf("tags not split: %+v", rows[0].Tags)
	}
	if rows[1].Port != 22 {
		t.Fatalf("missing port should default to 22, got %d", rows[1].Port)
	}
}

func TestParseCSVWithoutHeader(t *testing.T) {
	data := []byte("MT-Core,10.0.0.1,2222,admin,Core,,\n")
	rows, err := ParseCSV(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0].Host != "10.0.0.1" || rows[0].Port != 2222 {
		t.Fatalf("fixed column order not honoured: %+v", rows[0])
	}
}

func TestParseCSVStripsBOMAndCRLF(t *testing.T) {
	data := append([]byte{0xEF, 0xBB, 0xBF}, []byte("name,host,port,username\r\nMT-X,192.0.2.10,22,ashtik\r\n")...)
	rows, err := ParseCSV(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Name != "MT-X" {
		t.Fatalf("BOM or CRLF was not handled: %+v", rows)
	}
}

func TestParseCSVQuotedDescription(t *testing.T) {
	data := []byte("name,host,port,username,group,tags,description\nMT-Q,192.0.2.11,22,ashtik,,,\"router, spare\"\n")
	rows, err := ParseCSV(data)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Description != "router, spare" {
		t.Fatalf("quoted comma not preserved: %q", rows[0].Description)
	}
}

func TestParseCSVRejectsInvalidRows(t *testing.T) {
	data := []byte(`name,host,port,username
,192.0.2.12,22,ashtik
MT-Bad,not a host,99999,ashtik
MT-OK,192.0.2.13,22,ashtik
`)
	rows, err := ParseCSV(data)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Valid {
		t.Fatal("a row without a name must be invalid")
	}
	if rows[1].Valid {
		t.Fatal("an invalid host and port must be rejected")
	}
	if !rows[2].Valid {
		t.Fatalf("valid row marked invalid: %+v", rows[2].Errors)
	}
}

func TestParseCSVRejectsNonUTF8(t *testing.T) {
	data := []byte{0xff, 0xfe, 'n', 'a', 'm', 'e'}
	if _, err := ParseCSV(data); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("expected a UTF-8 error, got %v", err)
	}
}

func TestParseCSVRejectsEmptyAndOversized(t *testing.T) {
	if _, err := ParseCSV(nil); err == nil {
		t.Fatal("empty input must fail")
	}
	if _, err := ParseCSV([]byte("name,host\n")); err == nil {
		t.Fatal("header-only input must fail")
	}
	big := make([]byte, maxCSVBytes+1)
	if _, err := ParseCSV(big); err == nil {
		t.Fatal("oversized input must fail")
	}
}

func TestSplitTags(t *testing.T) {
	// Tags are separated by ';' or '|' because a comma would split the CSV field
	// itself unless the whole field is quoted.
	got := splitTags(" core ; vpn | edge ;; ")
	want := []string{"core", "vpn", "edge"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
	if len(splitTags("   ")) != 0 {
		t.Fatal("blank input should produce no tags")
	}
}

func TestCSVTemplateMatchesParser(t *testing.T) {
	// The downloadable template must itself be importable.
	rows, err := ParseCSV([]byte(CSVTemplates()))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("template produced no rows")
	}
	if !rows[0].Valid {
		t.Fatalf("template row is invalid: %+v", rows[0].Errors)
	}
}
