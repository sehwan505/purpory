package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/memory"
)

func (s *Store) DeleteMemory(ctx context.Context, projectID, key string) (bool, error) {
	return s.DeleteMemoryWithForce(ctx, projectID, key, false)
}

func (s *Store) DeleteMemoryWithForce(ctx context.Context, projectID, key string, force bool) (bool, error) {
	key, err := memory.ValidateKey(key)
	if err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("delete memory: begin: %w", err)
	}
	defer tx.Rollback()
	deleted, err := deleteMemory(ctx, tx, projectID, key, force)
	if err != nil || !deleted {
		return deleted, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("delete memory: commit: %w", err)
	}
	return true, nil
}

func deleteMemory(ctx context.Context, database databaseRunner, projectID, key string, force bool) (bool, error) {
	var kind memory.Kind
	var pinnedInt int
	err := database.QueryRowContext(ctx, `SELECT kind, pinned FROM memories WHERE project_id = ? AND key = ?`, projectID, key).Scan(&kind, &pinnedInt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("delete memory: load: %w", err)
	}
	if pinnedInt != 0 && !force {
		return false, pinnedMemoryError{key: key}
	}
	nodeID := graph.ReferenceID(kind.NodeKind(), key)
	if _, err := database.ExecContext(ctx, `DELETE FROM nodes WHERE project_id = ? AND id = ?`, projectID, nodeID); err != nil {
		return false, fmt.Errorf("delete memory: graph node: %w", err)
	}
	if _, err := database.ExecContext(ctx, `DELETE FROM embeddings WHERE project_id = ? AND node_id = ?`, projectID, nodeID); err != nil {
		return false, fmt.Errorf("delete memory: embedding: %w", err)
	}
	if err := deleteSearchFTSNode(ctx, database, projectID, nodeID); err != nil {
		return false, err
	}
	if err := deleteMemoryLinks(ctx, database, projectID, key); err != nil {
		return false, err
	}
	if _, err := database.ExecContext(ctx, `DELETE FROM memories WHERE project_id = ? AND key = ?`, projectID, key); err != nil {
		return false, fmt.Errorf("delete memory: record: %w", err)
	}
	return true, nil
}

func (s *Store) ConfirmMemory(ctx context.Context, projectID, key string) (bool, error) {
	key, err := memory.ValidateKey(key)
	if err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("confirm memory: begin: %w", err)
	}
	defer tx.Rollback()
	nextSeq, err := nextUpdatedSeq(ctx, tx, projectID)
	if err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE memories
		SET status = ?, updated_at = unixepoch(), updated_seq = ?
		WHERE project_id = ? AND key = ?
	`, memory.StatusVerified, nextSeq, projectID, key)
	if err != nil {
		return false, fmt.Errorf("confirm memory: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("confirm memory: result: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("confirm memory: commit: %w", err)
	}
	return changed > 0, nil
}

func (s *Store) PreviewMemoryBatch(ctx context.Context, projectID string, changes []memory.BatchChange, apply bool) (memory.BatchResult, error) {
	return s.PreviewMemoryBatchWithForce(ctx, projectID, changes, apply, false)
}

func (s *Store) PreviewMemoryBatchWithForce(ctx context.Context, projectID string, changes []memory.BatchChange, apply, force bool) (memory.BatchResult, error) {
	if len(changes) == 0 || len(changes) > 20 {
		return memory.BatchResult{}, errors.New("memory batch: 1-20 changes are required")
	}
	prepared := make([]memory.Memory, len(changes))
	current := make([]*memory.Memory, len(changes))
	seen := map[string]bool{}
	result := memory.BatchResult{ProjectID: projectID, Changes: make([]memory.BatchItem, len(changes))}
	conflict := false
	for index, change := range changes {
		if change.Kind == "" {
			change.Kind = memory.Note
		}
		trimmedStatus := strings.TrimSpace(string(change.Status))
		statusSet := trimmedStatus != ""
		status, err := memory.ValidateStatus(memory.Status(trimmedStatus))
		if err != nil {
			return memory.BatchResult{}, err
		}
		entry, err := memory.New(projectID, change.Key, change.Kind, change.Value, change.Source)
		if err != nil {
			return memory.BatchResult{}, err
		}
		entry.Status = status
		if seen[entry.Key] {
			return memory.BatchResult{}, fmt.Errorf("memory batch: duplicate key %q", entry.Key)
		}
		seen[entry.Key] = true
		prepared[index] = entry
		stored, err := s.Memory(ctx, projectID, entry.Key)
		if err == nil {
			current[index] = &stored
		} else if !errors.Is(err, sql.ErrNoRows) {
			return memory.BatchResult{}, err
		}
		if apply && !force && current[index] != nil && current[index].Pinned {
			return memory.BatchResult{}, pinnedMemoryError{key: entry.Key}
		}
		var currentHash *string
		action := "created"
		if current[index] != nil {
			hash := current[index].Hash
			currentHash = &hash
			action = "updated"
			if hash == entry.Hash && (!statusSet || current[index].Status == status) {
				action = "unchanged"
			}
		}
		if apply && (!change.ExpectedHashSet || !sameOptionalString(change.ExpectedHash, currentHash)) {
			action = "conflict"
			conflict = true
		}
		result.Changes[index] = memory.BatchItem{Key: entry.Key, Action: action, CurrentHash: currentHash, ProposedHash: entry.Hash, ExpectedHash: currentHash}
	}
	if !apply || conflict {
		return result, nil
	}
	results, err := s.saveMemoryBatch(ctx, projectID, prepared, changes, force)
	if err != nil {
		return memory.BatchResult{}, err
	}
	result.Applied = true
	for index := range results {
		result.Changes[index].Action = results[index].Action
		result.Changes[index].VersionID = results[index].VersionID
	}
	return result, nil
}

func sameOptionalString(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func (s *Store) saveMemoryBatch(ctx context.Context, projectID string, entries []memory.Memory, changes []memory.BatchChange, force bool) ([]SaveResult, error) {
	connection, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	if _, err := connection.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return nil, fmt.Errorf("memory batch: begin: %w", err)
	}
	defer connection.ExecContext(context.Background(), "ROLLBACK")
	for index, entry := range entries {
		var hash string
		var pinnedInt int
		err := connection.QueryRowContext(ctx, "SELECT content_hash, pinned FROM memories WHERE project_id = ? AND key = ?", projectID, entry.Key).Scan(&hash, &pinnedInt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil && pinnedInt != 0 && !force {
			return nil, pinnedMemoryError{key: entry.Key}
		}
		expected := changes[index].ExpectedHash
		if errors.Is(err, sql.ErrNoRows) && expected != nil || err == nil && (expected == nil || *expected != hash) {
			return nil, errors.New("memory batch: concurrent change")
		}
	}
	results := make([]SaveResult, len(entries))
	for index, entry := range entries {
		opts := SaveOptions{Force: force}
		if strings.TrimSpace(string(changes[index].Status)) != "" {
			opts.StatusSet = true
			opts.Status = entry.Status
		}
		saved, err := saveMemory(ctx, connection, entry, opts)
		if err != nil {
			return nil, err
		}
		results[index] = saved
	}
	if _, err := connection.ExecContext(ctx, "COMMIT"); err != nil {
		return nil, fmt.Errorf("memory batch: commit: %w", err)
	}
	return results, nil
}
