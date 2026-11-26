// Package audit records administrative actions.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
)

// Entry is one audit record.
type Entry struct {
	ID       int64  `json:"id"`
	TS       int64  `json:"ts"`
	Actor    string `json:"actor"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	Result   string `json:"result"`
	ClientIP string `json:"client_ip"`
	Details  string `json:"details,omitempty"`
}

// Filter narrows an audit listing.
type Filter struct {
	Action string
	Result string
	From   int64
	To     int64
	Limit  int
	Offset int
	Search string
}

// Logger writes audit records. Audit failures are logged but never break the
// operation being audited.
type Logger struct {
	db     *database.DB
	logger *slog.Logger
}

// New creates an audit logger.
func New(db *database.DB, logger *slog.Logger) *Logger {
	return &Logger{db: db, logger: logger}
}

// Log records one action. details must never contain secrets or passwords.
func (l *Logger) Log(ctx context.Context, actor, action, target, result, clientIP string, details any) {
	detailJSON := ""
	if details != nil {
		if b, err := json.Marshal(details); err == nil && len(b) <= 8192 {
			detailJSON = string(b)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := l.db.ExecContext(ctx,
		`INSERT INTO audit_log (ts, actor, action, target, result, client_ip, details)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		time.Now().Unix(), truncate(actor, 64), truncate(action, 64), truncate(target, 128),
		truncate(result, 32), truncate(clientIP, 64), detailJSON)
	if err != nil {
		l.logger.Error("audit write failed", "action", action, "error", err)
	}
}

// List returns audit entries and the total count matching the filter.
func (l *Logger) List(ctx context.Context, f Filter) ([]Entry, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.Action != "" {
		where = append(where, "action = ?")
		args = append(args, f.Action)
	}
	if f.Result != "" {
		where = append(where, "result = ?")
		args = append(args, f.Result)
	}
	if f.From > 0 {
		where = append(where, "ts >= ?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		where = append(where, "ts <= ?")
		args = append(args, f.To)
	}
	if f.Search != "" {
		where = append(where, "(target LIKE ? OR details LIKE ? OR actor LIKE ?)")
		like := "%" + escapeLike(f.Search) + "%"
		args = append(args, like, like, like)
	}
	clause := strings.Join(where, " AND ")

	var total int
	if err := l.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	rows, err := l.db.QueryContext(ctx,
		`SELECT id, ts, actor, action, target, result, client_ip, details
		 FROM audit_log WHERE `+clause+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		append(args, limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]Entry, 0, limit)
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.TS, &e.Actor, &e.Action, &e.Target, &e.Result, &e.ClientIP, &e.Details); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// Purge deletes audit records older than the retention period.
func (l *Logger) Purge(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays).Unix()
	var res sql.Result
	var err error
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err = l.db.ExecContext(ctx, `DELETE FROM audit_log WHERE ts < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func escapeLike(s string) string {
	r := strings.NewReplacer("%", "\\%", "_", "\\_")
	return r.Replace(s)
}
