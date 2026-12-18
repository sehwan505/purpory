// Package store persists Purpory data in the user-global SQLite database.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Store struct {
	db   *sql.DB
	path string
}

type SaveResult struct {
	Action      string   `json:"action"`
	VersionID   int64    `json:"versionId"`
	SimilarKeys []string `json:"similarKeys,omitempty"`
}

func DefaultPath() (string, error) {
	if configured := strings.TrimSpace(os.Getenv("PURPORY_DATABASE")); configured != "" {
		return configured, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("database path: %w", err)
	}
	return filepath.Join(home, ".purpory", "purpory.db"), nil
}

func Open(ctx context.Context, path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("open store: path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("open store: create directory: %w", err)
	}

	db, err := openSQLite(path, "rwc")
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	store := &Store{db: db, path: path}
	if err := store.configure(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if err := store.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func OpenReadOnly(ctx context.Context, path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("open store read-only: path is empty")
	}
	db, err := openSQLite(path, "ro")
	if err != nil {
		return nil, fmt.Errorf("open store read-only: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open store read-only: %w", err)
	}
	return &Store{db: db}, nil
}

func openSQLite(path, mode string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	uriPath := filepath.ToSlash(absolute)
	if filepath.VolumeName(absolute) != "" && !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	options := url.Values{"mode": {mode}, "_pragma": {"busy_timeout(5000)"}}
	if mode != "ro" {
		options.Add("_pragma", "foreign_keys(ON)")
		options.Add("_pragma", "synchronous(NORMAL)")
	}
	uri := (&url.URL{Scheme: "file", Path: uriPath, RawQuery: options.Encode()}).String()
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func escapeLike(value string) string {
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "%", "\\%")
	return strings.ReplaceAll(value, "_", "\\_")
}

func (s *Store) configure(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		var mode string
		err := s.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode)
		if err == nil && mode != "wal" {
			err = s.db.QueryRowContext(ctx, "PRAGMA journal_mode = WAL").Scan(&mode)
		}
		if err == nil {
			if mode != "wal" {
				return fmt.Errorf("open store: expected sqlite journal mode wal, got %q", mode)
			}
			return nil
		}
		var busy *sqlite.Error
		if !errors.As(err, &busy) || busy.Code()&0xff != sqlite3.SQLITE_BUSY {
			return fmt.Errorf("open store: configure sqlite: %w", err)
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("open store: configure sqlite: %w", errors.Join(ctx.Err(), err))
		case <-timer.C:
		}
	}
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at INTEGER NOT NULL DEFAULT (unixepoch())
		) STRICT
	`); err != nil {
		return fmt.Errorf("migrate store: initialize: %w", err)
	}

	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("migrate store: read migrations: %w", err)
	}
	for _, entry := range entries {
		versionText, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			return fmt.Errorf("migrate store: invalid filename %q", entry.Name())
		}
		version, err := strconv.Atoi(versionText)
		if err != nil {
			return fmt.Errorf("migrate store: invalid filename %q", entry.Name())
		}
		var applied bool
		if err := s.db.QueryRowContext(ctx,
			"SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = ?)", version,
		).Scan(&applied); err != nil {
			return fmt.Errorf("migrate store: check version %d: %w", version, err)
		}
		if applied {
			continue
		}
		script, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return fmt.Errorf("migrate store: read version %d: %w", version, err)
		}
		if err := s.applyMigration(ctx, version, string(script)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, version int, script string) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migrate store: begin version %d: %w", version, err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("migrate store: begin version %d: %w", version, err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")

	var applied bool
	if err := conn.QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = ?)", version,
	).Scan(&applied); err != nil {
		return fmt.Errorf("migrate store: recheck version %d: %w", version, err)
	}
	if applied {
		return nil
	}
	if version == 27 {
		var populated bool
		if err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM projects) OR EXISTS(SELECT 1 FROM settings) OR EXISTS(SELECT 1 FROM provider_credentials)").Scan(&populated); err != nil {
			return fmt.Errorf("migrate store: check backup for version 27: %w", err)
		}
		if populated {
			if err := s.backupBeforeMigration27(ctx); err != nil {
				return err
			}
		}
	}
	if _, err := conn.ExecContext(ctx, script); err != nil {
		return fmt.Errorf("migrate store: apply version %d: %w", version, err)
	}
	if _, err := conn.ExecContext(ctx,
		"INSERT INTO schema_migrations(version) VALUES (?)", version,
	); err != nil {
		return fmt.Errorf("migrate store: record version %d: %w", version, err)
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("migrate store: commit version %d: %w", version, err)
	}
	return nil
}

func (s *Store) backupBeforeMigration27(ctx context.Context) error {
	// VACUUM INTO needs a separate connection while the migration holds the write lock.
	db, err := openSQLite(s.path, "rw")
	if err != nil {
		return fmt.Errorf("open store for migration backup: %w", err)
	}
	defer db.Close()
	backup, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".before-027-*.bak")
	if err != nil {
		return fmt.Errorf("create migration backup: %w", err)
	}
	if err := backup.Close(); err != nil {
		_ = os.Remove(backup.Name())
		return fmt.Errorf("close migration backup: %w", err)
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", backup.Name()); err != nil {
		_ = os.Remove(backup.Name())
		return fmt.Errorf("backup store before migration 27: %w", err)
	}
	return nil
}
