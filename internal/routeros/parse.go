package routeros

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var ansiRe = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[a-zA-Z]|\][^\x07]*\x07|=)`)

// Sanitize normalises RouterOS console output:
//   - strips ANSI escape sequences,
//   - normalises CRLF/CR to LF,
//   - drops a trailing "> " prompt if one is present,
//   - replaces NUL bytes.
func Sanitize(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.TrimRight(s, "\n")
	return s
}

// Record is a multi-line "print detail" record: an index, flags, an optional
// comment and key/value fields.
type Record struct {
	Index   int
	Flags   string
	Comment string
	Fields  map[string]string
	Raw     string
}

var recordStartRe = regexp.MustCompile(`^\s*(\d+)\s+(.*)$`)
var flagCommentRe = regexp.MustCompile(`^(?:([A-Z]{1,3}(?:\s+[A-Z]{1,3})*)\s+)?(?:(;;;[^\n]*))?`)

// ParseRecords parses RouterOS "print detail" output into records.
func ParseRecords(out string) []Record {
	out = Sanitize(out)
	lines := strings.Split(out, "\n")
	var records []Record
	var cur *Record
	var buf []string

	finalize := func() {
		if cur == nil {
			return
		}
		if len(buf) > 0 {
			for k, v := range parseKVLine(strings.Join(buf, " ")) {
				if _, exists := cur.Fields[k]; !exists {
					cur.Fields[k] = v
				}
			}
		}
		records = append(records, *cur)
		cur = nil
		buf = nil
	}

	// RouterOS 7.24 includes a contents= field with the whole text of a file in
	// /file print detail. Its lines are not fields of the record: parsing them
	// would turn "set name=wAP-ax-4" from an exported .rsc into the file name.
	inContents := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "Flags:") || strings.HasPrefix(trimmed, "Columns:") {
			continue
		}
		if m := recordStartRe.FindStringSubmatch(line); m != nil {
			finalize()
			inContents = false
			idx, _ := strconv.Atoi(m[1])
			cur = &Record{Index: idx, Fields: map[string]string{}, Raw: line}
			rest := m[2]
			pending := rest
			if cm := flagCommentRe.FindStringSubmatch(rest); cm != nil {
				cur.Flags = strings.ReplaceAll(strings.TrimSpace(cm[1]), " ", "")
				if cm[2] != "" {
					cur.Comment = strings.TrimSpace(strings.TrimPrefix(cm[2], ";;;"))
					// Remove the comment part from the key/value payload.
					if idxComment := strings.Index(rest, ";;;"); idxComment >= 0 {
						pending = rest[:idxComment]
					}
				}
			}
			if strings.Contains(pending, "=") {
				buf = append(buf, pending)
			}
			continue
		}
		if cur == nil {
			continue
		}
		cur.Raw += "\n" + line
		if inContents {
			continue
		}
		if strings.HasPrefix(trimmed, ";;;") {
			cur.Comment = strings.TrimSpace(strings.TrimPrefix(trimmed, ";;;"))
			continue
		}
		if strings.Contains(line, "contents=") {
			buf = append(buf, line)
			inContents = true
			continue
		}
		buf = append(buf, line)
	}
	finalize()
	return records
}

var kvKeyRe = regexp.MustCompile(`[A-Za-z0-9_.-]+=`)

// parseKVLine extracts key=value pairs, decoding quoted values.
//
// RouterOS prints large integers with a space every three digits
// ("rx-byte=262 074 258 592"), and long records are wrapped across lines that
// ParseRecords joins with spaces. A value that starts with digits is therefore
// extended while the next token is exactly three digits.
func parseKVLine(s string) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(s); {
		loc := kvKeyRe.FindStringIndex(s[i:])
		if loc == nil {
			break
		}
		eq := i + loc[1] - 1
		key := s[i+loc[0] : eq]
		value, next := readKVValue(s, eq+1)
		if _, exists := out[key]; !exists {
			out[key] = value
		}
		i = next
	}
	return out
}

// readKVValue reads one field value starting at pos and returns the position
// after it.
func readKVValue(s string, pos int) (string, int) {
	if pos >= len(s) {
		return "", pos
	}
	if s[pos] == '"' {
		var b strings.Builder
		i := pos + 1
		for i < len(s) {
			switch s[i] {
			case '\\':
				if i+1 < len(s) {
					b.WriteByte(s[i])
					b.WriteByte(s[i+1])
					i += 2
					continue
				}
				i++
			case '"':
				return decodeQuoted(b.String()), i + 1
			default:
				b.WriteByte(s[i])
				i++
			}
		}
		return decodeQuoted(b.String()), i
	}

	end := pos
	for end < len(s) && !isFieldSpace(s[end]) {
		end++
	}
	value := s[pos:end]
	if !allDigits(value) {
		return value, end
	}
	for {
		j := end
		for j < len(s) && isFieldSpace(s[j]) {
			j++
		}
		if j == end || j+3 > len(s) {
			return value, end
		}
		group := s[j : j+3]
		if !allDigits(group) || (j+3 < len(s) && !isFieldSpace(s[j+3])) {
			return value, end
		}
		value += group
		end = j + 3
	}
}

func isFieldSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func decodeQuoted(s string) string {
	r := strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\n`, "\n", `\r`, "\r", `\t`, "\t")
	return r.Replace(s)
}

// ParseKeyValue parses "key: value" output such as /system identity print and
// /system health print. It tolerates "key=value" and "key: value" forms.
func ParseKeyValue(out string) map[string]string {
	out = Sanitize(out)
	result := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var key, value string
		if i := strings.Index(line, ":"); i > 0 && (!strings.Contains(line, "=") || i < strings.Index(line, "=")) {
			key = strings.TrimSpace(line[:i])
			value = strings.TrimSpace(line[i+1:])
		} else if i := strings.Index(line, "="); i > 0 {
			key = strings.TrimSpace(line[:i])
			value = strings.TrimSpace(line[i+1:])
			value = strings.Trim(value, `"`)
		} else {
			continue
		}
		if key != "" && isValidKey(key) {
			result[strings.ToLower(key)] = value
		}
	}
	return result
}

func isValidKey(k string) bool {
	for _, r := range k {
		if r != '-' && r != '_' && r != '.' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// ParseHealth parses /system health print. RouterOS 7.16 and later print a table
// (Columns: NAME, VALUE, TYPE) while older builds print "key: value" lines.
// Both become a name -> value map with the unit appended, so the CPU sensor is
// "cpu-temperature" -> "67C".
func ParseHealth(out string) map[string]string {
	health := map[string]string{}
	for _, line := range strings.Split(Sanitize(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Columns:") ||
			strings.HasPrefix(line, "Flags:") || strings.HasPrefix(line, "#") {
			continue
		}
		if name, value, ok := healthRow(line); ok {
			health[name] = value
			continue
		}
		for k, v := range ParseKeyValue(line) {
			health[k] = v
		}
	}
	return health
}

// healthRow parses one "index name value [unit]" row of the health table.
func healthRow(line string) (string, string, bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return "", "", false
	}
	if _, err := strconv.Atoi(fields[0]); err != nil {
		return "", "", false
	}
	name := strings.ToLower(fields[1])
	if name == "" || !isValidKey(name) {
		return "", "", false
	}
	value := fields[2]
	if len(fields) >= 4 && healthUnit(fields[3]) {
		value += fields[3]
	}
	return name, value, true
}

// healthUnit reports whether the TYPE column token is a unit worth keeping.
func healthUnit(s string) bool {
	switch strings.ToUpper(s) {
	case "C", "F", "V", "A", "W", "RPM", "%", "HZ", "DBM":
		return true
	}
	return false
}

// ParseSize converts RouterOS sizes ("256.0MiB", "1024KiB", "12GB", bare bytes)
// into bytes.
func ParseSize(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	units := []struct {
		suffix string
		mult   float64
	}{
		{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10},
		{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"KB", 1e3}, {"B", 1},
	}
	upper := strings.ToUpper(v)
	for _, u := range units {
		if strings.HasSuffix(upper, strings.ToUpper(u.suffix)) {
			num := strings.TrimSpace(v[:len(v)-len(u.suffix)])
			f, err := strconv.ParseFloat(num, 64)
			if err != nil {
				return 0, false
			}
			return int64(f * u.mult), true
		}
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, false
	}
	return int64(f), true
}

// ParseDuration parses RouterOS durations ("1w2d3h4m5s", "01:02:03") into seconds.
func ParseDuration(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	// Colon form HH:MM:SS[.fff]
	if strings.Count(v, ":") == 2 && !strings.ContainsAny(v, "wdhms") {
		parts := strings.Split(v, ":")
		h, e1 := strconv.ParseInt(parts[0], 10, 64)
		m, e2 := strconv.ParseInt(parts[1], 10, 64)
		secPart := parts[2]
		if i := strings.IndexByte(secPart, '.'); i >= 0 {
			secPart = secPart[:i]
		}
		sec, e3 := strconv.ParseInt(secPart, 10, 64)
		if e1 != nil || e2 != nil || e3 != nil {
			return 0, false
		}
		return h*3600 + m*60 + sec, true
	}
	var total int64
	var num strings.Builder
	matched := false
	multipliers := map[byte]int64{'w': 604800, 'd': 86400, 'h': 3600, 'm': 60, 's': 1}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= '0' && c <= '9' {
			num.WriteByte(c)
			continue
		}
		if m, ok := multipliers[c]; ok {
			if num.Len() == 0 {
				return 0, false
			}
			n, err := strconv.ParseInt(num.String(), 10, 64)
			if err != nil {
				return 0, false
			}
			total += n * m
			num.Reset()
			matched = true
			continue
		}
		return 0, false
	}
	if num.Len() > 0 || !matched {
		return 0, false
	}
	return total, true
}

// ParsePercent parses "5%" or "5" into a float percentage.
func ParsePercent(v string) (float64, bool) {
	v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "%"))
	if v == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

// ParseBool parses RouterOS yes/no/true/false values.
func ParseBool(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "yes", "true", "on", "1":
		return true, true
	case "no", "false", "off", "0":
		return false, true
	}
	return false, false
}

// ParseInt parses an integer, tolerating trailing units.
func ParseInt(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n, true
	}
	i := 0
	for i < len(v) && (v[i] == '-' || v[i] == '+' || (v[i] >= '0' && v[i] <= '9')) {
		i++
	}
	if i == 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(v[:i], 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// ParseSpeedMbps parses link speeds such as "1Gbps", "100Mbps", "10Gbps".
func ParseSpeedMbps(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	if v == "" || v == "0" {
		return 0, false
	}
	lower := strings.ToLower(v)
	mult := float64(1)
	switch {
	case strings.HasSuffix(lower, "gbps"):
		mult = 1000
		v = v[:len(v)-4]
	case strings.HasSuffix(lower, "mbps"):
		v = v[:len(v)-4]
	case strings.HasSuffix(lower, "kbps"):
		mult = 0.001
		v = v[:len(v)-4]
	default:
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return 0, false
	}
	return int64(f * mult), true
}

// Field returns a field value by trying several aliases.
func Field(fields map[string]string, names ...string) string {
	for _, n := range names {
		if v, ok := fields[n]; ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func fieldIntPtr(fields map[string]string, names ...string) *int64 {
	if v := Field(fields, names...); v != "" {
		if n, ok := ParseInt(v); ok {
			return &n
		}
	}
	return nil
}

func fieldBool(fields map[string]string, names ...string) bool {
	v := Field(fields, names...)
	b, _ := ParseBool(v)
	return b
}

func fieldInt(fields map[string]string, names ...string) int64 {
	if n, ok := ParseInt(Field(fields, names...)); ok {
		return n
	}
	return 0
}

// LooksLikeError reports whether RouterOS output indicates a failed command.
func LooksLikeError(out string) (bool, string) {
	lower := strings.ToLower(strings.TrimSpace(out))
	for _, prefix := range []string{"failure:", "bad command", "syntax error", "no such command", "invalid command", "error:"} {
		if strings.HasPrefix(lower, prefix) {
			return true, strings.TrimSpace(out)
		}
	}
	return false, ""
}

// LooksLikeUnsupported reports whether the failure means "command not available".
func LooksLikeUnsupported(out string) bool {
	lower := strings.ToLower(out)
	for _, marker := range []string{"bad command", "no such command", "unknown command", "invalid command", "not allowed"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// ParseLogRecords parses /log print detail with a table fallback.
var logClock = regexp.MustCompile(`^\d{1,2}:\d{2}:\d{2}$`)

func ParseLogRecords(out string, now int64) []LogEntry {
	// Some releases omit row numbers in detail output.
	lines := strings.Split(Sanitize(out), "\n")
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "time=") {
			lines[i] = strconv.Itoa(i) + " " + strings.TrimSpace(line)
		}
	}
	records := ParseRecords(strings.Join(lines, "\n"))
	entries := make([]LogEntry, 0, len(records))
	for _, r := range records {
		if l, ok := logFromRecord(r, now); ok {
			entries = append(entries, l)
		}
	}
	if len(entries) > 0 {
		return entries
	}
	// Fallback for table output: "nov/26 10:00:00 info system,info message".
	for _, line := range strings.Split(Sanitize(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Flags:") || strings.HasPrefix(line, "Columns:") {
			continue
		}
		tokens := strings.Fields(line)
		if len(tokens) < 3 {
			continue
		}
		if _, err := strconv.Atoi(tokens[0]); err == nil {
			tokens = tokens[1:]
		}
		clock := 0
		if !strings.Contains(tokens[0], ":") {
			clock = 1
		}
		if len(tokens) < clock+3 || !logClock.MatchString(tokens[clock]) {
			continue
		}
		topic := clock + 1
		if len(tokens) > topic+2 && strings.Contains(tokens[topic+1], ",") && !strings.Contains(tokens[topic], ",") {
			topic++
		}
		entries = append(entries, LogEntry{Time: strings.Join(tokens[:clock+1], " "), Topics: tokens[topic], Message: strings.Join(tokens[topic+1:], " "), Received: now})
	}
	return entries
}

func logFromRecord(r Record, now int64) (LogEntry, bool) {
	msg := Field(r.Fields, "message")
	if msg == "" {
		return LogEntry{}, false
	}
	timeStr := Field(r.Fields, "time")
	topics := Field(r.Fields, "topics")
	if topics == "" {
		topics = r.Comment
	}
	return LogEntry{
		Time:     timeStr,
		Topics:   topics,
		Message:  msg,
		Received: now,
	}, true
}

// StringOrNA formats an optional numeric as a string or "N/A".
func StringOrNA(v *int64) string {
	if v == nil {
		return "N/A"
	}
	return fmt.Sprintf("%d", *v)
}
