package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/memory"
)

type SaveOptions struct {
	Force     bool
	PinSet    bool
	Pinned    bool
	StatusSet bool
	Status    memory.Status
}

type pinnedMemoryError struct {
	key string
}

func (e pinnedMemoryError) Error() string {
	return fmt.Sprintf("memory %q is pinned; pass --force to modify, unpin, or delete", e.key)
}

func (e pinnedMemoryError) Unwrap() error {
	return memory.ErrPinned
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func blocksPinnedMutation(currentPinned bool, currentStatus memory.Status, opts SaveOptions, contentChanged bool) bool {
	if !currentPinned || opts.Force {
		return false
	}
	if contentChanged {
		return true
	}
	if opts.PinSet && !opts.Pinned {
		return true
	}
	if opts.StatusSet && opts.Status == memory.StatusDraft && currentStatus != memory.StatusDraft {
		return true
	}
	return false
}

func nextUpdatedSeq(ctx context.Context, database databaseRunner, projectID string) (int64, error) {
	var next int64
	if err := database.QueryRowContext(ctx,
		"SELECT COALESCE(MAX(updated_seq), 0) + 1 FROM memories WHERE project_id = ?",
		projectID,
	).Scan(&next); err != nil {
		return 0, fmt.Errorf("next memory sequence: %w", err)
	}
	return next, nil
}

func (s *Store) SaveMemory(ctx context.Context, value memory.Memory) (SaveResult, error) {
	return s.SaveMemoryWithOptions(ctx, value, SaveOptions{})
}

func (s *Store) SaveMemoryWithOptions(ctx context.Context, value memory.Memory, opts SaveOptions) (SaveResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SaveResult{}, fmt.Errorf("save memory: begin: %w", err)
	}
	defer tx.Rollback()
	result, err := saveMemory(ctx, tx, value, opts)
	if err != nil {
		return SaveResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return SaveResult{}, fmt.Errorf("save memory: commit: %w", err)
	}
	return result, nil
}

func (s *Store) UpdateMemoryMetadata(ctx context.Context, projectID, key string, opts SaveOptions) (SaveResult, error) {
	key, err := memory.ValidateKey(key)
	if err != nil {
		return SaveResult{}, err
	}
	if !opts.PinSet && !opts.StatusSet {
		return SaveResult{}, errors.New("update memory: at least one metadata flag is required")
	}
	if opts.StatusSet {
		status, err := memory.ValidateStatus(opts.Status)
		if err != nil {
			return SaveResult{}, err
		}
		opts.Status = status
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SaveResult{}, fmt.Errorf("update memory: begin: %w", err)
	}
	defer tx.Rollback()
	var pinnedInt int
	var statusRaw string
	err = tx.QueryRowContext(ctx,
		"SELECT pinned, status FROM memories WHERE project_id = ? AND key = ?",
		projectID, key,
	).Scan(&pinnedInt, &statusRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return SaveResult{}, fmt.Errorf("load memory %q: %w", key, sql.ErrNoRows)
	}
	if err != nil {
		return SaveResult{}, fmt.Errorf("update memory: load current: %w", err)
	}
	currentPinned := pinnedInt != 0
	currentStatus := memory.Status(statusRaw)
	if blocksPinnedMutation(currentPinned, currentStatus, opts, false) {
		return SaveResult{}, pinnedMemoryError{key: key}
	}
	nextPinned := currentPinned
	if opts.PinSet {
		nextPinned = opts.Pinned
	}
	nextStatus := currentStatus
	if opts.StatusSet {
		nextStatus = opts.Status
	}
	if nextPinned == currentPinned && nextStatus == currentStatus {
		return SaveResult{Action: "unchanged"}, nil
	}
	bumpTimestamp := nextStatus == memory.StatusVerified && currentStatus != memory.StatusVerified
	if err := updateMemoryMetadataRow(ctx, tx, projectID, key, nextPinned, nextStatus, bumpTimestamp); err != nil {
		return SaveResult{}, fmt.Errorf("update memory: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return SaveResult{}, fmt.Errorf("update memory: commit: %w", err)
	}
	return SaveResult{Action: "updated"}, nil
}

type databaseRunner interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func updateMemoryMetadataRow(ctx context.Context, database databaseRunner, projectID, key string, pinned bool, status memory.Status, bumpTimestamp bool) error {
	if bumpTimestamp {
		nextSeq, err := nextUpdatedSeq(ctx, database, projectID)
		if err != nil {
			return err
		}
		_, err = database.ExecContext(ctx, `
			UPDATE memories
			SET pinned = ?, status = ?, updated_at = unixepoch(), updated_seq = ?
			WHERE project_id = ? AND key = ?
		`, boolToInt(pinned), status, nextSeq, projectID, key)
		return err
	}
	_, err := database.ExecContext(ctx, `
		UPDATE memories
		SET pinned = ?, status = ?
		WHERE project_id = ? AND key = ?
	`, boolToInt(pinned), status, projectID, key)
	return err
}

func saveMemory(ctx context.Context, database databaseRunner, value memory.Memory, opts SaveOptions) (SaveResult, error) {
	status, err := memory.ValidateStatus(value.Status)
	if err != nil {
		return SaveResult{}, err
	}
	value.Status = status
	if opts.StatusSet {
		override, err := memory.ValidateStatus(opts.Status)
		if err != nil {
			return SaveResult{}, err
		}
		opts.Status = override
	}
	var currentHash, currentKind, currentStatusRaw string
	var currentPinnedInt int
	err = database.QueryRowContext(ctx,
		"SELECT content_hash, kind, pinned, status FROM memories WHERE project_id = ? AND key = ?",
		value.ProjectID, value.Key,
	).Scan(&currentHash, &currentKind, &currentPinnedInt, &currentStatusRaw)

	exists := true
	action := "updated"
	switch {
	case errors.Is(err, sql.ErrNoRows):
		exists = false
		action = "created"
	case err != nil:
		return SaveResult{}, fmt.Errorf("save memory: load current: %w", err)
	}

	var nextPinned bool
	var nextStatus memory.Status
	if !exists {
		nextPinned = value.Pinned
		if opts.PinSet {
			nextPinned = opts.Pinned
		}
		nextStatus = value.Status
		if opts.StatusSet {
			nextStatus = opts.Status
		}
	} else {
		currentPinned := currentPinnedInt != 0
		currentStatus := memory.Status(currentStatusRaw)
		contentChanged := currentHash != value.Hash
		if blocksPinnedMutation(currentPinned, currentStatus, opts, contentChanged) {
			return SaveResult{}, pinnedMemoryError{key: value.Key}
		}
		nextPinned = currentPinned
		if opts.PinSet {
			nextPinned = opts.Pinned
		}
		if opts.StatusSet {
			nextStatus = opts.Status
		} else if contentChanged {
			nextStatus = memory.StatusDraft
		} else {
			nextStatus = currentStatus
		}
		if !contentChanged {
			if err := upsertMemoryNode(ctx, database, value); err != nil {
				return SaveResult{}, err
			}
			if nextPinned == currentPinned && nextStatus == currentStatus {
				return SaveResult{Action: "unchanged"}, nil
			}
			bumpTimestamp := nextStatus == memory.StatusVerified && currentStatus != memory.StatusVerified
			if err := updateMemoryMetadataRow(ctx, database, value.ProjectID, value.Key, nextPinned, nextStatus, bumpTimestamp); err != nil {
				return SaveResult{}, fmt.Errorf("save memory: update metadata: %w", err)
			}
			return SaveResult{Action: "updated"}, nil
		}
	}

	nextSeq, err := nextUpdatedSeq(ctx, database, value.ProjectID)
	if err != nil {
		return SaveResult{}, err
	}
	if _, err := database.ExecContext(ctx, `
		INSERT INTO memories (project_id, key, kind, value, source, content_hash, pinned, status, updated_seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(project_id, key) DO UPDATE SET
			kind = excluded.kind,
			value = excluded.value,
			source = excluded.source,
			content_hash = excluded.content_hash,
			pinned = excluded.pinned,
			status = excluded.status,
			updated_at = unixepoch(),
			updated_seq = excluded.updated_seq
	`, value.ProjectID, value.Key, value.Kind, value.Value, value.Source, value.Hash, boolToInt(nextPinned), nextStatus, nextSeq); err != nil {
		return SaveResult{}, fmt.Errorf("save memory: upsert: %w", err)
	}
	if currentKind != "" && memory.Kind(currentKind).NodeKind() != value.Kind.NodeKind() {
		oldNodeID := graph.ReferenceID(memory.Kind(currentKind).NodeKind(), value.Key)
		if _, err := database.ExecContext(ctx, `DELETE FROM nodes WHERE project_id = ? AND id = ?`, value.ProjectID, oldNodeID); err != nil {
			return SaveResult{}, fmt.Errorf("save memory: replace graph kind: %w", err)
		}
		if _, err := database.ExecContext(ctx, `DELETE FROM embeddings WHERE project_id = ? AND node_id = ?`, value.ProjectID, oldNodeID); err != nil {
			return SaveResult{}, fmt.Errorf("save memory: replace embedding kind: %w", err)
		}
		if err := deleteSearchFTSNode(ctx, database, value.ProjectID, oldNodeID); err != nil {
			return SaveResult{}, err
		}
	}
	if err := upsertMemoryNode(ctx, database, value); err != nil {
		return SaveResult{}, err
	}
	result, err := database.ExecContext(ctx, `
		INSERT INTO memory_versions (project_id, key, kind, value, source, content_hash, pinned, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, value.ProjectID, value.Key, value.Kind, value.Value, value.Source, value.Hash, boolToInt(nextPinned), nextStatus)
	if err != nil {
		return SaveResult{}, fmt.Errorf("save memory: record version: %w", err)
	}
	versionID, err := result.LastInsertId()
	if err != nil {
		return SaveResult{}, fmt.Errorf("save memory: version ID: %w", err)
	}
	return SaveResult{Action: action, VersionID: versionID}, nil
}

func upsertMemoryNode(ctx context.Context, database databaseRunner, value memory.Memory) error {
	content := ""
	if value.Value != nil {
		content = *value.Value
	} else if value.Source != nil {
		content = *value.Source
	}
	source := ""
	if value.Source != nil {
		source = *value.Source
	}
	kind := value.Kind.NodeKind()
	nodeID := graph.ReferenceID(kind, value.Key)
	if _, err := database.ExecContext(ctx, `
		INSERT INTO nodes(project_id, id, label, kind, subkind, ref, owner, state, provenance, material_uri, content)
		VALUES (?, ?, ?, ?, ?, ?, 'durable', 'active', 'memory', ?, ?)
		ON CONFLICT(project_id, id) DO UPDATE SET
			label=excluded.label, kind=excluded.kind, subkind=excluded.subkind, ref=excluded.ref,
			owner='durable', state='active', provenance='memory', material_uri=excluded.material_uri, content=excluded.content
	`, value.ProjectID, nodeID, value.Key, kind, value.Kind, value.Key, source, content); err != nil {
		return fmt.Errorf("save memory: upsert graph node: %w", err)
	}
	return upsertSearchFTSNode(ctx, database, value.ProjectID, nodeID, value.Key, source, content)
}

func (s *Store) Memory(ctx context.Context, projectID, key string) (memory.Memory, error) {
	var value memory.Memory
	var pinnedInt int
	var created, timestamp int64
	err := s.db.QueryRowContext(ctx, `
		SELECT project_id, key, kind, value, source, pinned, status, content_hash, created_at, updated_at, updated_seq
		FROM memories WHERE project_id = ? AND key = ?
	`, projectID, key).Scan(
		&value.ProjectID, &value.Key, &value.Kind, &value.Value, &value.Source, &pinnedInt, &value.Status, &value.Hash, &created, &timestamp, &value.UpdatedSeq,
	)
	if err != nil {
		return memory.Memory{}, fmt.Errorf("load memory: %w", err)
	}
	value.Pinned = pinnedInt != 0
	value.CreatedAt = time.Unix(created, 0).UTC().Format(time.RFC3339)
	value.UpdatedAt = time.Unix(timestamp, 0).UTC().Format(time.RFC3339)
	return value, nil
}

func (s *Store) MemoryVersions(ctx context.Context, projectID, key string) ([]memory.Version, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, key, kind, value, source, pinned, status, content_hash, created_at
		FROM memory_versions WHERE project_id = ? AND key = ? ORDER BY id DESC
	`, projectID, key)
	if err != nil {
		return nil, fmt.Errorf("list memory versions: %w", err)
	}
	defer rows.Close()
	var versions []memory.Version
	for rows.Next() {
		var version memory.Version
		var pinnedInt int
		var created int64
		if err := rows.Scan(&version.ID, &version.Key, &version.Kind, &version.Value, &version.Source, &pinnedInt, &version.Status, &version.Hash, &created); err != nil {
			return nil, fmt.Errorf("list memory versions: scan: %w", err)
		}
		version.Pinned = pinnedInt != 0
		version.CreatedAt = time.Unix(created, 0).UTC().Format(time.RFC3339)
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

func (s *Store) Memories(ctx context.Context, projectID, prefix string) ([]memory.Memory, error) {
	prefix = strings.TrimSuffix(strings.TrimSpace(prefix), ".")
	query := `
		SELECT project_id, key, kind, value, source, pinned, status, content_hash, created_at, updated_at, updated_seq
		FROM memories WHERE project_id = ?`
	args := []any{projectID}
	if prefix != "" {
		query += " AND (key = ? OR key LIKE ? ESCAPE '\\')"
		args = append(args, prefix, escapeLike(prefix)+".%")
	}
	query += " ORDER BY key"
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list memories: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows, "list memories")
}

func (s *Store) MemoriesByKeys(ctx context.Context, projectID string, keys []string) ([]memory.Memory, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(keys))
	args := make([]any, 0, len(keys)+1)
	args = append(args, projectID)
	for index, key := range keys {
		placeholders[index] = "?"
		args = append(args, key)
	}
	query := fmt.Sprintf(`
		SELECT project_id, key, kind, value, source, pinned, status, content_hash, created_at, updated_at, updated_seq
		FROM memories WHERE project_id = ? AND key IN (%s)
		ORDER BY key
	`, strings.Join(placeholders, ","))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load memories by keys: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows, "load memories by keys")
}

func scanMemories(rows *sql.Rows, op string) ([]memory.Memory, error) {
	var values []memory.Memory
	for rows.Next() {
		var value memory.Memory
		var pinnedInt int
		var created, timestamp int64
		if err := rows.Scan(
			&value.ProjectID, &value.Key, &value.Kind, &value.Value, &value.Source, &pinnedInt, &value.Status, &value.Hash, &created, &timestamp, &value.UpdatedSeq,
		); err != nil {
			return nil, fmt.Errorf("%s: scan: %w", op, err)
		}
		value.Pinned = pinnedInt != 0
		value.CreatedAt = time.Unix(created, 0).UTC().Format(time.RFC3339)
		value.UpdatedAt = time.Unix(timestamp, 0).UTC().Format(time.RFC3339)
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return values, nil
}
