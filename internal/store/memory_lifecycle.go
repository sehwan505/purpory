package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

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
	var deleted bool
	err = s.withWriteTx(ctx, "delete memory", func(conn *sql.Conn) error {
		var err error
		deleted, err = deleteMemory(ctx, conn, projectID, key, force)
		return err
	})
	if err != nil {
		return false, err
	}
	return deleted, nil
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
	if _, err := database.ExecContext(ctx, `DELETE FROM memory_versions WHERE project_id = ? AND key = ?`, projectID, key); err != nil {
		return false, fmt.Errorf("delete memory: versions: %w", err)
	}
	if _, err := database.ExecContext(ctx, `DELETE FROM memories WHERE project_id = ? AND key = ?`, projectID, key); err != nil {
		return false, fmt.Errorf("delete memory: record: %w", err)
	}
	return true, nil
}
