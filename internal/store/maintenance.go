package store

import (
	"context"
	"database/sql"
	"fmt"
)

type MaintenanceResult struct {
	OrphanEmbeddings     int64 `json:"orphanEmbeddings"`
	OrphanFTSEntries     int64 `json:"orphanFtsEntries"`
	PrunedMemoryVersions int64 `json:"prunedMemoryVersions"`
	BytesBefore          int64 `json:"bytesBefore"`
	BytesAfter           int64 `json:"bytesAfter"`
	BytesReclaimed       int64 `json:"bytesReclaimed"`
}

// Maintain bounds repeated history, removes orphan vectors, and compacts SQLite.
func (s *Store) Maintain(ctx context.Context, keep int) (MaintenanceResult, error) {
	if keep <= 0 {
		return MaintenanceResult{}, fmt.Errorf("maintain store: keep must be positive")
	}
	before, err := s.databaseBytes(ctx)
	if err != nil {
		return MaintenanceResult{}, err
	}
	result := MaintenanceResult{BytesBefore: before}
	err = s.withWriteTx(ctx, "maintain store", func(conn *sql.Conn) error {
		remove := func(name, query string, args ...any) (int64, error) {
			deleted, err := conn.ExecContext(ctx, query, args...)
			if err != nil {
				return 0, fmt.Errorf("maintain store: remove %s: %w", name, err)
			}
			count, err := deleted.RowsAffected()
			if err != nil {
				return 0, fmt.Errorf("maintain store: count %s: %w", name, err)
			}
			return count, nil
		}
		var err error
		result.OrphanEmbeddings, err = remove("orphan embeddings", `
			DELETE FROM embeddings
			WHERE NOT EXISTS (
				SELECT 1 FROM nodes
				WHERE nodes.project_id = embeddings.project_id AND nodes.id = embeddings.node_id
			)
		`)
		if err != nil {
			return err
		}
		result.OrphanFTSEntries, err = remove("orphan fts entries", `
			DELETE FROM search_fts
			WHERE NOT EXISTS (
				SELECT 1 FROM nodes
				WHERE nodes.project_id = search_fts.project_id AND nodes.id = search_fts.node_id
			)
		`)
		if err != nil {
			return err
		}
		result.PrunedMemoryVersions, err = remove("memory versions", `
			DELETE FROM memory_versions WHERE id IN (
				SELECT id FROM (
					SELECT id,
						row_number() OVER (PARTITION BY project_id, key ORDER BY id DESC) AS newest,
						row_number() OVER (PARTITION BY project_id, key ORDER BY id ASC) AS oldest
					FROM memory_versions
				) WHERE newest > ? AND oldest > 1
			)
		`, keep-1)
		return err
	})
	if err != nil {
		return MaintenanceResult{}, err
	}
	if _, err := s.db.ExecContext(ctx, "VACUUM"); err != nil {
		return result, fmt.Errorf("maintain store: vacuum: %w", err)
	}
	after, err := s.databaseBytes(ctx)
	if err != nil {
		return result, err
	}
	result.BytesAfter = after
	if before > after {
		result.BytesReclaimed = before - after
	}
	return result, nil
}

func (s *Store) databaseBytes(ctx context.Context) (int64, error) {
	var pages, pageSize int64
	if err := s.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
		return 0, fmt.Errorf("maintain store: count pages: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return 0, fmt.Errorf("maintain store: load page size: %w", err)
	}
	return pages * pageSize, nil
}
