-- +migrate Up
-- Query text is stored once per query instead of with every sample, and a
-- sample whose counters did not change extends the previous row.
--
-- query_history can hold hundreds of millions of rows, so it is not rewritten:
-- existing rows keep their own text until retention removes them, and new rows
-- store '' and take the text from query_texts.
CREATE TABLE IF NOT EXISTS query_texts (
    instance_id INTEGER NOT NULL REFERENCES instances(id) ON DELETE CASCADE,
    queryid     INTEGER NOT NULL,
    query       TEXT NOT NULL,
    PRIMARY KEY (instance_id, queryid)
) WITHOUT ROWID;

-- When the counters were last seen at this row's values; NULL means only at
-- sampled_at.
ALTER TABLE query_history ADD COLUMN last_seen_unix_ns INTEGER;

-- +migrate Down
UPDATE query_history
SET query = COALESCE((
    SELECT t.query FROM query_texts t
    WHERE t.instance_id = query_history.instance_id AND t.queryid = query_history.queryid
), '')
WHERE query = '';
ALTER TABLE query_history DROP COLUMN last_seen_unix_ns;
DROP TABLE IF EXISTS query_texts;
