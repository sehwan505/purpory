package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/material"
	"github.com/sehwan505/purpory/internal/memory"
)

func (s *Store) Materials(ctx context.Context, projectID string) ([]material.Material, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, uri, media_type, processor, content_hash, size, modified_at
		FROM materials WHERE project_id = ? ORDER BY uri
	`, projectID)
	if err != nil {
		return nil, fmt.Errorf("load materials: %w", err)
	}
	defer rows.Close()
	var values []material.Material
	for rows.Next() {
		var value material.Material
		if err := rows.Scan(&value.ID, &value.URI, &value.MediaType, &value.Processor, &value.Hash, &value.Size, &value.ModifiedAt); err != nil {
			return nil, fmt.Errorf("load materials: scan: %w", err)
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) Knowledge(ctx context.Context, projectID string) ([]graph.Node, []graph.Claim, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, label, kind, subkind, ref, owner, state, provenance, material_id, material_uri, locator, content
		FROM nodes WHERE project_id = ? AND owner = 'observed' AND state = 'active' ORDER BY id
	`, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("load knowledge: nodes: %w", err)
	}
	var nodes []graph.Node
	for rows.Next() {
		var node graph.Node
		if err := rows.Scan(&node.ID, &node.Label, &node.Kind, &node.Subkind, &node.Ref, &node.Owner, &node.State, &node.Provenance, &node.MaterialID, &node.MaterialURI, &node.Locator, &node.Content); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("load knowledge: scan node: %w", err)
		}
		nodes = append(nodes, node)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, fmt.Errorf("load knowledge: rows: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, nil, fmt.Errorf("load knowledge: close nodes: %w", err)
	}
	claimRows, err := s.db.QueryContext(ctx, `
		SELECT material_id, source_id, target_id, target, relation
		FROM claims WHERE project_id = ? ORDER BY material_id, source_id, target_id, target, relation
	`, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("load knowledge: claims: %w", err)
	}
	defer claimRows.Close()
	var claims []graph.Claim
	for claimRows.Next() {
		var claim graph.Claim
		if err := claimRows.Scan(&claim.MaterialID, &claim.SourceID, &claim.TargetID, &claim.TargetLabel, &claim.Relation); err != nil {
			return nil, nil, fmt.Errorf("load knowledge: scan claim: %w", err)
		}
		claims = append(claims, claim)
	}
	return nodes, claims, claimRows.Err()
}

func (s *Store) Graph(ctx context.Context, projectID string) ([]graph.Node, []graph.Edge, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, label, kind, subkind, ref, owner, state, provenance, material_id, material_uri, locator, content
		FROM nodes WHERE project_id = ? ORDER BY CASE kind WHEN 'intent' THEN 0 ELSE 1 END, label, id
	`, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("load graph: nodes: %w", err)
	}
	var nodes []graph.Node
	for rows.Next() {
		var node graph.Node
		if err := rows.Scan(&node.ID, &node.Label, &node.Kind, &node.Subkind, &node.Ref, &node.Owner, &node.State, &node.Provenance, &node.MaterialID, &node.MaterialURI, &node.Locator, &node.Content); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("load graph: scan node: %w", err)
		}
		nodes = append(nodes, node)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, fmt.Errorf("load graph: rows: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, nil, fmt.Errorf("load graph: close nodes: %w", err)
	}
	edgeRows, err := s.db.QueryContext(ctx, `
		SELECT source_id, target_id, relation, owner, provenance
		FROM edges WHERE project_id = ? AND state = 'active' ORDER BY source_id, target_id, relation
	`, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("load graph: edges: %w", err)
	}
	defer edgeRows.Close()
	var edges []graph.Edge
	for edgeRows.Next() {
		var edge graph.Edge
		if err := edgeRows.Scan(&edge.SourceID, &edge.TargetID, &edge.Relation, &edge.Owner, &edge.Provenance); err != nil {
			return nil, nil, fmt.Errorf("load graph: scan edge: %w", err)
		}
		edges = append(edges, edge)
	}
	return nodes, edges, edgeRows.Err()
}

// ReplaceKnowledge atomically publishes one ingested snapshot while preserving durable memories.
func (s *Store) ReplaceKnowledge(ctx context.Context, projectID string, materials []material.Material, nodes []graph.Node, claims []graph.Claim, edges []graph.Edge, revision int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("replace knowledge: begin: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE projects SET knowledge_revision = knowledge_revision + 1 WHERE id = ? AND knowledge_revision = ?", projectID, revision)
	if err != nil {
		return fmt.Errorf("replace knowledge: claim revision: %w", err)
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count != 1 {
		return errors.New("replace knowledge: project changed during ingest; retry")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE project_id = ? AND owner = 'observed'`, projectID); err != nil {
		return fmt.Errorf("replace knowledge: clear observed edges: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM claims WHERE project_id = ?`, projectID); err != nil {
		return fmt.Errorf("replace knowledge: clear claims: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM search_fts
		WHERE project_id = ? AND node_id IN (
			SELECT id FROM nodes WHERE project_id = ? AND owner = 'observed'
		)
	`, projectID, projectID); err != nil {
		return fmt.Errorf("replace knowledge: clear observed fts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE nodes SET owner = 'durable', state = 'missing', provenance = 'durable-link',
			material_id = '', locator = '', content = ''
		WHERE project_id = ? AND owner = 'observed' AND EXISTS (
			SELECT 1 FROM edges
			WHERE edges.project_id = nodes.project_id AND edges.owner = 'durable'
			  AND (edges.source_id = nodes.id OR edges.target_id = nodes.id)
		)
	`, projectID); err != nil {
		return fmt.Errorf("replace knowledge: retain linked nodes: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM nodes WHERE project_id = ? AND owner = 'observed'`, projectID); err != nil {
		return fmt.Errorf("replace knowledge: clear observed nodes: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM materials WHERE project_id = ?`, projectID); err != nil {
		return fmt.Errorf("replace knowledge: clear materials: %w", err)
	}
	for _, value := range materials {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO materials(project_id, id, uri, media_type, processor, content_hash, size, modified_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, projectID, value.ID, value.URI, value.MediaType, value.Processor, value.Hash, value.Size, value.ModifiedAt); err != nil {
			return fmt.Errorf("replace knowledge: insert material: %w", err)
		}
	}
	for _, node := range nodes {
		ref := node.Ref
		if ref == "" {
			ref = node.ID
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO nodes(project_id, id, label, kind, subkind, ref, owner, state, provenance, material_id, material_uri, locator, content)
			VALUES (?, ?, ?, ?, ?, ?, 'observed', 'active', ?, ?, ?, ?, ?)
			ON CONFLICT(project_id, id) DO UPDATE SET
				label=excluded.label, kind=excluded.kind, subkind=excluded.subkind, ref=excluded.ref,
				owner='observed', state='active', provenance=excluded.provenance,
				material_id=excluded.material_id, material_uri=excluded.material_uri,
				locator=excluded.locator, content=excluded.content
		`, projectID, node.ID, node.Label, node.Kind, node.Subkind, ref, node.MaterialURI, node.MaterialID, node.MaterialURI, node.Locator, node.Content); err != nil {
			return fmt.Errorf("replace knowledge: insert node: %w", err)
		}
		if err := upsertSearchFTSNode(ctx, tx, projectID, node.ID, node.Label, node.MaterialURI, node.Content); err != nil {
			return err
		}
	}
	for _, claim := range claims {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO claims(project_id, material_id, source_id, target_id, target, relation)
			VALUES (?, ?, ?, ?, ?, ?)
		`, projectID, claim.MaterialID, claim.SourceID, claim.TargetID, claim.TargetLabel, claim.Relation); err != nil {
			return fmt.Errorf("replace knowledge: insert claim: %w", err)
		}
	}
	for _, edge := range edges {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO edges(project_id, source_id, target_id, relation, owner, provenance, state, created_at)
			VALUES (?, ?, ?, ?, 'observed', 'ingest', 'active', unixepoch()) ON CONFLICT DO NOTHING
		`, projectID, edge.SourceID, edge.TargetID, edge.Relation); err != nil {
			return fmt.Errorf("replace knowledge: insert edge: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM embeddings
		WHERE project_id = ? AND NOT EXISTS (
			SELECT 1 FROM nodes
			WHERE nodes.project_id = embeddings.project_id AND nodes.id = embeddings.node_id
		)
	`, projectID); err != nil {
		return fmt.Errorf("replace knowledge: remove orphan embeddings: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("replace knowledge: commit: %w", err)
	}
	return nil
}

func (s *Store) KnowledgeRevision(ctx context.Context, projectID string) (int64, error) {
	var revision int64
	if err := s.db.QueryRowContext(ctx, "SELECT knowledge_revision FROM projects WHERE id = ?", projectID).Scan(&revision); err != nil {
		return 0, fmt.Errorf("load knowledge revision: %w", err)
	}
	return revision, nil
}

func upsertSearchFTSNode(ctx context.Context, database databaseRunner, projectID, nodeID, label, source, content string) error {
	if err := deleteSearchFTSNode(ctx, database, projectID, nodeID); err != nil {
		return err
	}
	if _, err := database.ExecContext(ctx, `
		INSERT INTO search_fts (project_id, node_id, label, source, content)
		VALUES (?, ?, ?, ?, ?)
	`, projectID, nodeID, label, source, content); err != nil {
		return fmt.Errorf("update fts index: %w", err)
	}
	return nil
}

func deleteSearchFTSNode(ctx context.Context, database databaseRunner, projectID, nodeID string) error {
	if _, err := database.ExecContext(ctx, `
		DELETE FROM search_fts WHERE project_id = ? AND node_id = ?
	`, projectID, nodeID); err != nil {
		return fmt.Errorf("delete fts index: %w", err)
	}
	return nil
}

type FTSFilter struct {
	Scope        string
	Kind         memory.Kind
	Prefix       string
	VerifiedOnly bool
}

func (s *Store) SearchFTS(ctx context.Context, projectID, query string, limit int) ([]string, error) {
	return s.SearchFTSFiltered(ctx, projectID, query, limit, FTSFilter{Scope: "all"})
}

func (s *Store) SearchFTSScoped(ctx context.Context, projectID, query string, limit int, scope string) ([]string, error) {
	return s.SearchFTSFiltered(ctx, projectID, query, limit, FTSFilter{Scope: scope})
}

func (s *Store) SearchFTSFiltered(ctx context.Context, projectID, query string, limit int, filter FTSFilter) ([]string, error) {
	terms := ftsTerms(query)
	if len(terms) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	ids, err := s.searchFTSMatch(ctx, projectID, strings.Join(terms, " AND "), limit, filter)
	if err != nil || len(terms) == 1 || len(ids) >= limit {
		return ids, err
	}
	fallback, err := s.searchFTSMatch(ctx, projectID, strings.Join(terms, " OR "), limit, filter)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		seen[id] = true
	}
	for _, id := range fallback {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
			if len(ids) == limit {
				break
			}
		}
	}
	return ids, nil
}

func (s *Store) searchFTSMatch(ctx context.Context, projectID, match string, limit int, filter FTSFilter) ([]string, error) {
	prefix := strings.TrimSuffix(strings.TrimSpace(filter.Prefix), ".")
	memoryFiltered := filter.Kind != "" || prefix != "" || filter.VerifiedOnly
	scope := strings.TrimSpace(filter.Scope)
	if scope == "" {
		scope = "all"
	}
	if scope == "ingested" && memoryFiltered {
		return nil, nil
	}
	if scope == "all" && memoryFiltered {
		scope = "memory"
	}

	var (
		queryText string
		args      []any
	)
	switch scope {
	case "memory":
		var b strings.Builder
		b.WriteString(`
			SELECT search_fts.node_id
			FROM search_fts
			JOIN nodes n ON n.project_id = search_fts.project_id AND n.id = search_fts.node_id
			JOIN memories m ON m.project_id = n.project_id AND m.key = n.ref
			WHERE search_fts.project_id = ? AND n.owner = 'durable' AND search_fts MATCH ?
		`)
		args = []any{projectID, match}
		if filter.Kind != "" {
			b.WriteString(" AND m.kind = ?")
			args = append(args, filter.Kind)
		}
		if prefix != "" {
			b.WriteString(" AND (m.key = ? OR m.key LIKE ? ESCAPE '\\')")
			args = append(args, prefix, escapeLike(prefix)+".%")
		}
		if filter.VerifiedOnly {
			b.WriteString(" AND m.status = ?")
			args = append(args, memory.StatusVerified)
		}
		b.WriteString(" ORDER BY bm25(search_fts), search_fts.node_id LIMIT ?")
		args = append(args, limit)
		queryText = b.String()
	case "ingested":
		queryText = `
			SELECT search_fts.node_id
			FROM search_fts
			JOIN nodes n ON n.project_id = search_fts.project_id AND n.id = search_fts.node_id
			WHERE search_fts.project_id = ? AND n.owner = 'observed' AND search_fts MATCH ?
			ORDER BY bm25(search_fts), search_fts.node_id
			LIMIT ?
		`
		args = []any{projectID, match, limit}
	default:
		queryText = `
			SELECT node_id FROM search_fts
			WHERE project_id = ? AND search_fts MATCH ?
			ORDER BY bm25(search_fts), node_id
			LIMIT ?
		`
		args = []any{projectID, match, limit}
	}
	rows, err := s.db.QueryContext(ctx, queryText, args...)
	if err != nil {
		return nil, fmt.Errorf("search fts: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("search fts: scan: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func ftsTerms(raw string) []string {
	tokens := strings.FieldsFunc(strings.TrimSpace(raw), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	if len(tokens) == 0 {
		return nil
	}
	seen := map[string]bool{}
	parts := make([]string, 0, len(tokens))
	for _, token := range tokens {
		lower := strings.ToLower(token)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		parts = append(parts, `"`+strings.ReplaceAll(token, `"`, `""`)+`"*`)
		if len(parts) == 12 {
			break
		}
	}
	return parts
}
