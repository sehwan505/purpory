ALTER TABLE memories ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1));
ALTER TABLE memories ADD COLUMN status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'verified'));
ALTER TABLE memories ADD COLUMN updated_seq INTEGER NOT NULL DEFAULT 0;
UPDATE memories SET status = 'verified';

ALTER TABLE memory_versions ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1));
ALTER TABLE memory_versions ADD COLUMN status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'verified'));
UPDATE memory_versions SET status = 'verified';
