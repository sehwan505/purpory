ALTER TABLE projects ADD COLUMN description TEXT NOT NULL DEFAULT '';

CREATE TABLE memories_next (
    project_id TEXT NOT NULL,
    key TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('note', 'decision', 'reference')),
    value TEXT,
    source TEXT,
    content_hash TEXT NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch()),
    PRIMARY KEY (project_id, key),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE,
    CHECK (value IS NOT NULL OR source IS NOT NULL)
) STRICT;

INSERT INTO memories_next (project_id, key, kind, value, source, content_hash, created_at, updated_at)
SELECT project_id, key, kind, value, source, content_hash, created_at, updated_at FROM memories;

DROP TABLE memories;
ALTER TABLE memories_next RENAME TO memories;
CREATE INDEX memories_project_key ON memories(project_id, key);

CREATE TABLE memory_links (
    project_id TEXT NOT NULL,
    from_key TEXT NOT NULL,
    to_key TEXT NOT NULL,
    relation TEXT NOT NULL DEFAULT 'related_to',
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    PRIMARY KEY (project_id, from_key, to_key, relation),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE,
    CHECK (from_key != to_key),
    CHECK (relation != '')
) STRICT;

CREATE INDEX memory_links_project_to ON memory_links(project_id, to_key);

INSERT OR IGNORE INTO memory_links (project_id, from_key, to_key, relation, created_at)
SELECT e.project_id, s.ref, t.ref, e.relation, COALESCE(NULLIF(e.created_at, 0), unixepoch())
FROM edges e
JOIN nodes s ON s.project_id = e.project_id AND s.id = e.source_id
JOIN nodes t ON t.project_id = e.project_id AND t.id = e.target_id
JOIN memories ms ON ms.project_id = e.project_id AND ms.key = s.ref
JOIN memories mt ON mt.project_id = e.project_id AND mt.key = t.ref
WHERE e.owner = 'durable' AND e.state = 'active'
  AND s.owner = 'durable' AND t.owner = 'durable'
  AND s.state = 'active' AND t.state = 'active'
  AND s.ref != t.ref AND e.relation != '';

DELETE FROM edges
WHERE owner = 'durable' AND state = 'active' AND EXISTS (
    SELECT 1
    FROM nodes s
    JOIN nodes t ON t.project_id = edges.project_id AND t.id = edges.target_id
    JOIN memory_links ml ON ml.project_id = edges.project_id
        AND ml.from_key = s.ref AND ml.to_key = t.ref AND ml.relation = edges.relation
    WHERE s.project_id = edges.project_id AND s.id = edges.source_id
      AND s.owner = 'durable' AND t.owner = 'durable'
      AND s.state = 'active' AND t.state = 'active'
);

CREATE VIRTUAL TABLE search_fts USING fts5(
    project_id UNINDEXED,
    node_id UNINDEXED,
    label,
    source,
    content,
    tokenize='unicode61'
);

INSERT INTO search_fts (project_id, node_id, label, source, content)
SELECT
    n.project_id,
    n.id,
    n.label,
    COALESCE(m.source, n.material_uri, ''),
    n.content
FROM nodes n
LEFT JOIN memories m ON m.project_id = n.project_id AND m.key = n.ref AND n.owner = 'durable'
WHERE n.state = 'active';
