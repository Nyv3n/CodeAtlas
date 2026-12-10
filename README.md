# CodeAtlas

A hosted index of your libraries' source code that coding agents search before they write code, check against
before they finish, and that people browse in a web interface. It runs as one Docker container; members sign in
with Google; every library and project is private until it is shared.

This file explains how to set it up. Running it day to day (backup, upgrade, connecting agents) is in
[docs/operations.md](docs/operations.md).

## What you need

| | |
|---|---|
| **Docker** | Docker Engine 24 or newer with the Compose plugin (Docker Desktop on Windows). The setup script offers to install it if it is missing. |
| **Internet during the build** | The build downloads the base image, the Python packages and the embedding model, each checked against a pinned hash. The running service contacts only Google and the Git hosts an administrator permits. |
| **A Google OAuth client** | Free. It is what lets the site offer "Sign in with Google". [How to create it](#the-google-oauth-client). |
| **An address** | Either just this machine (`http://localhost`), or a host name with a certificate, or a host name behind a reverse proxy that does HTTPS. |

## Set up with the script

The script takes a fresh checkout to a running service. It asks a few questions, writes the configuration,
generates the secret key, builds the image, validates everything and starts the container.

**Linux**

```bash
tools/setup.sh
```

**Windows** (from PowerShell or the Command Prompt; works even when script execution is disabled)

```powershell
tools\setup.cmd
```

It runs six steps:

| Step | What happens | Skipped when |
|---|---|---|
| 1. Docker | Checks that Docker and Compose are installed, running and new enough. Offers to install Docker if it is missing (asks first). | never; it only checks when Docker is there |
| 2. Settings | Asks how the service is reached, the administrator emails and the Google client ID. Writes `docker/.env`. | already answered |
| 3. Secrets | Generates the secret key, asks for the Google client secret (input hidden) and, with your own certificate, copies it. Writes `docker/secrets/`. | the files exist |
| 4. Image | Builds `codeatlas:2.0.0`. | the image exists and was built from this version of the source |
| 5. Check | Lets the service validate the configuration and load the model once. | already validated with these settings |
| 6. Start | Starts the container and waits until it reports healthy. | never; starting an already running, unchanged service does nothing |

### Stopping and resuming

You can stop at any prompt with Ctrl-C, and a step can fail (no network during the build, a wrong setting).
Run the script again: it continues after the last finished step and does not ask again for what it already has.

- Finished steps are recorded in `docker/.setup-state`.
- Your answers are kept in `docker/.env` and offered as defaults when you repeat a step.
- The secret key is generated once and never replaced. The image is only rebuilt when the source changed.

| Linux | Windows | |
|---|---|---|
| `tools/setup.sh --status` | `tools\setup.cmd -Status` | show what is done; changes nothing |
| `tools/setup.sh --redo settings` | `tools\setup.cmd -Redo settings` | answer the questions again (then the check runs again) |
| `tools/setup.sh --redo secrets` | `tools\setup.cmd -Redo secrets` | replace the Google client secret or the certificate |
| `tools/setup.sh --redo build` | `tools\setup.cmd -Redo build` | rebuild the image |
| `tools/setup.sh --redo check` | `tools\setup.cmd -Redo check` | validate again |
| `tools/setup.sh --reset` | `tools\setup.cmd -Reset` | forget the checkpoints; settings, secrets and the image are kept |

### The three ways to reach the service

The script asks which one you want.

1. **This machine only.** Address `http://localhost:8443`, published on `127.0.0.1` only. No certificate. Good for
   trying it out; nobody else can reach it.
2. **A host name with your own certificate.** The service does HTTPS itself. You give the script the paths of the
   certificate chain and the private key (PEM); it copies them into `docker/secrets/`.
3. **A host name behind a reverse proxy.** The proxy does HTTPS and forwards to `127.0.0.1:8443`. You give the
   script the proxy's address as the container sees it. The proxy must pass `X-Forwarded-For` and
   `X-Forwarded-Proto`, must not buffer `/p/*/mcp`, and must allow uploads up to 200 MB.

### The Google OAuth client

1. Open the Google Cloud console → APIs & Services → Credentials → Create credentials → OAuth client ID →
   **Web application**.
2. Authorised redirect URI: your address followed by `/auth/callback`, exactly, without a trailing slash. For
   example `http://localhost:8443/auth/callback`. The script prints the exact value for your answers.
3. OAuth consent screen: scopes `openid`, `email`, `profile`.
4. Google shows a **client ID** and a **client secret**. The script asks for both.

Who gets in is decided by CodeAtlas, not by Google: only the administrator emails you entered, and the people an
administrator adds later under Admin → Members.

### After the script

Open the address, sign in with an administrator account, create a library and index a release into it. To connect
a coding agent, create a project and open its "Connect an agent" tab.

```bash
docker compose -f docker/compose.yaml logs -f      # follow the log
docker compose -f docker/compose.yaml down         # stop (the data stays in its Docker volume)
tools/setup.sh                                     # start again
```

After pulling a new version of the source, run the script again: it notices the change and offers to rebuild.

## Set up by hand

The script only creates the files below and runs the commands after them. Nothing it writes is hidden elsewhere.

| File | Contents |
|---|---|
| `docker/.env` | Copy of `docker/.env.example` with `ATLAS_PUBLIC_URL`, `ATLAS_GOOGLE_CLIENT_ID`, `ATLAS_ADMIN_EMAILS` and the HTTPS mode filled in |
| `docker/secrets/secret_key` | 32 random bytes, base64. Linux: `head -c 32 /dev/urandom \| base64`. It encrypts stored Git tokens; keep a copy with your backups. |
| `docker/secrets/google_client_secret` | The client secret of the Google OAuth client |
| `docker/secrets/tls_cert.pem`, `tls_key.pem` | Certificate chain and private key for mode 2; empty files in the other modes (Compose mounts them either way) |

On Linux the files in `docker/secrets/` must be readable by the container's user: mode `644` for the files and
`700` for the directory, which is what keeps other users of the host out.

```bash
docker build -f docker/Dockerfile -t codeatlas:2.0.0 .
docker compose -f docker/compose.yaml run --rm atlas check-config
docker compose -f docker/compose.yaml up -d
```

None of these files is committed: `docker/.env`, `docker/secrets/` and `docker/.setup-state` are ignored by Git.

## If something goes wrong

| What you see | What to do |
|---|---|
| The build stops with a hash mismatch | A downloaded file is not the one that was pinned. Do not work around it; check `requirements/MANIFEST.md`. |
| The build cannot download | The machine needs internet access during the build. For a machine without it, build elsewhere and move the image with `docker save` and `docker load`. |
| Step 5 names a setting | Repeat the step it belongs to: `--redo settings` or `--redo secrets`. |
| Google says "redirect_uri_mismatch" | The redirect URI in the Google console must be exactly your address plus `/auth/callback`. |
| "Sign-in was not possible" | The Google account is not an administrator email and not on the allow-list. |
| Linux: "permission denied" talking to Docker | The script falls back to `sudo docker`. To avoid that, add your user to the `docker` group and log in again. |
| The service does not become healthy | The script prints the last log lines. `docker compose -f docker/compose.yaml logs atlas` shows more. |

## Working on CodeAtlas

- Look at the web interface without Docker, Google or model files: `sh tools/dev.sh` (fake sign-in, demo data).
- Tests: `sh tools/test.sh`.
- Both use a Python interpreter that already holds the pinned packages; its path is set at the top of each script
  (`ATLAS_PYTHON` overrides it for the tests).
- Project rules: [CLAUDE.md](CLAUDE.md). Interface behaviour: [docs/gui-spec.md](docs/gui-spec.md). Look and
  colour: [docs/design-guide.md](docs/design-guide.md), [docs/shared-palette.md](docs/shared-palette.md).
- Every third-party artefact with its pin and source: [requirements/MANIFEST.md](requirements/MANIFEST.md).
