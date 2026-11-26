package devices

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/database"
)

// CSVPreviewRow is one parsed row with validation results.
type CSVPreviewRow struct {
	Line        int      `json:"line"`
	Name        string   `json:"name"`
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Username    string   `json:"username"`
	Group       string   `json:"group"`
	Tags        []string `json:"tags"`
	Description string   `json:"description"`
	Errors      []string `json:"errors"`
	Valid       bool     `json:"valid"`
	Duplicate   bool     `json:"duplicate"`
}

// ImportOptions controls commit behaviour.
type ImportOptions struct {
	Selected     []int  `json:"selected"`      // line numbers; empty means all valid rows
	Password     string `json:"password"`      // optional shared SSH password, never logged
	CreateGroups bool   `json:"create_groups"`
	CreateTags   bool   `json:"create_tags"`
}

// ImportFailure describes a row that could not be imported.
type ImportFailure struct {
	Line  int    `json:"line"`
	Name  string `json:"name"`
	Error string `json:"error"`
}

// ImportResult summarises an import.
type ImportResult struct {
	Created int             `json:"created"`
	Failed  []ImportFailure `json:"failed"`
	Devices []Device        `json:"devices"`
}

const maxCSVBytes = 2 << 20

// ParseCSV parses and validates a CSV device list without touching the DB.
// It supports UTF-8 with BOM, a header row or the fixed column order
// name,host,port,username,group,tags,description.
func ParseCSV(data []byte) ([]CSVPreviewRow, error) {
	if len(data) == 0 {
		return nil, errors.New("CSV file is empty")
	}
	if len(data) > maxCSVBytes {
		return nil, errors.New("CSV file is too large (max 2 MiB)")
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(data) {
		return nil, errors.New("CSV must be UTF-8 encoded")
	}

	reader := csv.NewReader(bytes.NewReader(data))
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = false

	rows := []CSVPreviewRow{}
	header := map[string]int{}
	first := true
	line := 0
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return rows, fmt.Errorf("CSV parse error at line %d: %w", line+1, err)
		}
		line++
		if len(record) == 0 || strings.TrimSpace(strings.Join(record, "")) == "" {
			continue
		}
		if first {
			first = false
			if looksLikeHeader(record) {
				for i, name := range record {
					header[strings.ToLower(strings.TrimSpace(name))] = i
				}
				continue
			}
		}
		row := CSVPreviewRow{Line: line, Port: 22, Tags: []string{}, Errors: []string{}}
		get := func(column string, fallback int) string {
			idx, ok := header[column]
			if !ok {
				idx = fallback
			}
			if idx < 0 || idx >= len(record) {
				return ""
			}
			return strings.TrimSpace(record[idx])
		}
		if len(header) == 0 {
			row.Name = get("", 0)
			row.Host = get("", 1)
			portStr := get("", 2)
			row.Username = get("", 3)
			row.Group = get("", 4)
			row.Tags = splitTags(get("", 5))
			row.Description = get("", 6)
			if portStr != "" {
				p, err := strconv.Atoi(portStr)
				if err != nil {
					row.Errors = append(row.Errors, "invalid port")
				} else {
					row.Port = p
				}
			}
		} else {
			row.Name = get("name", 0)
			row.Host = get("host", 1)
			portStr := get("port", 2)
			row.Username = get("username", 3)
			row.Group = get("group", 4)
			row.Tags = splitTags(get("tags", 5))
			row.Description = get("description", 6)
			if portStr != "" {
				p, err := strconv.Atoi(portStr)
				if err != nil {
					row.Errors = append(row.Errors, "invalid port")
				} else {
					row.Port = p
				}
			}
		}
		if row.Username == "" {
			row.Username = "admin"
		}
		in := Input{
			Name:        row.Name,
			Host:        row.Host,
			Port:        row.Port,
			Username:    row.Username,
			Description: row.Description,
		}
		if err := ValidateInput(&in); err != nil {
			row.Errors = append(row.Errors, err.Error())
		}
		if len(row.Tags) > 32 {
			row.Errors = append(row.Errors, "too many tags (max 32)")
		}
		for _, t := range row.Tags {
			if len(t) > 64 {
				row.Errors = append(row.Errors, "tag name is too long")
				break
			}
		}
		row.Valid = len(row.Errors) == 0
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, errors.New("no data rows found")
	}
	return rows, nil
}

// PreviewCSV validates rows and flags duplicates inside the file and in the DB.
func (s *Service) PreviewCSV(ctx context.Context, data []byte) ([]CSVPreviewRow, error) {
	rows, err := ParseCSV(data)
	if err != nil {
		return rows, err
	}
	seen := map[string]int{}
	for i := range rows {
		key := fmt.Sprintf("%s:%d", strings.ToLower(rows[i].Host), rows[i].Port)
		if prev, ok := seen[key]; ok {
			rows[i].Duplicate = true
			rows[i].Valid = false
			rows[i].Errors = append(rows[i].Errors, fmt.Sprintf("duplicate of line %d", prev))
		} else if rows[i].Host != "" {
			exists, err := s.ExistsByHost(ctx, rows[i].Host, rows[i].Port)
			if err != nil {
				return nil, err
			}
			if exists {
				rows[i].Duplicate = true
				rows[i].Valid = false
				rows[i].Errors = append(rows[i].Errors, "device with this host and port already exists")
			} else {
				seen[key] = rows[i].Line
			}
		}
	}
	return rows, nil
}

// ImportCSV creates the selected devices. Passwords are never taken from the
// CSV; an optional shared password can be supplied by the administrator.
func (s *Service) ImportCSV(ctx context.Context, data []byte, opts ImportOptions, meta audit.Meta) (ImportResult, error) {
	rows, err := s.PreviewCSV(ctx, data)
	if err != nil {
		return ImportResult{}, err
	}
	selected := map[int]bool{}
	for _, line := range opts.Selected {
		selected[line] = true
	}
	groupIDs := map[string]*int64{}
	tagIDs := map[string]int64{}

	result := ImportResult{Failed: []ImportFailure{}, Devices: []Device{}}
	for _, row := range rows {
		if len(selected) > 0 && !selected[row.Line] {
			continue
		}
		if !row.Valid {
			result.Failed = append(result.Failed, ImportFailure{Line: row.Line, Name: row.Name, Error: strings.Join(row.Errors, "; ")})
			continue
		}
		in := Input{
			Name: row.Name, Host: row.Host, Port: row.Port, Username: row.Username,
			Description: row.Description,
		}
		if opts.Password != "" {
			pw := opts.Password
			in.Password = &pw
		}
		if row.Group != "" {
			gid, err := s.importGroup(ctx, row.Group, opts.CreateGroups, groupIDs, meta)
			if err != nil {
				result.Failed = append(result.Failed, ImportFailure{Line: row.Line, Name: row.Name, Error: err.Error()})
				continue
			}
			in.GroupID = gid
		}
		if len(row.Tags) > 0 {
			ids := []int64{}
			failed := false
			for _, name := range row.Tags {
				id, err := s.importTag(ctx, name, opts.CreateTags, tagIDs, meta)
				if err != nil {
					result.Failed = append(result.Failed, ImportFailure{Line: row.Line, Name: row.Name, Error: err.Error()})
					failed = true
					break
				}
				ids = append(ids, id)
			}
			if failed {
				continue
			}
			in.TagIDs = ids
		}
		d, err := s.Create(ctx, in, meta)
		if err != nil {
			result.Failed = append(result.Failed, ImportFailure{Line: row.Line, Name: row.Name, Error: err.Error()})
			continue
		}
		result.Created++
		result.Devices = append(result.Devices, d)
	}
	s.audit.Log(ctx, meta.Actor, "device.import", fmt.Sprintf("%d rows", result.Created), "success", meta.IP,
		map[string]any{"created": result.Created, "failed": len(result.Failed)})
	return result, nil
}

func (s *Service) importGroup(ctx context.Context, name string, create bool, cache map[string]*int64, meta audit.Meta) (*int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	if id, ok := cache[name]; ok {
		return id, nil
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM device_groups WHERE name = ?`, name).Scan(&id)
	if err == nil {
		cache[name] = &id
		return &id, nil
	}
	if !database.IsNoRows(err) {
		return nil, err
	}
	if !create {
		return nil, fmt.Errorf("group %q does not exist", name)
	}
	g, err := s.CreateGroup(ctx, name, "", "", meta)
	if err != nil {
		return nil, err
	}
	cache[name] = &g.ID
	return &g.ID, nil
}

func (s *Service) importTag(ctx context.Context, name string, create bool, cache map[string]int64, meta audit.Meta) (int64, error) {
	name = strings.TrimSpace(name)
	if id, ok := cache[name]; ok {
		return id, nil
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM tags WHERE name = ?`, name).Scan(&id)
	if err == nil {
		cache[name] = id
		return id, nil
	}
	if !database.IsNoRows(err) {
		return 0, err
	}
	if !create {
		return 0, fmt.Errorf("tag %q does not exist", name)
	}
	t, err := s.CreateTag(ctx, name, "", meta)
	if err != nil {
		return 0, err
	}
	cache[name] = t.ID
	return t.ID, nil
}

// CSVTemplates returns the downloadable template.
func CSVTemplates() string {
	return "name,host,port,username,group,tags,description\n" +
		"MT-Gateway,192.168.88.1,22,ashtik,Office,core;vpn,Main gateway\n"
}

func looksLikeHeader(record []string) bool {
	for _, cell := range record {
		if strings.EqualFold(strings.TrimSpace(cell), "name") ||
			strings.EqualFold(strings.TrimSpace(cell), "host") {
			return true
		}
	}
	return false
}

func splitTags(v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return []string{}
	}
	parts := strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == '|' })
	out := []string{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}


