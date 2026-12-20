package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/sehwan505/purpory/internal/project"
)

const defaultProjectSetting = "default.project"

func (s *Store) SaveProject(ctx context.Context, value project.Project) error {
	id, err := project.ValidateID(value.ID)
	if err != nil {
		return fmt.Errorf("save project: %w", err)
	}
	name := strings.TrimSpace(value.Name)
	if name == "" {
		name = id
	}
	description := strings.TrimSpace(value.Description)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO projects (id, name, root, description, registered) VALUES (?, ?, '', ?, 1)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			description = excluded.description,
			registered = 1,
			updated_at = unixepoch()
	`, id, name, description)
	if err != nil {
		return fmt.Errorf("save project: %w", err)
	}
	return nil
}

func (s *Store) Project(ctx context.Context, id string) (project.Project, error) {
	var value project.Project
	err := s.db.QueryRowContext(ctx,
		"SELECT id, name, description FROM projects WHERE id = ? AND registered = 1", strings.TrimSpace(id),
	).Scan(&value.ID, &value.Name, &value.Description)
	if err != nil {
		return project.Project{}, fmt.Errorf("load project: %w", err)
	}
	return value, nil
}

func (s *Store) Projects(ctx context.Context) ([]project.Project, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name, description FROM projects WHERE registered = 1 ORDER BY updated_at DESC, created_at DESC, id")
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()
	values := []project.Project{}
	for rows.Next() {
		var value project.Project
		if err := rows.Scan(&value.ID, &value.Name, &value.Description); err != nil {
			return nil, fmt.Errorf("list projects: scan: %w", err)
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// RemoveProject soft-unregisters a project (registered = 0) and clears
// default.project if it pointed to that ID. Stored memories and history are
// preserved and become available again if the same ID is re-added later.
func (s *Store) RemoveProject(ctx context.Context, id string) (bool, error) {
	id = strings.TrimSpace(id)
	var changed int64
	err := s.withWriteTx(ctx, "remove project", func(conn *sql.Conn) error {
		result, err := conn.ExecContext(ctx, "UPDATE projects SET registered = 0, updated_at = unixepoch() WHERE id = ? AND registered = 1", id)
		if err != nil {
			return fmt.Errorf("remove project: %w", err)
		}
		changed, err = result.RowsAffected()
		if err != nil {
			return fmt.Errorf("remove project: result: %w", err)
		}
		if changed > 0 {
			if _, err := conn.ExecContext(ctx, "DELETE FROM settings WHERE key = ? AND value = ?", defaultProjectSetting, id); err != nil {
				return fmt.Errorf("remove project: clear default: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return changed > 0, nil
}

func (s *Store) DefaultProject(ctx context.Context) (string, error) {
	value, found, err := s.Setting(ctx, defaultProjectSetting)
	if err != nil || !found {
		return "", err
	}
	return value, nil
}

func (s *Store) SetDefaultProject(ctx context.Context, id string) (project.Project, error) {
	selected, err := s.Project(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return project.Project{}, fmt.Errorf("%w: %s", project.ErrNotRegistered, strings.TrimSpace(id))
	}
	if err != nil {
		return project.Project{}, err
	}
	if err := s.SaveSetting(ctx, defaultProjectSetting, selected.ID); err != nil {
		return project.Project{}, err
	}
	return selected, nil
}

func (s *Store) ResolveProject(ctx context.Context, explicitID string) (project.Project, error) {
	if id := strings.TrimSpace(explicitID); id != "" {
		value, err := s.Project(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return project.Project{}, fmt.Errorf("%w: %s", project.ErrNotRegistered, id)
		}
		return value, err
	}
	defaultID, err := s.DefaultProject(ctx)
	if err != nil {
		return project.Project{}, err
	}
	if defaultID != "" {
		value, err := s.Project(ctx, defaultID)
		if errors.Is(err, sql.ErrNoRows) {
			return project.Project{}, fmt.Errorf("default project %q: %w", defaultID, project.ErrNotRegistered)
		}
		if err != nil {
			return project.Project{}, err
		}
		return value, nil
	}
	registered, err := s.Projects(ctx)
	if err != nil {
		return project.Project{}, err
	}
	switch len(registered) {
	case 0:
		return project.Project{}, fmt.Errorf("%w: run `purpory project add <ID>`", project.ErrNotRegistered)
	case 1:
		return registered[0], nil
	default:
		return project.Project{}, project.ErrAmbiguous
	}
}
