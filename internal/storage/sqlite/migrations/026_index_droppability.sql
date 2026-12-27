-- +migrate Up
-- Which indexes PostgreSQL refuses to drop on their own, and which rows stand
-- for a partitioned index, so that drops are only suggested where they work.
ALTER TABLE index_stats ADD COLUMN is_exclusion BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE index_stats ADD COLUMN is_partitioned BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE index_stats ADD COLUMN parent_index TEXT NOT NULL DEFAULT '';
ALTER TABLE current_index_stats ADD COLUMN is_exclusion BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE current_index_stats ADD COLUMN is_partitioned BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE current_index_stats ADD COLUMN parent_index TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE current_index_stats DROP COLUMN parent_index;
ALTER TABLE current_index_stats DROP COLUMN is_partitioned;
ALTER TABLE current_index_stats DROP COLUMN is_exclusion;
ALTER TABLE index_stats DROP COLUMN parent_index;
ALTER TABLE index_stats DROP COLUMN is_partitioned;
ALTER TABLE index_stats DROP COLUMN is_exclusion;
