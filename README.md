# CodeAtlas

A hosted index of your libraries' source code that coding agents search before they write code, check against
before they finish, and that people browse in a web interface. It runs as one container; members sign in with
OpenID Connect (Google by default); every library and project is private until it is shared.

Built on [webmcp-kit](https://github.com/Nyv3n/webmcp-kit) `v1.2.1`, pinned as the git submodule `webmcp-kit/`
(`git -C webmcp-kit describe --tags --exact-match` prints the tag).

## What you need

| | |
|---|---|
| **Docker** | Docker Engine with Compose v2 (Docker Desktop on Windows and macOS). That is all the setup needs: Go, Node and pnpm are only for development (see [Develop](#develop)). |
| **Internet during the build** | The build fetches the base images, the Go and npm packages, ONNX Runtime and the embedding model, each checked against a pinned hash or digest (`requirements/MANIFEST.md`). The running service contacts only the identity provider and the Git hosts an administrator permits. |
| **An OpenID Connect client** | For Google: a free OAuth client, see [below](#the-google-oauth-client). |
| **An address** | This machine only, a host name with automatic or your own certificates, or a host name behind your own reverse proxy. |

## Set up

```sh
git submodule update --init
scripts/setup.ps1                # Windows PowerShell
sh scripts/setup.sh              # Linux, macOS
```

The setup asks a few questions, writes `.env`, `secrets/` and `deploy/` (compose file, Caddyfile), builds the image,
lets the service validate its configuration and starts it. `--mode local-oidc` runs it on this machine with a
development sign-in provider and test people instead (alice is the admin), for trying it out.

For a team it asks for the public address, the identity provider (issuer, client id and secret), the administrator
emails and how HTTPS is done:

| `CADDY_TLS_MODE` | What runs |
|---|---|
| `acme` | Caddy in front, with automatic certificates for the public host name |
| `own-cert` | Caddy in front, with your certificate and key files |
| `own-proxy` | No Caddy: your reverse proxy forwards to the app's port 8443 (its addresses become `ATLAS_TRUSTED_PROXIES`). It must pass `X-Forwarded-For` and `X-Forwarded-Proto`, must not buffer `/p/*/mcp`, and must accept uploads up to 210 MB. |
| `localhost` | No TLS; this machine only |

The setup remembers finished steps; run it again to continue after an interruption. `--status` shows them,
`--redo <step>` repeats one (`kit docker settings secrets images check start`), `--reset` removes the settings,
secrets and state (never the data volume).

The image's build inputs (the pnpm executable, the Go vendor directory and the pnpm store) come from Go, Node and
pnpm on this machine when they are installed in the pinned versions, otherwise from short-lived containers of the
build's own pinned node and golang images; the output names the source of each. `--container-inputs` uses the
containers even when the tools are installed. Either way the image is the same.

### The Google OAuth client

1. Google Cloud console → APIs & Services → Credentials → Create credentials → OAuth client ID → **Web application**.
2. Authorised redirect URI: your public address followed by `/auth/callback`, exactly, without a trailing slash.
3. OAuth consent screen: scopes `openid`, `email`, `profile`.
4. Give the setup the client ID and the client secret (the secret is stored in `secrets/`, never in `.env`).

Who gets in is decided by CodeAtlas, not by the provider: only the administrator emails you entered, and the people
an administrator adds later under Admin → Members. The provider must report the email as verified.

### Settings

Settings are environment variables `ATLAS_*` in `.env` (secrets also as `*_FILE`). The service checks them at start
and refuses to start with a missing or insecure setting, naming each problem and its fix; check them without starting:

```sh
docker compose -f deploy/compose.yaml --env-file .env run --rm app check-config
```

## Using it

Open the address and sign in with an administrator account. Create a library, then index a release: upload a `.zip`
or `.tar.gz`, link a repository on a Git host an administrator permitted (Admin → Source hosts), or let a script or an
agent send the files. To connect a coding agent, create a project, add the libraries it should know, and open the
project's **Connect an agent** tab: it shows the exact commands for your address.

### Connecting an agent

Each project is its own MCP endpoint, `https://<address>/p/<project>/mcp`.

```sh
# the client signs in through the browser (OAuth); you approve it for this project
claude mcp add --transport http codeatlas https://<address>/p/<project>/mcp

# or with a connection credential from the project page, kept in your environment
claude mcp add --transport http codeatlas https://<address>/p/<project>/mcp --header "Authorization: Bearer $CODEATLAS_TOKEN"
```

Optional editor hook (Claude Code, after every file the agent writes): download `https://<address>/hook/codeatlas-hook.sh`
(or `.ps1` on Windows) into `.claude/`, set `CODEATLAS_HOOK_URL` (shown on the project page) and `CODEATLAS_TOKEN` (a
connection credential) in your shell, and register it in `.claude/settings.json`:

```json
{"hooks": {"PostToolUse": [{"matcher": "Write|Edit|MultiEdit",
  "hooks": [{"type": "command", "command": "sh .claude/codeatlas-hook.sh"}]}]}}
```

### Scripts that index

A script signs in with the device flow (client `codeatlas-script`): it prints a link and a code, a member who may
maintain the library approves it on the page the link opens, and the script receives an indexing token. Tokens can also
be created by hand under Account → Indexing tokens. The script interface is `/api/v1/index/...`; a connected agent can
show the whole guide with its `indexing_guide` tool.

## Running it

```sh
docker compose -f deploy/compose.yaml --env-file .env logs -f app     # follow the log
docker compose -f deploy/compose.yaml --env-file .env down            # stop (the data stays in its volume)
scripts/setup.ps1                                                     # start again (or sh scripts/setup.sh)
```

After pulling a new version, update the submodule (`git submodule update --init`) and run the setup again: it
rebuilds the image. The database is migrated forward at start; a database written by a newer version is refused and
left unchanged.

### Backup and restore

A backup is one consistent, integrity-checked copy of the whole state, taken while the service runs:

```sh
docker compose -f deploy/compose.yaml --env-file .env exec app /app/codeatlas backup /data/backup.db
docker compose -f deploy/compose.yaml --env-file .env cp app:/data/backup.db ./codeatlas-backup.db
```

Keep `secrets/` with your backups: the secret key decrypts the stored Git tokens. To restore, start from an empty data
volume and copy the backup in before the service starts:

```sh
docker compose -f deploy/compose.yaml --env-file .env down
docker volume rm <project>_data        # only after you have checked the backup file; this deletes the current data
docker compose -f deploy/compose.yaml --env-file .env run --rm -v ./codeatlas-backup.db:/restore.db:ro app restore /restore.db
scripts/setup.ps1                      # or sh scripts/setup.sh
```

`restore` refuses a data directory that already holds a database. Request history is kept 90 days
(`ATLAS_RETENTION_REQUESTS_DAYS`), searches with a known outcome 730 days (`ATLAS_RETENTION_OUTCOMES_DAYS`), the audit
log 365 days (`ATLAS_AUDIT_RETENTION_DAYS`); older entries are deleted at
start and every hour.

Three settings tune what a search costs; the defaults are the measured ones:

| Setting | Default | What it does |
|---|---|---|
| `ATLAS_SEARCH_VECTOR_CACHE_MB` | 32 | Memory for the vectors of request texts (queries and code sketches), kept per model and exact text, least recently used out first. The same text is then not read by a model again. It changes no result. 0 keeps none. The memory is part of the Go heap (`GOMEMLIMIT`). |
| `ATLAS_SEARCH_COMMON_WORD_PERCENT` | 50 | An identifier of a code sketch that occurs in more than this share of a library's entries is left out of that library's keyword query; the words of the query itself always stay. Only libraries with at least 1,000 entries are affected. 100 leaves none out. It makes sketch searches cheaper in large libraries; such identifiers carry next to no weight in the keyword ranking. |
| `ATLAS_SEARCH_SKETCH_TOKENS` | 512 | How much of a request's code sketch the code model reads (16 to 512 tokens). Indexed method bodies are always read to 512. A lower value is faster for long sketches and ranks them less well. |

## If something goes wrong

| Symptom | Look at |
|---|---|
| The container does not start | `check-config` (above) names every bad setting; `logs app` shows the rest. |
| `/api/v1/readyz` answers 503 | The database or the embedding model is not usable; the log says which. `/api/v1/healthz` only says the process runs. |
| Sign-in is refused | The person is not on the allow-list, or the provider did not report a verified email. The audit log (Admin → Audit log) records every refusal. |
| An agent gets 401 | Its token expired or was revoked (Account → Agents), or it was approved for another project: each project is its own resource. |
| Fetching from a Git host fails | The host must be permitted (Admin → Source hosts); the library's link shows the last fetch's outcome. |

## Develop

Only for development, not for setting up: Go 1.27.4, Node 26.14.0, pnpm 12.26.0 and golangci-lint 2.15.0 (exact
pins in `requirements/MANIFEST.md`).

```sh
pnpm install --frozen-lockfile
scripts/dev.ps1 help        # or: sh scripts/dev.sh help
scripts/dev.ps1 devidp      # development sign-in provider (one terminal)
scripts/dev.ps1 serve       # the server (another terminal)
scripts/dev.ps1 all         # build, test, lint, web checks and the design check
```

| Path | What |
|---|---|
| `cmd/codeatlas` | the binary: `serve`, `check-config`, `healthcheck [-ready]`, `backup <file>`, `restore <file>` |
| `internal/domain`, `internal/service` | the catalog, projects, credentials, indexing jobs and retrieval rules |
| `internal/index`, `internal/search`, `internal/embed` | extraction (tree-sitter), hybrid search, the ONNX embedding model |
| `internal/storage/sqlite` | the database and its migrations |
| `internal/transport` | REST, MCP and the web shell: thin adapters over the services |
| `web/` | the Svelte web interface (built into the binary) |
| `deploy/`, `.env`, `secrets/` | written by the setup; not in the repository |

Third-party licences: `THIRD_PARTY_NOTICES.md`.
