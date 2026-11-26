package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	// Embed the IANA time zone database so schedules keep working in a
	// minimal container image that ships without /usr/share/zoneinfo.
	_ "time/tzdata"

	"golang.org/x/term"

	"github.com/ashtik/ashtik-manager/internal/app"
	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/auth"
	"github.com/ashtik/ashtik-manager/internal/config"
	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/version"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration error:", err)
		os.Exit(2)
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	args := os.Args[2:]

	var runErr error
	switch cmd {
	case "serve":
		runErr = runServe(cfg, logger)
	case "version", "--version", "-v":
		info := version.Info()
		fmt.Printf("AshTik Manager %s (commit %s, built %s, %s)\n", info.Version, info.Commit, info.BuildDate, info.GoVersion)
	case "migrate":
		runErr = runMigrate(cfg, logger)
	case "admin":
		runErr = runAdmin(cfg, logger, args)
	case "db":
		runErr = runDB(cfg, logger, args)
	case "crypto":
		runErr = runCrypto(cfg, logger, args)
	case "healthcheck":
		runErr = runHealthcheck(cfg)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}
	if runErr != nil {
		fmt.Fprintln(os.Stderr, "error:", runErr)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`AshTik Manager - MikroTik RouterOS 7 management

Usage:
  ashtik serve                         start the web service (default)
  ashtik version                       print build information
  ashtik migrate                       apply database migrations and exit
  ashtik healthcheck                   check the local /healthz endpoint
  ashtik admin reset-password          reset the administrator password
  ashtik admin setup-token             show the pending initial setup token
  ashtik db backup --out FILE          create a consistent SQLite backup
  ashtik crypto rotate-key --new-key-file FILE
                                       re-encrypt stored secrets with a new key

The administrator password is read from ASHTIK_NEW_PASSWORD or prompted on a
terminal; it is never accepted as a command-line argument.
`)
}

func runServe(cfg config.Config, logger *slog.Logger) error {
	application, err := app.New(cfg, logger)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Info("starting AshTik Manager", "version", version.Info().Version,
		"addr", cfg.Addr, "data_dir", cfg.DataDir)
	return application.Run(ctx)
}

func runMigrate(cfg config.Config, logger *slog.Logger) error {
	application, err := app.New(cfg, logger)
	if err != nil {
		return err
	}
	defer application.DB().Close()
	fmt.Println("database is up to date")
	return nil
}

func openDB(cfg config.Config) (*database.DB, error) {
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return database.Open(ctx, cfg.DBPath)
}

func runAdmin(cfg config.Config, logger *slog.Logger, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: ashtik admin reset-password | setup-token")
	}
	switch args[0] {
	case "reset-password":
		fs := flag.NewFlagSet("reset-password", flag.ExitOnError)
		username := fs.String("username", "", "administrator username (default: the existing account)")
		_ = fs.Parse(args[1:])
		return resetPassword(cfg, logger, *username)
	case "setup-token":
		return showSetupToken(cfg)
	default:
		return fmt.Errorf("unknown admin command %q", args[0])
	}
}

func resetPassword(cfg config.Config, logger *slog.Logger, username string) error {
	db, err := openDB(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()

	if username == "" {
		if err := db.QueryRowContext(ctx, `SELECT username FROM users ORDER BY id LIMIT 1`).Scan(&username); err != nil {
			return fmt.Errorf("no administrator account exists: %w", err)
		}
	}
	var userID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&userID); err != nil {
		return fmt.Errorf("user %q not found: %w", username, err)
	}
	password, err := readNewPassword()
	if err != nil {
		return err
	}
	if err := auth.ValidatePassword(password); err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	if _, err := db.ExecContext(ctx, `UPDATE users SET password_hash = ?, password_changed_at = ?, updated_at = ? WHERE id = ?`,
		hash, now, now, userID); err != nil {
		return err
	}
	res, err := db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	audit.New(db, logger).Log(ctx, "cli", "auth.password.reset", username, "success", "local", nil)
	fmt.Printf("password updated for %q; %d session(s) revoked\n", username, n)
	return nil
}

func readNewPassword() (string, error) {
	if env := os.Getenv("ASHTIK_NEW_PASSWORD"); env != "" {
		return env, nil
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Print("New administrator password: ")
		first, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return "", err
		}
		fmt.Print("Repeat password: ")
		second, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return "", err
		}
		if string(first) != string(second) {
			return "", errors.New("passwords do not match")
		}
		return string(first), nil
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func showSetupToken(cfg config.Config) error {
	db, err := openDB(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	var users int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		return err
	}
	if users > 0 {
		if cfg.SetupTokenFile != "" {
			_ = os.Remove(cfg.SetupTokenFile)
		}
		fmt.Println("setup is already complete")
		return nil
	}
	token := cfg.SetupToken
	if token == "" {
		data, err := os.ReadFile(cfg.SetupTokenFile)
		if err != nil {
			// Create it exactly as the server would.
			buf := make([]byte, 24)
			if _, err := rand.Read(buf); err != nil {
				return err
			}
			token = base64.RawURLEncoding.EncodeToString(buf)
			if err := os.MkdirAll(filepath.Dir(cfg.SetupTokenFile), 0o750); err != nil {
				return err
			}
			if err := os.WriteFile(cfg.SetupTokenFile, []byte(token+"\n"), 0o600); err != nil {
				return err
			}
		} else {
			token = strings.TrimSpace(string(data))
		}
	}
	fmt.Printf("Setup token: %s\n", token)
	fmt.Printf("Token file:  %s\n", cfg.SetupTokenFile)
	return nil
}

func runDB(cfg config.Config, logger *slog.Logger, args []string) error {
	if len(args) == 0 || args[0] != "backup" {
		return errors.New("usage: ashtik db backup --out FILE")
	}
	fs := flag.NewFlagSet("db backup", flag.ExitOnError)
	out := fs.String("out", "", "destination file")
	_ = fs.Parse(args[1:])
	if *out == "" {
		return errors.New("--out is required")
	}
	db, err := openDB(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := db.BackupTo(ctx, *out); err != nil {
		return err
	}
	audit.New(db, logger).Log(ctx, "cli", "database.backup", *out, "success", "local", nil)
	fmt.Printf("database backup written to %s\n", *out)
	return nil
}

func runCrypto(cfg config.Config, logger *slog.Logger, args []string) error {
	if len(args) == 0 || args[0] != "rotate-key" {
		return errors.New("usage: ashtik crypto rotate-key --new-key-file FILE")
	}
	fs := flag.NewFlagSet("rotate-key", flag.ExitOnError)
	newKeyFile := fs.String("new-key-file", "", "file containing the new 32-byte key (raw, hex or base64)")
	_ = fs.Parse(args[1:])
	if *newKeyFile == "" {
		return errors.New("--new-key-file is required")
	}
	if cfg.MasterKey != "" {
		return errors.New("rotation is only supported when the master key is stored in a file (ASHTIK_MASTER_KEY_FILE), not in an environment variable")
	}
	oldKeyring, err := crypto.Load(cfg.MasterKeyPath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(*newKeyFile)
	if err != nil {
		return err
	}
	newKey, err := crypto.ParseKey(string(data))
	if err != nil {
		return err
	}
	newKeyring, err := crypto.FromKey(newKey)
	if err != nil {
		return err
	}
	db, err := openDB(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	if err := verifyOldKey(ctx, db, oldKeyring); err != nil {
		return err
	}

	// Remove the old key file only after the database commit; keep a backup.
	keyBackup := cfg.MasterKeyPath + ".previous"
	oldData, _ := os.ReadFile(cfg.MasterKeyPath)
	if err := os.WriteFile(keyBackup, oldData, 0o600); err != nil {
		return fmt.Errorf("backup old key: %w", err)
	}

	if err := rotateSecrets(ctx, db, oldKeyring, newKeyring); err != nil {
		return err
	}
	if err := crypto.WriteKeyFile(cfg.MasterKeyPath, newKey); err != nil {
		return fmt.Errorf("database re-encrypted but the key file could not be written: %w; previous key saved at %s", err, keyBackup)
	}
	fmt.Printf("master key rotated; previous key saved at %s (delete it after verifying access)\n", keyBackup)
	audit.New(db, logger).Log(ctx, "cli", "crypto.rotate_key", "master-key", "success", "local", nil)
	return nil
}

func verifyOldKey(ctx context.Context, db *database.DB, keyring *crypto.Keyring) error {
	var value string
	if err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'crypto.verifier'`).Scan(&value); err != nil {
		return fmt.Errorf("read key verifier: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return err
	}
	plain, err := keyring.DecryptString(raw)
	if err != nil || plain != "ashtik-manager-key-verifier-v1" {
		return errors.New("the current master key does not match the database")
	}
	return nil
}

// rotateSecrets re-encrypts every stored secret with the new key inside a
// single transaction. The old key file is only replaced after a successful
// commit.
func rotateSecrets(ctx context.Context, db *database.DB, oldK, newK *crypto.Keyring) error {
	return db.Tx(ctx, func(tx *sql.Tx) error {
		type row struct {
			id  string
			enc []byte
		}
		reencrypt := func(table, idColumn string) error {
			rows, err := tx.QueryContext(ctx, `SELECT `+idColumn+`, password_enc FROM device_credentials`)
			if table == "notification_channels" {
				rows, err = tx.QueryContext(ctx, `SELECT `+idColumn+`, config_enc FROM notification_channels`)
			}
			if table == "backups" {
				rows, err = tx.QueryContext(ctx, `SELECT `+idColumn+`, password_enc FROM backups WHERE password_enc IS NOT NULL`)
			}
			if err != nil {
				return err
			}
			var list []row
			for rows.Next() {
				var r row
				if err := rows.Scan(&r.id, &r.enc); err != nil {
					rows.Close()
					return err
				}
				list = append(list, r)
			}
			rows.Close()
			for _, r := range list {
				if len(r.enc) == 0 {
					continue
				}
				plain, err := oldK.Decrypt(r.enc)
				if err != nil {
					return fmt.Errorf("decrypt %s %s: %w", table, r.id, err)
				}
				enc, err := newK.Encrypt(plain)
				if err != nil {
					return err
				}
				column := "password_enc"
				if table == "notification_channels" {
					column = "config_enc"
				}
				if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET `+column+` = ? WHERE `+idColumn+` = ?`, enc, r.id); err != nil {
					return err
				}
			}
			return nil
		}
		if err := reencrypt("device_credentials", "device_id"); err != nil {
			return err
		}
		if err := reencrypt("notification_channels", "id"); err != nil {
			return err
		}
		if err := reencrypt("backups", "id"); err != nil {
			return err
		}
		enc, err := newK.EncryptString("ashtik-manager-key-verifier-v1")
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE settings SET value = ?, updated_at = ? WHERE key = 'crypto.verifier'`,
			base64.StdEncoding.EncodeToString(enc), time.Now().Unix()); err != nil {
			return err
		}
		return nil
	})
}

func runHealthcheck(cfg config.Config) error {
	addr := cfg.Addr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	if host, port, err := net.SplitHostPort(addr); err == nil {
		if host == "" || host == "0.0.0.0" || host == "::" {
			addr = net.JoinHostPort("127.0.0.1", port)
		}
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned %d", resp.StatusCode)
	}
	return nil
}
