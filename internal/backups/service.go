// Package backups creates, stores, serves and restores MikroTik backups and
// configuration snapshots.
package backups

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/jobs"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// Reasons for a backup.
const (
	ReasonManual     = "manual"
	ReasonScheduled  = "scheduled"
	ReasonPreUpdate  = "pre_update"
	ReasonPreRestore = "pre_restore"
)

// ErrNotFound is returned for unknown backups.
var ErrNotFound = errors.New("backup not found")

// Backup is one backup record.
type Backup struct {
	ID                string   `json:"id"`
	DeviceID          string   `json:"device_id"`
	DeviceName        string   `json:"device_name"`
	Kind              string   `json:"kind"`
	Reason            string   `json:"reason"`
	JobID             string   `json:"job_id"`
	Path              string   `json:"path"`
	Size              int64    `json:"size"`
	SHA256            string   `json:"sha256"`
	ROSVersion        string   `json:"ros_version"`
	RouterbootVersion string   `json:"routerboot_version"`
	Model             string   `json:"model"`
	Serial            string   `json:"serial"`
	Identity          string   `json:"identity"`
	Result            string   `json:"result"`
	Error             string   `json:"error"`
	CreatedAt         int64    `json:"created_at"`
	SnapshotID        string   `json:"snapshot_id,omitempty"`
	SnapshotSize      int64    `json:"snapshot_size"`
	Files             []string `json:"files"`
	HasBinary         bool     `json:"has_binary"`
	HasExport         bool     `json:"has_export"`
}

// Snapshot is a stored text configuration export.
type Snapshot struct {
	ID        string `json:"id"`
	DeviceID  string `json:"device_id"`
	BackupID  string `json:"backup_id"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Reason    string `json:"reason"`
	CreatedAt int64  `json:"created_at"`
	Content   string `json:"content,omitempty"`
}

// Deps are backup service dependencies.
type Deps struct {
	DB       *database.DB
	Keyring  *crypto.Keyring
	Settings *settings.Service
	Devices  *devices.Service
	Jobs     *jobs.Engine
	Audit    *audit.Logger
	Events   events.Publisher
	Dir      string
	Logger   *slog.Logger
}

// Service implements backup operations.
type Service struct {
	db       *database.DB
	keyring  *crypto.Keyring
	settings *settings.Service
	devices  *devices.Service
	jobs     *jobs.Engine
	audit    *audit.Logger
	events   events.Publisher
	dir      string
	logger   *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New creates the backup service.
func New(d Deps) *Service {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	pub := d.Events
	if pub == nil {
		pub = events.PublisherNop
	}
	return &Service{
		db: d.DB, keyring: d.Keyring, settings: d.Settings, devices: d.Devices,
		jobs: d.Jobs, audit: d.Audit, events: pub, dir: d.Dir, logger: logger,
	}
}

// RegisterJobs registers backup job handlers.
func (s *Service) RegisterJobs() {
	s.jobs.Register(jobs.TypeCreateBackup, s.handleCreateJob)
	s.jobs.Register(jobs.TypeRestoreBackup, s.handleRestoreJob)
}

func (s *Service) handleCreateJob(ctx context.Context, r *jobs.Runner) error {
	job := r.Job()
	reason := stringPayload(job.Payload, "reason")
	if reason == "" {
		reason = ReasonManual
	}
	b, err := s.createWithProgress(ctx, job.DeviceID, reason, job.ID, func(stage, msg string) {
		_ = r.Stage(ctx, stage, 0, msg)
	})
	if err != nil {
		return err
	}
	r.SetResult("backup_id", b.ID)
	r.SetResult("size", b.Size)
	return nil
}

func (s *Service) handleRestoreJob(ctx context.Context, r *jobs.Runner) error {
	job := r.Job()
	backupID := stringPayload(job.Payload, "backup_id")
	if backupID == "" {
		return jobs.NeedsAttention(errors.New("backup_id is missing from the restore request"))
	}
	actor := stringPayload(job.Payload, "actor")
	return s.Restore(ctx, backupID, actor, r)
}

// CreateNow creates a backup synchronously. It is used before updates and
// restores, where the backup must be part of another job.
func (s *Service) CreateNow(ctx context.Context, deviceID, reason, jobID string, progress func(stage, msg string)) (Backup, error) {
	return s.createWithProgress(ctx, deviceID, reason, jobID, progress)
}

// createWithProgress performs a full backup: encrypted binary backup + text
// export, downloads both, verifies them and records metadata.
func (s *Service) createWithProgress(ctx context.Context, deviceID, reason, jobID string, progress func(stage, msg string)) (Backup, error) {
	stage := func(name, msg string) {
		if progress != nil {
			progress(name, msg)
		}
	}
	stage("preflight", "checking device")
	d, err := s.devices.Get(ctx, deviceID)
	if err != nil {
		return Backup{}, err
	}
	if err := s.devices.EnsureOperable(d); err != nil {
		return Backup{}, err
	}
	info, _ := s.devices.GetInfo(ctx, deviceID)

	client, cleanup, err := s.devices.Dial(ctx, deviceID)
	if err != nil {
		return Backup{}, err
	}
	defer cleanup()

	base, err := backupBaseName()
	if err != nil {
		return Backup{}, err
	}
	password, err := backupPassword()
	if err != nil {
		return Backup{}, err
	}
	backupID, err := database.NewID()
	if err != nil {
		return Backup{}, err
	}
	created := time.Now().UTC()
	dirName := fmt.Sprintf("%s_%s", created.Format("2006-01-02_150405"), base[4:12])
	relDir := filepath.Join(deviceID, dirName)
	absDir, err := s.safeDir(relDir)
	if err != nil {
		return Backup{}, err
	}
	if err := os.MkdirAll(absDir, 0o750); err != nil {
		return Backup{}, fmt.Errorf("create backup directory: %w", err)
	}

	result := Backup{
		ID: backupID, DeviceID: deviceID, DeviceName: d.Name, Kind: "binary",
		Reason: reason, JobID: jobID, CreatedAt: created.Unix(),
		ROSVersion: info.ROSVersion, RouterbootVersion: info.RouterbootCurrent,
		Model: info.Model, Serial: info.Serial, Identity: info.Identity,
	}

	fail := func(cause error) (Backup, error) {
		result.Result = "failed"
		result.Error = truncate(cause.Error(), 500)
		_ = s.insertBackup(ctx, result, nil)
		s.audit.Log(ctx, "backup", "backup.create", deviceID, "failure", "",
			map[string]string{"reason": reason, "error": result.Error})
		return result, cause
	}

	// Binary backup
	stage("backup_binary", "creating encrypted binary backup")
	if err := client.BackupSave(ctx, base, password); err != nil {
		return fail(fmt.Errorf("create binary backup: %w", err))
	}
	binaryName := base + ".backup"
	if _, err := client.WaitFile(ctx, binaryName, 60*time.Second); err != nil {
		return fail(fmt.Errorf("binary backup file: %w", err))
	}
	stage("backup_export", "creating text export")
	if err := client.ExportSave(ctx, base); err != nil {
		return fail(fmt.Errorf("create text export: %w", err))
	}
	exportName := base + ".rsc"
	if _, err := client.WaitFile(ctx, exportName, 60*time.Second); err != nil {
		return fail(fmt.Errorf("text export file: %w", err))
	}

	stage("download", "downloading files")
	binaryPath := filepath.Join(absDir, "config.backup")
	bSize, bSHA, err := s.downloadToFile(ctx, client, binaryName, binaryPath)
	if err != nil {
		return fail(fmt.Errorf("download binary backup: %w", err))
	}
	exportPath := filepath.Join(absDir, "config.rsc")
	eSize, eSHA, err := s.downloadToFile(ctx, client, exportName, exportPath)
	if err != nil {
		return fail(fmt.Errorf("download text export: %w", err))
	}

	stage("snapshot", "storing configuration snapshot")
	content, err := os.ReadFile(exportPath)
	if err != nil {
		return fail(err)
	}
	if len(content) > 10<<20 {
		return fail(errors.New("text export is larger than 10 MiB"))
	}
	snapshotID, err := database.NewID()
	if err != nil {
		return fail(err)
	}
	now := time.Now().Unix()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO config_snapshots
		(id, device_id, backup_id, content, size, sha256, reason, created_at)
		VALUES (?,?,?,?,?,?,?,?)`,
		snapshotID, deviceID, backupID, string(content), len(content), eSHA, reason, now); err != nil {
		return fail(err)
	}
	snapshotIDForJSON := snapshotID
	encPassword, err := s.keyring.EncryptString(password)
	if err != nil {
		return fail(err)
	}
	result.Size = bSize + eSize
	result.SHA256 = bSHA
	result.SnapshotID = snapshotIDForJSON
	result.SnapshotSize = int64(len(content))
	// The row is inserted below with an explicit result column, so the success
	// marker has to be set here: the column default is never applied.
	result.Result = "success"

	meta := metadata{
		DeviceID: d.ID, DeviceName: d.Name, Host: d.Host, Identity: info.Identity,
		Model: info.Model, Serial: info.Serial, ROSVersion: info.ROSVersion,
		RouterbootVersion: info.RouterbootCurrent, CreatedAt: created.Format(time.RFC3339),
		Reason: reason, Result: "success", BinarySize: bSize, BinarySHA256: bSHA,
		ExportSize: eSize, ExportSHA256: eSHA,
	}
	if err := writeJSONAtomic(filepath.Join(absDir, "metadata.json"), meta); err != nil {
		return fail(err)
	}
	result.Path = relDir
	if err := s.insertBackup(ctx, result, encPassword); err != nil {
		return fail(err)
	}

	// Only now remove temporary files from the router.
	stage("cleanup", "removing temporary files from the device")
	if err := client.RemoveFiles(ctx, binaryName, exportName); err != nil {
		s.logger.Warn("remove temporary files", "device", deviceID, "error", err)
	}
	stage("done", "backup completed")
	s.audit.Log(ctx, "backup", "backup.create", deviceID, "success", "",
		map[string]string{"backup_id": backupID, "reason": reason, "size": fmt.Sprint(result.Size)})
	s.events.Publish("backup", map[string]any{"device_id": deviceID, "backup_id": backupID})
	return result, nil
}

type metadata struct {
	DeviceID          string `json:"device_id"`
	DeviceName        string `json:"device_name"`
	Host              string `json:"host"`
	Identity          string `json:"identity"`
	Model             string `json:"model"`
	Serial            string `json:"serial"`
	ROSVersion        string `json:"ros_version"`
	RouterbootVersion string `json:"routerboot_version"`
	CreatedAt         string `json:"created_at"`
	Reason            string `json:"reason"`
	Result            string `json:"result"`
	BinarySize        int64  `json:"binary_size"`
	BinarySHA256      string `json:"binary_sha256"`
	ExportSize        int64  `json:"export_size"`
	ExportSHA256      string `json:"export_sha256"`
}

func (s *Service) insertBackup(ctx context.Context, b Backup, passwordEnc []byte) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO backups
		(id, device_id, kind, reason, job_id, path, size, sha256, password_enc,
		 ros_version, routerboot_version, model, serial, identity, result, error, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		b.ID, b.DeviceID, b.Kind, b.Reason, b.JobID, b.Path, b.Size, b.SHA256, passwordEnc,
		b.ROSVersion, b.RouterbootVersion, b.Model, b.Serial, b.Identity, b.Result, b.Error, b.CreatedAt)
	return err
}

func (s *Service) downloadToFile(ctx context.Context, client *routeros.Client, remoteName, dest string) (int64, string, error) {
	tmp := dest + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return 0, "", err
	}
	hasher := sha256.New()
	n, err := client.DownloadFile(ctx, remoteName, io.MultiWriter(f, hasher))
	if err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return 0, "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return 0, "", err
	}
	if err := f.Close(); err != nil {
		return 0, "", err
	}
	if n <= 0 {
		_ = os.Remove(tmp)
		return 0, "", errors.New("downloaded file is empty")
	}
	if err := os.Rename(tmp, dest); err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(hasher.Sum(nil)), nil
}

// List returns backups, newest first.
func (s *Service) List(ctx context.Context, deviceID string, limit, offset int) ([]Backup, int, error) {
	where := "1=1"
	args := []any{}
	if deviceID != "" {
		where = "b.device_id = ?"
		args = append(args, deviceID)
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM backups b WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b.id, b.device_id, COALESCE(d.name,''), b.kind, b.reason,
		b.job_id, b.path, b.size, b.sha256, b.ros_version, b.routerboot_version, b.model, b.serial,
		b.identity, b.result, b.error, b.created_at, COALESCE(cs.id,''), COALESCE(cs.size,0)
		FROM backups b
		LEFT JOIN devices d ON d.id = b.device_id
		LEFT JOIN config_snapshots cs ON cs.backup_id = b.id
		WHERE `+where+` ORDER BY b.created_at DESC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Backup{}
	for rows.Next() {
		b := Backup{}
		if err := rows.Scan(&b.ID, &b.DeviceID, &b.DeviceName, &b.Kind, &b.Reason, &b.JobID,
			&b.Path, &b.Size, &b.SHA256, &b.ROSVersion, &b.RouterbootVersion, &b.Model, &b.Serial,
			&b.Identity, &b.Result, &b.Error, &b.CreatedAt, &b.SnapshotID, &b.SnapshotSize); err != nil {
			return nil, 0, err
		}
		s.decorateFiles(&b)
		out = append(out, b)
	}
	return out, total, rows.Err()
}

func (s *Service) decorateFiles(b *Backup) {
	if b.Path == "" {
		return
	}
	abs, err := s.safeDir(b.Path)
	if err != nil {
		return
	}
	files := []string{}
	if fi, err := os.Stat(filepath.Join(abs, "config.backup")); err == nil && fi.Size() > 0 {
		files = append(files, "binary")
		b.HasBinary = true
	}
	if fi, err := os.Stat(filepath.Join(abs, "config.rsc")); err == nil && fi.Size() > 0 {
		files = append(files, "export")
		b.HasExport = true
	}
	b.Files = files
}

// Get loads one backup.
func (s *Service) Get(ctx context.Context, id string) (Backup, error) {
	row := s.db.QueryRowContext(ctx, `SELECT b.id, b.device_id, COALESCE(d.name,''), b.kind, b.reason,
		b.job_id, b.path, b.size, b.sha256, b.ros_version, b.routerboot_version, b.model, b.serial,
		b.identity, b.result, b.error, b.created_at, COALESCE(cs.id,''), COALESCE(cs.size,0)
		FROM backups b LEFT JOIN devices d ON d.id = b.device_id
		LEFT JOIN config_snapshots cs ON cs.backup_id = b.id WHERE b.id = ?`, id)
	var b Backup
	err := row.Scan(&b.ID, &b.DeviceID, &b.DeviceName, &b.Kind, &b.Reason, &b.JobID,
		&b.Path, &b.Size, &b.SHA256, &b.ROSVersion, &b.RouterbootVersion, &b.Model, &b.Serial,
		&b.Identity, &b.Result, &b.Error, &b.CreatedAt, &b.SnapshotID, &b.SnapshotSize)
	if database.IsNoRows(err) {
		return Backup{}, ErrNotFound
	}
	if err != nil {
		return Backup{}, err
	}
	s.decorateFiles(&b)
	return b, nil
}

// FilePath returns the absolute path of a backup file for download.
func (s *Service) FilePath(ctx context.Context, id, format string) (string, string, error) {
	b, err := s.Get(ctx, id)
	if err != nil {
		return "", "", err
	}
	if b.Result != "success" {
		return "", "", errors.New("backup did not complete successfully")
	}
	abs, err := s.safeDir(b.Path)
	if err != nil {
		return "", "", err
	}
	var name, mime string
	switch format {
	case "binary", "backup", "":
		name, mime = "config.backup", "application/octet-stream"
	case "export", "rsc":
		name, mime = "config.rsc", "text/plain; charset=utf-8"
	default:
		return "", "", fmt.Errorf("unknown backup format %q", format)
	}
	path := filepath.Join(abs, name)
	if fi, err := os.Stat(path); err != nil || fi.Size() == 0 {
		return "", "", os.ErrNotExist
	}
	return path, mime, nil
}

// Delete removes a backup, its files and its snapshot.
func (s *Service) Delete(ctx context.Context, id string, meta audit.Meta) error {
	b, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if b.Path != "" {
		if abs, err := s.safeDir(b.Path); err == nil {
			if err := os.RemoveAll(abs); err != nil {
				return err
			}
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM config_snapshots WHERE backup_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, id); err != nil {
		return err
	}
	s.audit.Log(ctx, meta.Actor, "backup.delete", b.DeviceID, "success", meta.IP,
		map[string]string{"backup_id": id, "reason": b.Reason})
	return nil
}

// Usage returns total stored bytes and backup count.
// LastSuccess returns the creation time of the newest successful backup, or
// zero when none exists.
func (s *Service) LastSuccess(ctx context.Context) (int64, error) {
	var ts int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(created_at), 0) FROM backups WHERE result = 'success'`).Scan(&ts)
	return ts, err
}

func (s *Service) Usage(ctx context.Context) (int64, int, error) {
	var total int64
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size),0), COUNT(*) FROM backups WHERE result='success'`).
		Scan(&total, &count); err != nil {
		return 0, 0, err
	}
	return total, count, nil
}

func (s *Service) safeDir(rel string) (string, error) {
	clean := filepath.Clean(rel)
	if clean == "." || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", fmt.Errorf("invalid backup path")
	}
	full := filepath.Join(s.dir, clean)
	base := filepath.Clean(s.dir) + string(os.PathSeparator)
	if !strings.HasPrefix(full, base) {
		return "", fmt.Errorf("invalid backup path")
	}
	return full, nil
}

var _ = database.NewID

func backupBaseName() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "ash-" + time.Now().UTC().Format("20060102-150405") + "-" + strings.ToLower(base64.RawURLEncoding.EncodeToString(b)[:6]), nil
}

func backupPassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func stringPayload(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
