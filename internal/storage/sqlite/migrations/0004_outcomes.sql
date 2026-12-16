-- What came of a search (learning from the agent's decisions): when a file is written after a search, the search is
-- linked to its outcome. A link becomes an alias of the entry only when the match is firm; a weaker link counts in
-- the statistics and leaves the entry's description alone. Links made before this migration stay aliases.
ALTER TABLE query_links ADD COLUMN firm INTEGER NOT NULL DEFAULT 1 CHECK (firm IN (0, 1));

-- One row per search with a known outcome: a new entry answers it (created) or the new code calls one of its
-- results (used). detail is JSON: the score or rank of the link, the label, the matched channels and the rank in
-- every channel of the used result, the results the agent opened before the write (reads), and for a search that
-- ended in new code its strong and related results (rejected), each with whether it was opened. The search itself
-- stays in requests, kept longer than other requests while this row exists.
CREATE TABLE search_outcomes (
    request_id INTEGER PRIMARY KEY REFERENCES requests (id) ON DELETE CASCADE,
    account_id INTEGER NOT NULL REFERENCES account (id) ON DELETE CASCADE,
    project_id INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    at         INTEGER NOT NULL,
    outcome    TEXT    NOT NULL CHECK (outcome IN ('created', 'used')),
    fqn        TEXT    NOT NULL,
    firm       INTEGER NOT NULL CHECK (firm IN (0, 1)),
    detail     TEXT    NOT NULL DEFAULT '{}'
) STRICT;
CREATE INDEX search_outcomes_who ON search_outcomes (account_id, project_id, at);
