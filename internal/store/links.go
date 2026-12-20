package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/sehwan505/purpory/internal/memory"
)

func (s *Store) SaveLink(ctx context.Context, projectID, fromKey, toKey, relation string) (memory.Link, error) {
	var link memory.Link
	err := s.withWriteTx(ctx, "save link", func(conn *sql.Conn) error {
		var err error
		link, err = saveLink(ctx, conn, projectID, fromKey, toKey, relation)
		return err
	})
	if err != nil {
		return memory.Link{}, err
	}
	return link, nil
}

func saveLink(ctx context.Context, database databaseRunner, projectID, fromKey, toKey, relation string) (memory.Link, error) {
	link, err := memory.ValidateLink(fromKey, toKey, relation)
	if err != nil {
		return memory.Link{}, err
	}
	for _, key := range []string{link.FromKey, link.ToKey} {
		var exists int
		if err := database.QueryRowContext(ctx, `SELECT count(*) FROM memories WHERE project_id = ? AND key = ?`, projectID, key).Scan(&exists); err != nil {
			return memory.Link{}, fmt.Errorf("save link: check memory %q: %w", key, err)
		}
		if exists == 0 {
			return memory.Link{}, fmt.Errorf("save link: memory %q: %w", key, sql.ErrNoRows)
		}
	}
	if _, err := database.ExecContext(ctx, `
		INSERT INTO memory_links (project_id, from_key, to_key, relation)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(project_id, from_key, to_key, relation) DO NOTHING
	`, projectID, link.FromKey, link.ToKey, link.Relation); err != nil {
		return memory.Link{}, fmt.Errorf("save link: %w", err)
	}
	var created int64
	if err := database.QueryRowContext(ctx, `
		SELECT created_at FROM memory_links WHERE project_id = ? AND from_key = ? AND to_key = ? AND relation = ?
	`, projectID, link.FromKey, link.ToKey, link.Relation).Scan(&created); err != nil {
		return memory.Link{}, fmt.Errorf("save link: load: %w", err)
	}
	link.CreatedAt = time.Unix(created, 0).UTC().Format(time.RFC3339)
	return link, nil
}

func (s *Store) DeleteLink(ctx context.Context, projectID, fromKey, toKey, relation string) (bool, error) {
	from, err := memory.ValidateKey(fromKey)
	if err != nil {
		return false, err
	}
	to, err := memory.ValidateKey(toKey)
	if err != nil {
		return false, err
	}
	relation = strings.TrimSpace(relation)
	var result sql.Result
	if relation == "" {
		result, err = s.db.ExecContext(ctx, `
			DELETE FROM memory_links WHERE project_id = ? AND from_key = ? AND to_key = ?
		`, projectID, from, to)
	} else {
		result, err = s.db.ExecContext(ctx, `
			DELETE FROM memory_links WHERE project_id = ? AND from_key = ? AND to_key = ? AND relation = ?
		`, projectID, from, to, relation)
	}
	if err != nil {
		return false, fmt.Errorf("delete link: %w", err)
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete link: result: %w", err)
	}
	return removed > 0, nil
}

func (s *Store) Links(ctx context.Context, projectID, key string) ([]memory.Link, error) {
	key = strings.TrimSpace(key)
	query := `SELECT from_key, to_key, relation, created_at FROM memory_links WHERE project_id = ?`
	args := []any{projectID}
	if key != "" {
		validated, err := memory.ValidateKey(key)
		if err != nil {
			return nil, err
		}
		query += ` AND (from_key = ? OR to_key = ?)`
		args = append(args, validated, validated)
	}
	query += ` ORDER BY from_key, to_key, relation`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	defer rows.Close()
	links := []memory.Link{}
	for rows.Next() {
		var item memory.Link
		var created int64
		if err := rows.Scan(&item.FromKey, &item.ToKey, &item.Relation, &created); err != nil {
			return nil, fmt.Errorf("list links: scan: %w", err)
		}
		item.CreatedAt = time.Unix(created, 0).UTC().Format(time.RFC3339)
		links = append(links, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	return links, nil
}

func deleteMemoryLinks(ctx context.Context, database databaseRunner, projectID, key string) error {
	if _, err := database.ExecContext(ctx, `
		DELETE FROM memory_links WHERE project_id = ? AND (from_key = ? OR to_key = ?)
	`, projectID, key, key); err != nil {
		return fmt.Errorf("delete memory: links: %w", err)
	}
	return nil
}
