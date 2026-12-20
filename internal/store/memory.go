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
	Force        bool
	PinSet       bool
	Pinned       bool
	StatusSet    bool
	Status       memory.Status
	PreserveKind bool
}

type MemoryFilter struct {
	Prefix     string
	Status     memory.Status
	Kind       memory.Kind
	PinnedOnly bool
	Limit      int
}

type BatchOperation struct {
	Op       string      `json:"op,omitempty"`
	Key      string      `json:"key,omitempty"`
	Kind     memory.Kind `json:"kind,omitempty"`
	Value    *string     `json:"value,omitempty"`
	Source   *string     `json:"source,omitempty"`
	Verified *bool       `json:"verified,omitempty"`
	Pin      *bool       `json:"pin,omitempty"`
	FromKey  string      `json:"fromKey,omitempty"`
	ToKey    string      `json:"toKey,omitempty"`
	Relation string      `json:"relation,omitempty"`
}

type BatchItemResult struct {
	Op        string `json:"op"`
	Key       string `json:"key,omitempty"`
	FromKey   string `json:"fromKey,omitempty"`
	ToKey     string `json:"toKey,omitempty"`
	Relation  string `json:"relation,omitempty"`
	Action    string `json:"action"`
	VersionID int64  `json:"versionId,omitempty"`
}

type BatchResult struct {
	Applied         int               `json:"applied"`
	Memories        int               `json:"memories"`
	Links           int               `json:"links"`
	Results         []BatchItemResult `json:"results"`
	Persisted       bool              `json:"persisted"`
	EmbeddingStatus string            `json:"embeddingStatus,omitempty"`
	Warnings        []string          `json:"warnings,omitempty"`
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

func (s *Store) SaveMemory(ctx context.Context, value memory.Memory) (SaveResult, error) {
	return s.SaveMemoryWithOptions(ctx, value, SaveOptions{})
}

func (s *Store) SaveMemoryWithOptions(ctx context.Context, value memory.Memory, opts SaveOptions) (SaveResult, error) {
	var result SaveResult
	err := s.withWriteTx(ctx, "save memory", func(conn *sql.Conn) error {
		var err error
		result, err = saveMemory(ctx, conn, value, opts)
		return err
	})
	if err != nil {
		return SaveResult{}, err
	}
	result.Persisted = true
	return result, nil
}

func (s *Store) SaveBatch(ctx context.Context, projectID string, ops []BatchOperation, force bool) (BatchResult, []string, error) {
	if len(ops) == 0 {
		return BatchResult{}, nil, errors.New("save batch: at least one operation is required")
	}
	var (
		result       BatchResult
		affectedKeys []string
	)
	err := s.withWriteTx(ctx, "save batch", func(conn *sql.Conn) error {
		result = BatchResult{
			Results: make([]BatchItemResult, 0, len(ops)),
		}
		affectedKeys = nil
		seenAffected := map[string]bool{}

		for index, item := range ops {
			line := index + 1
			opName := strings.TrimSpace(item.Op)
			if opName == "" {
				opName = "remember"
			}
			switch opName {
			case "remember":
				if strings.TrimSpace(item.FromKey) != "" || strings.TrimSpace(item.ToKey) != "" || strings.TrimSpace(item.Relation) != "" {
					return fmt.Errorf("batch item %d: remember operation cannot set link fields", line)
				}
				saveOpts := SaveOptions{
					Force: force,
				}
				if item.Pin != nil {
					saveOpts.PinSet = true
					saveOpts.Pinned = *item.Pin
				}
				if item.Verified != nil {
					saveOpts.StatusSet = true
					if *item.Verified {
						saveOpts.Status = memory.StatusVerified
					} else {
						saveOpts.Status = memory.StatusDraft
					}
				}
				rawKind := memory.Kind(strings.TrimSpace(string(item.Kind)))
				if item.Value == nil && item.Source == nil && (saveOpts.PinSet || saveOpts.StatusSet) {
					if rawKind != "" {
						return fmt.Errorf("batch item %d: remember requires value or source when setting kind", line)
					}
					saved, err := updateMemoryMetadata(ctx, conn, projectID, item.Key, saveOpts)
					if err != nil {
						return fmt.Errorf("batch item %d: %w", line, err)
					}
					validatedKey, _ := memory.ValidateKey(item.Key)
					result.Memories++
					result.Results = append(result.Results, BatchItemResult{
						Op:     "remember",
						Key:    validatedKey,
						Action: saved.Action,
					})
					continue
				}
				kind := rawKind
				if kind == "" {
					kind = memory.Note
					saveOpts.PreserveKind = true
				}
				entry, err := memory.New(projectID, item.Key, kind, item.Value, item.Source)
				if err != nil {
					return fmt.Errorf("batch item %d: %w", line, err)
				}
				saved, err := saveMemory(ctx, conn, entry, saveOpts)
				if err != nil {
					return fmt.Errorf("batch item %d: %w", line, err)
				}
				if saved.Action == "created" || saved.VersionID > 0 {
					if !seenAffected[entry.Key] {
						seenAffected[entry.Key] = true
						affectedKeys = append(affectedKeys, entry.Key)
					}
				}
				result.Memories++
				result.Results = append(result.Results, BatchItemResult{
					Op:        "remember",
					Key:       entry.Key,
					Action:    saved.Action,
					VersionID: saved.VersionID,
				})
			case "link":
				if strings.TrimSpace(item.Key) != "" || item.Value != nil || item.Source != nil || strings.TrimSpace(string(item.Kind)) != "" || item.Verified != nil || item.Pin != nil {
					return fmt.Errorf("batch item %d: link operation cannot set remember fields", line)
				}
				linked, err := saveLink(ctx, conn, projectID, item.FromKey, item.ToKey, item.Relation)
				if err != nil {
					return fmt.Errorf("batch item %d: %w", line, err)
				}
				result.Links++
				result.Results = append(result.Results, BatchItemResult{
					Op:       "link",
					FromKey:  linked.FromKey,
					ToKey:    linked.ToKey,
					Relation: linked.Relation,
					Action:   "linked",
				})
			default:
				return fmt.Errorf("batch item %d: unsupported op %q", line, opName)
			}
		}
		result.Applied = len(result.Results)
		return nil
	})
	if err != nil {
		return BatchResult{}, nil, err
	}
	result.Persisted = true
	return result, affectedKeys, nil
}

func (s *Store) UpdateMemoryMetadata(ctx context.Context, projectID, key string, opts SaveOptions) (SaveResult, error) {
	var result SaveResult
	err := s.withWriteTx(ctx, "update memory", func(conn *sql.Conn) error {
		var err error
		result, err = updateMemoryMetadata(ctx, conn, projectID, key, opts)
		return err
	})
	if err != nil {
		return SaveResult{}, err
	}
	return result, nil
}

func updateMemoryMetadata(ctx context.Context, database databaseRunner, projectID, key string, opts SaveOptions) (SaveResult, error) {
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
	var pinnedInt int
	var statusRaw string
	err = database.QueryRowContext(ctx,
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
	confirming := opts.StatusSet && opts.Status == memory.StatusVerified
	if nextPinned == currentPinned && nextStatus == currentStatus && !confirming {
		return SaveResult{Action: "unchanged", Persisted: true}, nil
	}
	if err := updateMemoryMetadataRow(ctx, database, projectID, key, nextPinned, nextStatus, confirming); err != nil {
		return SaveResult{}, fmt.Errorf("update memory: %w", err)
	}
	return SaveResult{Action: "updated", Persisted: true}, nil
}

type databaseRunner interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func updateMemoryMetadataRow(ctx context.Context, database databaseRunner, projectID, key string, pinned bool, status memory.Status, bumpTimestamp bool) error {
	if bumpTimestamp {
		_, err := database.ExecContext(ctx, `
			UPDATE memories
			SET pinned = ?, status = ?, updated_at = unixepoch()
			WHERE project_id = ? AND key = ?
		`, boolToInt(pinned), status, projectID, key)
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

	if exists && opts.PreserveKind && currentKind != "" {
		preservedKind := memory.Kind(currentKind)
		if preservedKind != value.Kind {
			rebuilt, err := memory.New(value.ProjectID, value.Key, preservedKind, value.Value, value.Source)
			if err != nil {
				return SaveResult{}, err
			}
			rebuilt.Pinned = value.Pinned
			rebuilt.Status = value.Status
			value = rebuilt
		}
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
			confirming := opts.StatusSet && opts.Status == memory.StatusVerified
			if nextPinned == currentPinned && nextStatus == currentStatus && !confirming {
				return SaveResult{Action: "unchanged", Kind: value.Kind}, nil
			}
			if err := updateMemoryMetadataRow(ctx, database, value.ProjectID, value.Key, nextPinned, nextStatus, confirming); err != nil {
				return SaveResult{}, fmt.Errorf("save memory: update metadata: %w", err)
			}
			return SaveResult{Action: "updated", Kind: value.Kind}, nil
		}
	}

	if _, err := database.ExecContext(ctx, `
		INSERT INTO memories (project_id, key, kind, value, source, content_hash, pinned, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(project_id, key) DO UPDATE SET
			kind = excluded.kind,
			value = excluded.value,
			source = excluded.source,
			content_hash = excluded.content_hash,
			pinned = excluded.pinned,
			status = excluded.status,
			updated_at = unixepoch()
	`, value.ProjectID, value.Key, value.Kind, value.Value, value.Source, value.Hash, boolToInt(nextPinned), nextStatus); err != nil {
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
	return SaveResult{Action: action, VersionID: versionID, Kind: value.Kind}, nil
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
		SELECT project_id, key, kind, value, source, pinned, status, content_hash, created_at, updated_at
		FROM memories WHERE project_id = ? AND key = ?
	`, projectID, key).Scan(
		&value.ProjectID, &value.Key, &value.Kind, &value.Value, &value.Source, &pinnedInt, &value.Status, &value.Hash, &created, &timestamp,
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
	versions := []memory.Version{}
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
	return s.MemoriesFiltered(ctx, projectID, MemoryFilter{Prefix: prefix})
}

func (s *Store) MemoriesFiltered(ctx context.Context, projectID string, filter MemoryFilter) ([]memory.Memory, error) {
	prefix := strings.TrimSuffix(strings.TrimSpace(filter.Prefix), ".")
	query := `
		SELECT project_id, key, kind, value, source, pinned, status, content_hash, created_at, updated_at
		FROM memories WHERE project_id = ?`
	args := []any{projectID}
	if prefix != "" {
		query += " AND (key = ? OR key LIKE ? ESCAPE '\\')"
		args = append(args, prefix, escapeLike(prefix)+".%")
	}
	if status := memory.Status(strings.TrimSpace(string(filter.Status))); status != "" {
		validated, err := memory.ValidateStatus(status)
		if err != nil {
			return nil, err
		}
		query += " AND status = ?"
		args = append(args, validated)
	}
	if kind := memory.Kind(strings.TrimSpace(string(filter.Kind))); kind != "" {
		if kind != memory.Note && kind != memory.Decision && kind != memory.Reference {
			return nil, errors.New("validate memory: unsupported kind")
		}
		query += " AND kind = ?"
		args = append(args, kind)
	}
	if filter.PinnedOnly {
		query += " AND pinned = 1"
	}
	query += " ORDER BY key"
	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list memories: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows, "list memories")
}

func (s *Store) MemoriesByKeys(ctx context.Context, projectID string, keys []string) ([]memory.Memory, error) {
	if len(keys) == 0 {
		return []memory.Memory{}, nil
	}
	placeholders := make([]string, len(keys))
	args := make([]any, 0, len(keys)+1)
	args = append(args, projectID)
	for index, key := range keys {
		placeholders[index] = "?"
		args = append(args, key)
	}
	query := fmt.Sprintf(`
		SELECT project_id, key, kind, value, source, pinned, status, content_hash, created_at, updated_at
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
	values := []memory.Memory{}
	for rows.Next() {
		var value memory.Memory
		var pinnedInt int
		var created, timestamp int64
		if err := rows.Scan(
			&value.ProjectID, &value.Key, &value.Kind, &value.Value, &value.Source, &pinnedInt, &value.Status, &value.Hash, &created, &timestamp,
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
