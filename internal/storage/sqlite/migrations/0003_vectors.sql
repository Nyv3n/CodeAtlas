-- Vectors per channel: each channel of the search keeps its own vector per entry and records the model that made
-- it, since vectors of different models are never compared. The description vectors made so far are adopted.
-- vec: little-endian float32 values of the model's length; empty when the entry has nothing for the channel.
CREATE TABLE vectors (
    id        INTEGER PRIMARY KEY,
    symbol_id INTEGER NOT NULL REFERENCES symbols (id) ON DELETE CASCADE,
    channel   TEXT    NOT NULL,
    lib_id    INTEGER NOT NULL,
    model     TEXT    NOT NULL,
    vec       BLOB    NOT NULL CHECK (length(vec) % 4 = 0),
    UNIQUE (symbol_id, channel)
) STRICT;
CREATE INDEX vectors_lib ON vectors (lib_id, channel, symbol_id);

INSERT INTO vectors (symbol_id, channel, lib_id, model, vec)
SELECT symbol_id, 'description', lib_id, 'bge-small-en-v1.5/facts-1', vec FROM embeddings;

DROP TABLE embeddings;
