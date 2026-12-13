-- CodeAtlas baseline on top of the kit reference schema (0001): projects, libraries, access, credentials, the
-- index and its hints, request history and jobs. People are the kit's `account` rows. Times are unix milliseconds.
-- Index tables keep the proof-of-concept names (versions, symbols, symbol_versions, summaries).

CREATE TABLE projects (
    id               INTEGER PRIMARY KEY,
    owner_id         INTEGER NOT NULL REFERENCES account (id),
    name             TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    slug             TEXT    NOT NULL UNIQUE,
    language         TEXT    NOT NULL DEFAULT 'java',
    language_version TEXT,
    created_at       INTEGER NOT NULL,
    UNIQUE (owner_id, name)
) STRICT;

CREATE TABLE project_members (
    project_id INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    account_id INTEGER NOT NULL REFERENCES account (id) ON DELETE CASCADE,
    added_at   INTEGER NOT NULL,
    PRIMARY KEY (project_id, account_id)
) STRICT;
CREATE INDEX project_members_account ON project_members (account_id);

CREATE TABLE libraries (
    id                   INTEGER PRIMARY KEY,
    owner_id             INTEGER NOT NULL REFERENCES account (id),
    name                 TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    language             TEXT    NOT NULL,
    visibility           TEXT    NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'global')),
    kind                 TEXT    NOT NULL DEFAULT 'library' CHECK (kind IN ('library', 'workspace')),
    workspace_project_id INTEGER REFERENCES projects (id) ON DELETE CASCADE,
    index_gen            INTEGER NOT NULL DEFAULT 0, -- bumped whenever entries or vectors change (cache stamp)
    created_at           INTEGER NOT NULL,
    UNIQUE (owner_id, name),
    CHECK (kind = 'library' OR visibility = 'private'),
    CHECK ((kind = 'workspace') = (workspace_project_id IS NOT NULL))
) STRICT;
CREATE UNIQUE INDEX libraries_workspace ON libraries (owner_id, workspace_project_id) WHERE kind = 'workspace';

CREATE TABLE grants (
    library_id INTEGER NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
    account_id INTEGER NOT NULL REFERENCES account (id) ON DELETE CASCADE,
    level      TEXT    NOT NULL CHECK (level IN ('read', 'maintain')),
    granted_by INTEGER REFERENCES account (id) ON DELETE SET NULL,
    granted_at INTEGER NOT NULL,
    PRIMARY KEY (library_id, account_id)
) STRICT;
CREATE INDEX grants_account ON grants (account_id);

CREATE TABLE project_libraries (
    project_id     INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    library_id     INTEGER NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
    alias          TEXT    NOT NULL,
    pinned_version TEXT,
    PRIMARY KEY (project_id, library_id),
    UNIQUE (project_id, alias)
) STRICT;
CREATE INDEX project_libraries_library ON project_libraries (library_id);

CREATE TABLE source_hosts (
    host     TEXT    PRIMARY KEY,
    platform TEXT    NOT NULL CHECK (platform IN ('github', 'gitlab', 'gitea')),
    internal INTEGER NOT NULL DEFAULT 0 CHECK (internal IN (0, 1)),
    added_by INTEGER REFERENCES account (id) ON DELETE SET NULL,
    added_at INTEGER NOT NULL
) STRICT;

-- token_sealed: the Git access token sealed with the kit secretbox (context codeatlas/source-link); NULL when the
-- person who entered it lost access (state token_missing).
CREATE TABLE source_links (
    library_id        INTEGER PRIMARY KEY REFERENCES libraries (id) ON DELETE CASCADE,
    url               TEXT    NOT NULL,
    token_sealed      BLOB,
    token_by          INTEGER REFERENCES account (id) ON DELETE SET NULL,
    state             TEXT    NOT NULL DEFAULT 'ok' CHECK (state IN ('ok', 'token_missing', 'failed')),
    linked_by         INTEGER REFERENCES account (id) ON DELETE SET NULL,
    linked_at         INTEGER NOT NULL,
    last_fetch_at     INTEGER,
    last_fetch_status TEXT
) STRICT;
CREATE INDEX source_links_token_by ON source_links (token_by);

-- CodeAtlas's own credentials: connection (cac_, one project) and indexing (cai_, optionally one library).
CREATE TABLE credentials (
    id           INTEGER PRIMARY KEY,
    hash         BLOB    NOT NULL UNIQUE CHECK (length(hash) = 32),
    kind         TEXT    NOT NULL CHECK (kind IN ('connection', 'indexing')),
    account_id   INTEGER NOT NULL REFERENCES account (id) ON DELETE CASCADE,
    project_id   INTEGER REFERENCES projects (id) ON DELETE CASCADE,
    library_id   INTEGER REFERENCES libraries (id) ON DELETE CASCADE,
    label        TEXT    NOT NULL DEFAULT '' CHECK (length(label) <= 100),
    hint         TEXT    NOT NULL,
    via          TEXT    NOT NULL DEFAULT 'web' CHECK (via IN ('web', 'device')),
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    revoked_at   INTEGER,
    CHECK ((kind = 'connection') = (project_id IS NOT NULL)),
    CHECK (kind = 'indexing' OR library_id IS NULL)
) STRICT;
CREATE INDEX credentials_account ON credentials (account_id, kind);

CREATE TABLE versions (
    id                      INTEGER PRIMARY KEY,
    lib_id                  INTEGER NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
    version                 TEXT    NOT NULL,
    status                  TEXT    NOT NULL DEFAULT 'ready' CHECK (status IN ('indexing', 'ready')),
    root                    TEXT    NOT NULL DEFAULT '',
    indexed_at              INTEGER,
    language_version        TEXT,
    language_version_source TEXT,
    channel                 TEXT    NOT NULL DEFAULT 'upload' CHECK (channel IN ('upload', 'git', 'agent', 'api', 'hook')),
    source_ref              TEXT,
    indexed_by              INTEGER REFERENCES account (id) ON DELETE SET NULL,
    UNIQUE (lib_id, version)
) STRICT;

CREATE TABLE symbols (
    id           INTEGER PRIMARY KEY,
    lib_id       INTEGER NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
    key          TEXT    NOT NULL,
    content_hash TEXT    NOT NULL,
    kind         TEXT    NOT NULL,
    package      TEXT    NOT NULL,
    owner        TEXT    NOT NULL,
    name         TEXT    NOT NULL,
    fqn          TEXT    NOT NULL,
    signature    TEXT    NOT NULL,
    modifiers    TEXT    NOT NULL,
    visibility   TEXT    NOT NULL,
    is_static    INTEGER NOT NULL,
    return_type  TEXT    NOT NULL,
    params       TEXT    NOT NULL, -- JSON
    throws       TEXT    NOT NULL, -- JSON
    extends      TEXT    NOT NULL, -- JSON
    javadoc      TEXT    NOT NULL,
    source       TEXT    NOT NULL,
    calls        TEXT    NOT NULL, -- JSON
    search_text  TEXT    NOT NULL,
    annotations  TEXT    NOT NULL, -- JSON
    deprecated   TEXT              -- NULL: not deprecated; '' or the reason
) STRICT;
CREATE INDEX sym_owner ON symbols (lib_id, package, owner);
CREATE INDEX sym_name ON symbols (lib_id, name);
CREATE INDEX sym_key ON symbols (lib_id, key, content_hash);
CREATE INDEX sym_fqn ON symbols (fqn);
CREATE INDEX sym_kind ON symbols (lib_id, kind);

CREATE TABLE symbol_versions (
    symbol_id   INTEGER NOT NULL REFERENCES symbols (id) ON DELETE CASCADE,
    version_id  INTEGER NOT NULL REFERENCES versions (id) ON DELETE CASCADE,
    file        TEXT    NOT NULL,
    line_start  INTEGER NOT NULL,
    line_end    INTEGER NOT NULL,
    usage_count INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (version_id, symbol_id)
) STRICT;
CREATE INDEX sv_symbol ON symbol_versions (symbol_id);

CREATE TABLE callsites (
    id         INTEGER PRIMARY KEY,
    version_id INTEGER NOT NULL REFERENCES versions (id) ON DELETE CASCADE,
    symbol_id  INTEGER,
    receiver   TEXT    NOT NULL,
    name       TEXT    NOT NULL,
    argc       INTEGER NOT NULL,
    file       TEXT    NOT NULL,
    line       INTEGER NOT NULL,
    enclosing  TEXT    NOT NULL,
    snippet    TEXT    NOT NULL
) STRICT;
CREATE INDEX cs_symbol ON callsites (symbol_id, version_id);
CREATE INDEX cs_version ON callsites (version_id);

CREATE TABLE files (
    version_id INTEGER NOT NULL REFERENCES versions (id) ON DELETE CASCADE,
    path       TEXT    NOT NULL,
    content    TEXT    NOT NULL,
    PRIMARY KEY (version_id, path)
) STRICT;

-- vec: 384 little-endian float32 values.
CREATE TABLE embeddings (
    symbol_id INTEGER PRIMARY KEY REFERENCES symbols (id) ON DELETE CASCADE,
    lib_id    INTEGER NOT NULL,
    vec       BLOB    NOT NULL CHECK (length(vec) = 1536)
) STRICT;
CREATE INDEX emb_lib ON embeddings (lib_id);

CREATE TABLE summaries (
    lib_id            INTEGER NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
    key               TEXT    NOT NULL,
    content_hash      TEXT    NOT NULL,
    text              TEXT    NOT NULL,
    origin_account_id INTEGER REFERENCES account (id) ON DELETE SET NULL,
    model             TEXT    NOT NULL DEFAULT '',
    created_at        INTEGER NOT NULL,
    PRIMARY KEY (lib_id, key, content_hash)
) STRICT;

CREATE TABLE notes (
    id                INTEGER PRIMARY KEY,
    lib_id            INTEGER NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
    fqn               TEXT    NOT NULL,
    version_range     TEXT    NOT NULL DEFAULT '*',
    text              TEXT    NOT NULL,
    author_account_id INTEGER REFERENCES account (id) ON DELETE SET NULL,
    author            TEXT    NOT NULL DEFAULT '',
    project_id        INTEGER REFERENCES projects (id) ON DELETE SET NULL,
    kind              TEXT    NOT NULL DEFAULT 'note',
    created_at        INTEGER NOT NULL
) STRICT;
CREATE INDEX notes_fqn ON notes (lib_id, fqn);

CREATE TABLE requests (
    id              INTEGER PRIMARY KEY,
    at              INTEGER NOT NULL,
    account_id      INTEGER REFERENCES account (id) ON DELETE CASCADE,
    project_id      INTEGER REFERENCES projects (id) ON DELETE SET NULL,
    channel         TEXT    NOT NULL DEFAULT 'mcp',
    tool            TEXT    NOT NULL,
    query           TEXT,
    args            TEXT,
    scope           TEXT,
    verdict         TEXT,
    best_similarity REAL,
    n_results       INTEGER,
    results         TEXT,
    ms              REAL,
    error           TEXT
) STRICT;
CREATE INDEX req_account ON requests (account_id, at);
CREATE INDEX req_at ON requests (at);

CREATE TABLE query_links (
    id         INTEGER PRIMARY KEY,
    request_id INTEGER,
    lib_id     INTEGER NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
    key        TEXT    NOT NULL,
    fqn        TEXT,
    query      TEXT,
    how        TEXT,
    score      REAL,
    at         INTEGER,
    account_id INTEGER REFERENCES account (id) ON DELETE SET NULL,
    UNIQUE (request_id, lib_id, key)
) STRICT;
CREATE INDEX ql_key ON query_links (lib_id, key);

CREATE TABLE jobs (
    id          INTEGER PRIMARY KEY,
    kind        TEXT    NOT NULL CHECK (kind IN ('index', 'git_fetch')),
    library_id  INTEGER REFERENCES libraries (id) ON DELETE CASCADE,
    version     TEXT,
    status      TEXT    NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed')),
    progress    TEXT    NOT NULL DEFAULT '',
    counts      TEXT    NOT NULL DEFAULT '{}', -- JSON
    error       TEXT,
    spec        TEXT    NOT NULL DEFAULT '{}', -- JSON
    created_by  INTEGER REFERENCES account (id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    finished_at INTEGER
) STRICT;
CREATE INDEX jobs_lib ON jobs (library_id, version, status);
