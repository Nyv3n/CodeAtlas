-- Initial schema. Conceptual model: specs/001-hosted-multiuser-atlas/data-model.md.
-- Index tables keep the proof of concept's names (libraries, versions, symbols, ...): a "release" is a row of versions.

-- ------------------------------------------------------------------ identity and admission
CREATE TABLE members(
  id INTEGER PRIMARY KEY,
  google_sub TEXT NOT NULL UNIQUE,
  email TEXT NOT NULL,
  email_norm TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL DEFAULT 'member' CHECK(role IN ('member','admin')),
  status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','removed')),
  created_at REAL NOT NULL,
  last_login_at REAL);

CREATE TABLE allowlist(
  email_norm TEXT PRIMARY KEY,
  added_by INTEGER REFERENCES members(id),
  added_at REAL NOT NULL,
  note TEXT NOT NULL DEFAULT '');

CREATE TABLE web_sessions(
  id_hash TEXT PRIMARY KEY,
  member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
  csrf_token TEXT NOT NULL,
  created_at REAL NOT NULL,
  last_seen_at REAL NOT NULL,
  expires_at REAL NOT NULL);
CREATE INDEX web_sessions_member ON web_sessions(member_id);

-- ------------------------------------------------------------------ projects
CREATE TABLE projects(
  id INTEGER PRIMARY KEY,
  owner_id INTEGER NOT NULL REFERENCES members(id),
  name TEXT NOT NULL,
  slug TEXT NOT NULL UNIQUE,
  language TEXT NOT NULL DEFAULT 'java',
  language_version TEXT,
  created_at REAL NOT NULL,
  UNIQUE(owner_id, name));

CREATE TABLE project_members(
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
  added_at REAL NOT NULL,
  PRIMARY KEY(project_id, member_id));

-- ------------------------------------------------------------------ libraries and access
CREATE TABLE libraries(
  id INTEGER PRIMARY KEY,
  owner_id INTEGER NOT NULL REFERENCES members(id),
  name TEXT NOT NULL,
  language TEXT NOT NULL,
  visibility TEXT NOT NULL DEFAULT 'private' CHECK(visibility IN ('private','global')),
  kind TEXT NOT NULL DEFAULT 'library' CHECK(kind IN ('library','workspace')),
  workspace_project_id INTEGER REFERENCES projects(id) ON DELETE CASCADE,
  index_gen INTEGER NOT NULL DEFAULT 0,   -- bumped whenever the library's entries or vectors change (cache stamp)
  created_at REAL NOT NULL,
  UNIQUE(owner_id, name),
  CHECK(kind='library' OR visibility='private'),
  CHECK((kind='workspace') = (workspace_project_id IS NOT NULL)));
CREATE UNIQUE INDEX libraries_workspace ON libraries(owner_id, workspace_project_id) WHERE kind='workspace';

CREATE TABLE grants(
  library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
  level TEXT NOT NULL CHECK(level IN ('read','maintain')),
  granted_by INTEGER REFERENCES members(id),
  granted_at REAL NOT NULL,
  PRIMARY KEY(library_id, member_id));
CREATE INDEX grants_member ON grants(member_id);

CREATE TABLE project_libraries(
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  alias TEXT NOT NULL,
  pinned_version TEXT,
  PRIMARY KEY(project_id, library_id),
  UNIQUE(project_id, alias));

CREATE TABLE source_hosts(
  host TEXT PRIMARY KEY,
  platform TEXT NOT NULL CHECK(platform IN ('github','gitlab','gitea')),
  internal INTEGER NOT NULL DEFAULT 0,
  added_by INTEGER REFERENCES members(id),
  added_at REAL NOT NULL);

CREATE TABLE source_links(
  library_id INTEGER PRIMARY KEY REFERENCES libraries(id) ON DELETE CASCADE,
  url TEXT NOT NULL,
  token_enc TEXT NOT NULL,
  linked_by INTEGER REFERENCES members(id),
  linked_at REAL NOT NULL,
  last_fetch_at REAL,
  last_fetch_status TEXT);

-- ------------------------------------------------------------------ credentials
CREATE TABLE oauth_clients(
  client_id TEXT PRIMARY KEY,
  metadata_json TEXT NOT NULL,
  created_at REAL NOT NULL,
  last_used_at REAL);

CREATE TABLE credentials(
  id INTEGER PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL CHECK(kind IN ('access','refresh','connection','indexing')),
  member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
  project_id INTEGER REFERENCES projects(id) ON DELETE CASCADE,
  library_id INTEGER REFERENCES libraries(id) ON DELETE CASCADE,
  client_id TEXT,
  family_id TEXT,
  label TEXT NOT NULL DEFAULT '',
  scopes TEXT NOT NULL DEFAULT '',
  created_at REAL NOT NULL,
  expires_at REAL NOT NULL,
  last_used_at REAL,
  revoked_at REAL,
  CHECK(kind='indexing' OR project_id IS NOT NULL));
CREATE INDEX credentials_member ON credentials(member_id, kind);
CREATE INDEX credentials_family ON credentials(family_id);

CREATE TABLE auth_transactions(
  id_hash TEXT PRIMARY KEY,
  purpose TEXT NOT NULL CHECK(purpose IN ('web','mcp','device')),
  data_json TEXT NOT NULL,
  member_id INTEGER REFERENCES members(id) ON DELETE CASCADE,
  created_at REAL NOT NULL,
  expires_at REAL NOT NULL);

CREATE TABLE consents(
  member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
  client_id TEXT NOT NULL,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  granted_at REAL NOT NULL,
  PRIMARY KEY(member_id, client_id, project_id));

CREATE TABLE authorization_codes(
  code_hash TEXT PRIMARY KEY,
  client_id TEXT NOT NULL,
  member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  data_json TEXT NOT NULL,
  expires_at REAL NOT NULL,
  used_at REAL);

CREATE TABLE device_authorizations(
  device_code_hash TEXT PRIMARY KEY,
  user_code TEXT NOT NULL UNIQUE,
  library_name TEXT,
  status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved','denied','consumed')),
  member_id INTEGER REFERENCES members(id) ON DELETE CASCADE,
  library_id INTEGER REFERENCES libraries(id) ON DELETE CASCADE,
  created_at REAL NOT NULL,
  expires_at REAL NOT NULL,
  last_polled_at REAL);

-- ------------------------------------------------------------------ index content
CREATE TABLE versions(
  id INTEGER PRIMARY KEY,
  lib_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  version TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'ready' CHECK(status IN ('indexing','ready')),
  root TEXT NOT NULL DEFAULT '',
  indexed_at REAL,
  language_version TEXT,
  language_version_source TEXT,
  channel TEXT NOT NULL DEFAULT 'upload' CHECK(channel IN ('upload','git','agent','api','import','hook')),
  source_ref TEXT,
  indexed_by INTEGER REFERENCES members(id),
  UNIQUE(lib_id, version));

CREATE TABLE symbols(
  id INTEGER PRIMARY KEY, lib_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  key TEXT, content_hash TEXT, kind TEXT, package TEXT, owner TEXT,
  name TEXT, fqn TEXT, signature TEXT, modifiers TEXT, visibility TEXT, is_static INTEGER, return_type TEXT,
  params TEXT, throws TEXT, extends TEXT, javadoc TEXT, source TEXT, calls TEXT, search_text TEXT,
  annotations TEXT, deprecated TEXT);
CREATE INDEX sym_owner ON symbols(lib_id, package, owner);
CREATE INDEX sym_name ON symbols(lib_id, name);
CREATE INDEX sym_key ON symbols(lib_id, key, content_hash);
CREATE INDEX sym_fqn ON symbols(fqn);

CREATE TABLE symbol_versions(
  symbol_id INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
  version_id INTEGER NOT NULL REFERENCES versions(id) ON DELETE CASCADE,
  file TEXT, line_start INTEGER, line_end INTEGER, usage_count INTEGER DEFAULT 0,
  PRIMARY KEY(version_id, symbol_id));
CREATE INDEX sv_symbol ON symbol_versions(symbol_id);

CREATE TABLE callsites(
  id INTEGER PRIMARY KEY,
  version_id INTEGER NOT NULL REFERENCES versions(id) ON DELETE CASCADE,
  symbol_id INTEGER, receiver TEXT, name TEXT, argc INTEGER,
  file TEXT, line INTEGER, enclosing TEXT, snippet TEXT);
CREATE INDEX cs_symbol ON callsites(symbol_id, version_id);
CREATE INDEX cs_version ON callsites(version_id);

CREATE TABLE files(
  version_id INTEGER NOT NULL REFERENCES versions(id) ON DELETE CASCADE,
  path TEXT NOT NULL, content TEXT NOT NULL,
  PRIMARY KEY(version_id, path));

CREATE TABLE embeddings(
  symbol_id INTEGER PRIMARY KEY REFERENCES symbols(id) ON DELETE CASCADE,
  lib_id INTEGER NOT NULL,
  vec BLOB NOT NULL);
CREATE INDEX emb_lib ON embeddings(lib_id);

-- ------------------------------------------------------------------ hints (never facts)
CREATE TABLE summaries(
  lib_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  key TEXT NOT NULL, content_hash TEXT NOT NULL, text TEXT NOT NULL,
  origin_member_id INTEGER REFERENCES members(id), model TEXT NOT NULL DEFAULT '', created_at REAL NOT NULL,
  PRIMARY KEY(lib_id, key, content_hash));

CREATE TABLE notes(
  id INTEGER PRIMARY KEY,
  lib_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  fqn TEXT NOT NULL, version_range TEXT NOT NULL DEFAULT '*', text TEXT NOT NULL,
  author_member_id INTEGER REFERENCES members(id), author TEXT NOT NULL DEFAULT '',
  project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
  kind TEXT NOT NULL DEFAULT 'note', created_at REAL NOT NULL);
CREATE INDEX notes_fqn ON notes(lib_id, fqn);

CREATE TABLE requests(
  id INTEGER PRIMARY KEY, ts REAL NOT NULL,
  member_id INTEGER REFERENCES members(id) ON DELETE CASCADE,
  project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
  channel TEXT NOT NULL DEFAULT 'mcp',
  tool TEXT, query TEXT, args TEXT, scope TEXT, verdict TEXT,
  best_similarity REAL, n_results INTEGER, results TEXT, ms REAL, error TEXT);
CREATE INDEX req_member ON requests(member_id, ts);

CREATE TABLE query_links(
  id INTEGER PRIMARY KEY, request_id INTEGER,
  lib_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  key TEXT NOT NULL, fqn TEXT, query TEXT, how TEXT, score REAL, ts REAL,
  member_id INTEGER REFERENCES members(id) ON DELETE SET NULL,
  UNIQUE(request_id, lib_id, key));
CREATE INDEX ql_key ON query_links(lib_id, key);

-- ------------------------------------------------------------------ logs and jobs
CREATE TABLE audit_events(
  id INTEGER PRIMARY KEY, ts REAL NOT NULL,
  actor_member_id INTEGER, actor_label TEXT NOT NULL,
  action TEXT NOT NULL, target_type TEXT NOT NULL DEFAULT '', target TEXT NOT NULL DEFAULT '',
  outcome TEXT NOT NULL CHECK(outcome IN ('ok','denied','failed')),
  remote_addr TEXT NOT NULL DEFAULT '', detail_json TEXT NOT NULL DEFAULT '{}');
CREATE INDEX audit_ts ON audit_events(ts);

CREATE TABLE jobs(
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL CHECK(kind IN ('index','import','git_fetch')),
  library_id INTEGER REFERENCES libraries(id) ON DELETE CASCADE,
  version TEXT,
  status TEXT NOT NULL DEFAULT 'queued' CHECK(status IN ('queued','running','done','failed')),
  progress TEXT NOT NULL DEFAULT '', counts_json TEXT NOT NULL DEFAULT '{}', error TEXT,
  spec_json TEXT NOT NULL DEFAULT '{}',
  created_by INTEGER REFERENCES members(id), created_at REAL NOT NULL, finished_at REAL);
CREATE INDEX jobs_lib ON jobs(library_id, version, status);
