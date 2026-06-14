package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mase/mase-server/internal/model"
	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS apps (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	repo_url TEXT NOT NULL,
	branch TEXT NOT NULL DEFAULT 'main',
	build_command TEXT NOT NULL DEFAULT '',
	start_command TEXT NOT NULL DEFAULT '',
	port INTEGER NOT NULL DEFAULT 0,
	allocated_port INTEGER NOT NULL DEFAULT 0,
	env_vars TEXT NOT NULL DEFAULT '{}',
	status TEXT NOT NULL DEFAULT 'registered',
	local_path TEXT NOT NULL DEFAULT '',
	working_dir TEXT NOT NULL DEFAULT '',
	subdomain TEXT NOT NULL DEFAULT '',
	proxy_path TEXT NOT NULL DEFAULT '',
	github_token TEXT NOT NULL DEFAULT '',
	auto_redeploy INTEGER NOT NULL DEFAULT 0,
	poll_interval_sec INTEGER NOT NULL DEFAULT 60,
	last_remote_sha TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	_, _ = s.db.Exec(`ALTER TABLE apps ADD COLUMN subdomain TEXT NOT NULL DEFAULT ''`)
	return nil
}

func (s *Store) SubdomainInUse(ctx context.Context, subdomain, excludeID string) (bool, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT COUNT(1) FROM apps WHERE subdomain = ? AND id != ?`, subdomain, excludeID)
	var count int
	if err := row.Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Store) Create(ctx context.Context, app *model.App) error {
	envJSON, err := json.Marshal(app.EnvVars)
	if err != nil {
		return err
	}

	_, err = s.db.ExecContext(ctx, `
INSERT INTO apps (
	id, name, repo_url, branch, build_command, start_command, port, allocated_port,
	env_vars, status, local_path, working_dir, subdomain, proxy_path, github_token,
	auto_redeploy, poll_interval_sec, last_remote_sha, last_error, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		app.ID, app.Name, app.RepoURL, app.Branch, app.BuildCommand, app.StartCommand,
		app.Port, app.AllocatedPort, string(envJSON), string(app.Status),
		app.LocalPath, app.WorkingDir, app.Subdomain, app.ProxyPath, app.GitHubToken,
		boolToInt(app.AutoRedeploy), app.PollIntervalSec, app.LastRemoteSHA, app.LastError,
		app.CreatedAt.UTC().Format(time.RFC3339), app.UpdatedAt.UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) Update(ctx context.Context, app *model.App) error {
	envJSON, err := json.Marshal(app.EnvVars)
	if err != nil {
		return err
	}

	app.UpdatedAt = time.Now().UTC()
	_, err = s.db.ExecContext(ctx, `
UPDATE apps SET
	name = ?, repo_url = ?, branch = ?, build_command = ?, start_command = ?,
	port = ?, allocated_port = ?, env_vars = ?, status = ?, local_path = ?,
	working_dir = ?, subdomain = ?, proxy_path = ?, github_token = ?, auto_redeploy = ?,
	poll_interval_sec = ?, last_remote_sha = ?, last_error = ?, updated_at = ?
WHERE id = ?`,
		app.Name, app.RepoURL, app.Branch, app.BuildCommand, app.StartCommand,
		app.Port, app.AllocatedPort, string(envJSON), string(app.Status),
		app.LocalPath, app.WorkingDir, app.Subdomain, app.ProxyPath, app.GitHubToken,
		boolToInt(app.AutoRedeploy), app.PollIntervalSec, app.LastRemoteSHA, app.LastError,
		app.UpdatedAt.UTC().Format(time.RFC3339), app.ID,
	)
	return err
}

func (s *Store) Delete(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM apps WHERE id = ?`, id)
	return err
}

func (s *Store) Get(ctx context.Context, id string) (*model.App, error) {
	row := s.db.QueryRowContext(ctx, `SELECT
	id, name, repo_url, branch, build_command, start_command, port, allocated_port,
	env_vars, status, local_path, working_dir, subdomain, proxy_path, github_token,
	auto_redeploy, poll_interval_sec, last_remote_sha, last_error, created_at, updated_at
FROM apps WHERE id = ?`, id)
	return scanApp(row)
}

func (s *Store) List(ctx context.Context) ([]model.App, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT
	id, name, repo_url, branch, build_command, start_command, port, allocated_port,
	env_vars, status, local_path, working_dir, subdomain, proxy_path, github_token,
	auto_redeploy, poll_interval_sec, last_remote_sha, last_error, created_at, updated_at
FROM apps ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var apps []model.App
	for rows.Next() {
		app, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		apps = append(apps, *app)
	}
	return apps, rows.Err()
}

func (s *Store) ListRunning(ctx context.Context) ([]model.App, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT
	id, name, repo_url, branch, build_command, start_command, port, allocated_port,
	env_vars, status, local_path, working_dir, subdomain, proxy_path, github_token,
	auto_redeploy, poll_interval_sec, last_remote_sha, last_error, created_at, updated_at
FROM apps WHERE status = 'running'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var apps []model.App
	for rows.Next() {
		app, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		apps = append(apps, *app)
	}
	return apps, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanApp(row rowScanner) (*model.App, error) {
	var app model.App
	var envJSON, status, createdAt, updatedAt string
	var autoRedeploy int

	err := row.Scan(
		&app.ID, &app.Name, &app.RepoURL, &app.Branch, &app.BuildCommand, &app.StartCommand,
		&app.Port, &app.AllocatedPort, &envJSON, &status, &app.LocalPath, &app.WorkingDir,
		&app.Subdomain, &app.ProxyPath, &app.GitHubToken, &autoRedeploy, &app.PollIntervalSec,
		&app.LastRemoteSHA, &app.LastError, &createdAt, &updatedAt,
	)
	if err != nil {
		return nil, err
	}

	app.Status = model.AppStatus(status)
	app.AutoRedeploy = autoRedeploy == 1
	app.EnvVars = map[string]string{}
	if envJSON != "" {
		_ = json.Unmarshal([]byte(envJSON), &app.EnvVars)
	}
	if app.EnvVars == nil {
		app.EnvVars = map[string]string{}
	}

	app.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
	app.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAt)
	return &app, nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
