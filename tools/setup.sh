#!/usr/bin/env bash
# CodeAtlas interactive setup for Linux (the Windows twin is tools/setup.ps1; keep the two in step).
#
# Takes a fresh checkout to a running container: checks Docker, asks for the settings, creates the secret files,
# builds the image, validates the configuration and starts the service. Explained in README.md.
#
#   - Resumable: every finished step is recorded in docker/.setup-state; a second run continues after the last
#     finished step. Answers are kept in docker/.env and offered as defaults when a step is repeated.
#   - Nothing is installed, generated or built twice: Docker, the secret key and the image are reused when present.
#   - Secrets are only ever written to docker/secrets/ (never to the state file, never printed).
#
#   tools/setup.sh                 run or resume
#   tools/setup.sh --status        show what is done, change nothing
#   tools/setup.sh --redo STEP     repeat one step: settings | secrets | build | check
#   tools/setup.sh --reset         forget the checkpoints (settings, secrets and the image are kept)
set -u

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DOCKER_DIR="$ROOT/docker"
ENV_FILE="$DOCKER_DIR/.env"
SECRETS="$DOCKER_DIR/secrets"
STATE="$DOCKER_DIR/.setup-state"
COMPOSE_FILE="$DOCKER_DIR/compose.yaml"
IMAGE="codeatlas:2.0.0"
MIN_DOCKER=24
STEPS="settings secrets build check"
DOCKER=(docker)
REDO=""

if [ -t 1 ]; then B=$'\033[1m'; G=$'\033[32m'; Y=$'\033[33m'; R=$'\033[31m'; N=$'\033[0m'; else B=""; G=""; Y=""; R=""; N=""; fi
head_() { printf '\n%s== %s ==%s\n' "$B" "$1" "$N"; }
ok()    { printf '%s  ok%s   %s\n' "$G" "$N" "$1"; }
info()  { printf '       %s\n' "$1"; }
warn()  { printf '%s  note%s %s\n' "$Y" "$N" "$1"; }
die()   { printf '%s  stop%s %s\n' "$R" "$N" "$1" >&2; printf '       Fix this and run tools/setup.sh again: it continues where it stopped.\n' >&2; exit 1; }

# ---------------------------------------------------------------- state (checkpoints) and settings (docker/.env)
kv_get() { [ -f "$1" ] && grep -E "^$2=" "$1" | tail -n 1 | cut -d= -f2- || true; }
kv_set() {
  local file="$1" key="$2" value="$3" tmp
  tmp="$(mktemp)"
  [ -f "$file" ] && grep -vE "^$key=" "$file" > "$tmp"
  printf '%s=%s\n' "$key" "$value" >> "$tmp"
  cat "$tmp" > "$file"; rm -f "$tmp"
}
state_get()  { kv_get "$STATE" "$1"; }
state_set()  { kv_set "$STATE" "$1" "$2"; }
is_done()    { [ "$(state_get "done_$1")" = "1" ]; }
mark_done()  { state_set "done_$1" 1; }
invalidate() { local s; for s in "$@"; do state_set "done_$s" 0; done; }
env_get()    { kv_get "$ENV_FILE" "$1"; }
env_set()    { kv_set "$ENV_FILE" "$1" "$2"; }

# ---------------------------------------------------------------- prompts
ask() {            # ask "Question" "default" -> $REPLY (the default on plain Enter)
  local answer
  if [ -n "${2:-}" ]; then printf '  %s [%s]: ' "$1" "$2"; else printf '  %s: ' "$1"; fi
  IFS= read -r answer || die "no input (setup needs an interactive terminal)"
  REPLY="${answer:-${2:-}}"
}
ask_yes() {        # ask_yes "Question" y|n
  local hint="y/N"; [ "$2" = "y" ] && hint="Y/n"
  while true; do
    ask "$1 ($hint)" ""
    case "${REPLY:-$2}" in y|Y|yes|Yes) return 0 ;; n|N|no|No) return 1 ;; esac
  done
}
ask_secret() {     # ask_secret "Question" -> $REPLY, not echoed
  printf '  %s (input is hidden): ' "$1"
  IFS= read -rs REPLY || die "no input"
  printf '\n'
}
choose() {         # choose "default number" "option 1" "option 2" ... -> $REPLY (number)
  local def="$1" i=1; shift
  for o in "$@"; do printf '    %s) %s\n' "$i" "$o"; i=$((i + 1)); done
  while true; do
    ask "Choose 1-$#" "$def"
    case "$REPLY" in ''|*[!0-9]*) ;; *) [ "$REPLY" -ge 1 ] && [ "$REPLY" -le $# ] && return 0 ;; esac
  done
}

# ---------------------------------------------------------------- step 1: Docker (checked on every run)
dk()      { "${DOCKER[@]}" "$@"; }
compose() { dk compose -f "$COMPOSE_FILE" "$@"; }

step_docker() {
  head_ "1/6 Docker"
  if ! command -v docker >/dev/null 2>&1; then
    warn "Docker is not installed."
    info "Docker's own install script (https://get.docker.com) sets up Docker Engine and the Compose plugin."
    info "It needs sudo and downloads packages from Docker's repository for your distribution."
    ask_yes "Download and run it now?" n || die "Install Docker Engine $MIN_DOCKER or newer (https://docs.docker.com/engine/install/)."
    local script; script="$(mktemp)"
    if command -v curl >/dev/null 2>&1; then curl -fsSL https://get.docker.com -o "$script" || die "download failed"
    elif command -v wget >/dev/null 2>&1; then wget -qO "$script" https://get.docker.com || die "download failed"
    else die "neither curl nor wget is available to fetch the install script"; fi
    sudo sh "$script" || die "the Docker install script failed"
    rm -f "$script"
    command -v docker >/dev/null 2>&1 || die "docker is still not on the PATH"
    ok "Docker installed"
  else
    ok "Docker is installed (not installing anything)"
  fi

  if ! dk info >/dev/null 2>&1; then
    if command -v systemctl >/dev/null 2>&1 && ! systemctl is-active --quiet docker 2>/dev/null; then
      warn "The Docker service is not running."
      if ask_yes "Start it now (sudo systemctl start docker)?" y; then sudo systemctl start docker || die "could not start Docker"; fi
    fi
    if ! dk info >/dev/null 2>&1; then
      if sudo docker info >/dev/null 2>&1; then
        DOCKER=(sudo docker)
        warn "Your user may not use Docker directly; using 'sudo docker'. (To avoid this: sudo usermod -aG docker \$USER, then log in again.)"
      else
        die "Docker does not answer ('docker info' fails). Start the Docker service and check your permissions."
      fi
    fi
  fi

  local version major
  version="$(dk version --format '{{.Server.Version}}' 2>/dev/null)"
  major="${version%%.*}"
  case "$major" in ''|*[!0-9]*) die "cannot read the Docker version" ;; esac
  [ "$major" -ge "$MIN_DOCKER" ] || die "Docker $version is too old: the build needs Docker Engine $MIN_DOCKER or newer."
  dk compose version >/dev/null 2>&1 || die "the Compose plugin is missing ('docker compose version' fails). Install the package docker-compose-plugin."
  ok "Docker $version with Compose"
}

# ---------------------------------------------------------------- step 2: settings -> docker/.env
valid_emails() {
  local e; local IFS=','
  for e in $1; do
    e="$(printf '%s' "$e" | tr -d ' ')"
    case "$e" in *@*@*|@*|*@|'') return 1 ;; *@*) ;; *) return 1 ;; esac
  done
  [ -n "$1" ]
}

show_settings() {
  info "address        $(env_get ATLAS_PUBLIC_URL)"
  info "mode           $(state_get tls_mode)"
  info "administrators $(env_get ATLAS_ADMIN_EMAILS)"
  info "Google client  $(env_get ATLAS_GOOGLE_CLIENT_ID)"
}

step_settings() {
  head_ "2/6 Settings"
  if is_done settings && [ "$REDO" != "settings" ]; then
    ok "already answered (change with: tools/setup.sh --redo settings)"; show_settings; return 0
  fi
  local mode def url port emails client proxies
  info "How will people reach the service?"
  case "$(state_get tls_mode)" in tls) def=2 ;; proxy) def=3 ;; *) def=1 ;; esac
  choose "$def" \
    "Try it on this machine only (http://localhost, no certificate needed)" \
    "On a host name, with my own certificate (the service does HTTPS itself)" \
    "On a host name, behind a reverse proxy that does HTTPS"
  case "$REPLY" in 1) mode=local ;; 2) mode=tls ;; *) mode=proxy ;; esac

  if [ "$mode" = local ]; then
    port="$(env_get ATLAS_PUBLISH)"; port="${port##*:}"
    while true; do
      ask "Port on this machine" "${port:-8443}"
      case "$REPLY" in ''|*[!0-9]*) ;; *) break ;; esac
    done
    port="$REPLY"; url="http://localhost:$port"
    env_set ATLAS_PUBLISH "127.0.0.1:$port"; env_set ATLAS_TLS_CERT_FILE ""; env_set ATLAS_TLS_KEY_FILE ""; env_set ATLAS_TRUSTED_PROXIES ""
  else
    def="$(env_get ATLAS_PUBLIC_URL)"; case "$def" in https://*) ;; *) def="" ;; esac
    while true; do
      ask "External address, for example https://atlas.example.org" "$def"
      url="${REPLY%/}"
      printf '%s' "$url" | grep -Eq '^https://[A-Za-z0-9.-]+(:[0-9]+)?$' && break
      warn "It must look like https://host or https://host:port, without a path."
    done
    if [ "$mode" = tls ]; then
      port="$(env_get ATLAS_PUBLISH)"; case "$port" in ''|*[!0-9]*) port=8443 ;; esac
      ask "Port to publish on this host (443 for a plain https:// address)" "$port"
      env_set ATLAS_PUBLISH "$REPLY"
      env_set ATLAS_TLS_CERT_FILE /run/secrets/tls_cert; env_set ATLAS_TLS_KEY_FILE /run/secrets/tls_key; env_set ATLAS_TRUSTED_PROXIES ""
    else
      proxies="$(env_get ATLAS_TRUSTED_PROXIES)"
      info "The proxy's address as the container sees it. For a proxy on this host that is usually the gateway"
      info "of the Compose network (172.18.0.1); check with: docker network inspect codeatlas_default"
      while true; do
        ask "Trusted proxy address(es), comma separated" "${proxies:-172.18.0.1}"
        case "$REPLY" in ''|*'*'*) warn "List real addresses; '*' is refused." ;; *) break ;; esac
      done
      env_set ATLAS_TRUSTED_PROXIES "$REPLY"; env_set ATLAS_PUBLISH "127.0.0.1:8443"
      env_set ATLAS_TLS_CERT_FILE ""; env_set ATLAS_TLS_KEY_FILE ""
    fi
  fi
  env_set ATLAS_PUBLIC_URL "$url"
  state_set tls_mode "$mode"

  emails="$(env_get ATLAS_ADMIN_EMAILS)"; [ "$emails" = "you@example.org" ] && emails=""
  while true; do
    ask "Administrator email(s), comma separated (Google accounts)" "$emails"
    valid_emails "$REPLY" && break
    warn "Enter at least one email address."
  done
  env_set ATLAS_ADMIN_EMAILS "$(printf '%s' "$REPLY" | tr -d ' ')"

  info "Sign-in needs a Google OAuth client (free). In the Google Cloud console: APIs & Services > Credentials >"
  info "Create credentials > OAuth client ID > Web application, with this authorised redirect URI:"
  info "    ${B}$url/auth/callback${N}"
  client="$(env_get ATLAS_GOOGLE_CLIENT_ID)"
  while true; do
    ask "Client ID" "$client"
    [ -n "$REPLY" ] && break
  done
  case "$REPLY" in *.apps.googleusercontent.com) ;; *) warn "Client IDs normally end in .apps.googleusercontent.com; keeping what you entered." ;; esac
  env_set ATLAS_GOOGLE_CLIENT_ID "$REPLY"

  mark_done settings; invalidate secrets check
  ok "written to docker/.env"
}

# ---------------------------------------------------------------- step 3: secrets -> docker/secrets/
step_secrets() {
  head_ "3/6 Secrets"
  if is_done secrets && [ "$REDO" != "secrets" ]; then ok "already in place (change with: tools/setup.sh --redo secrets)"; return 0; fi
  mkdir -p "$SECRETS" && chmod 700 "$SECRETS" || die "cannot create $SECRETS"
  # The files are world-readable on purpose: the container reads them as its own unprivileged user. The directory
  # above them is private to you, which is what keeps other users of this host out.
  umask 022

  if [ -s "$SECRETS/secret_key" ]; then
    ok "secret key exists (kept; it must never change once data exists)"
  else
    head -c 32 /dev/urandom | base64 | tr -d '\n' > "$SECRETS/secret_key" || die "cannot write the secret key"
    ok "secret key generated"
    warn "Keep a copy of docker/secrets/secret_key with your backups, stored separately from them."
  fi

  if [ -s "$SECRETS/google_client_secret" ] && { [ "$REDO" != "secrets" ] || ! ask_yes "Replace the stored Google client secret?" n; }; then
    ok "Google client secret exists (kept)"
  else
    while true; do
      ask_secret "Client secret of the Google OAuth client"
      [ -n "$REPLY" ] && break
    done
    printf '%s' "$REPLY" > "$SECRETS/google_client_secret" || die "cannot write the client secret"
    REPLY=""
    ok "Google client secret stored"
  fi

  if [ "$(state_get tls_mode)" = tls ]; then
    if [ -s "$SECRETS/tls_cert.pem" ] && [ -s "$SECRETS/tls_key.pem" ] && { [ "$REDO" != "secrets" ] || ! ask_yes "Replace the stored certificate and key?" n; }; then
      ok "certificate and key exist (kept)"
    else
      local cert key
      while true; do
        ask "Path of the certificate chain (PEM)" ""; cert="$REPLY"
        ask "Path of its private key (PEM)" ""; key="$REPLY"
        if grep -q "BEGIN CERTIFICATE" "$cert" 2>/dev/null && grep -q "PRIVATE KEY" "$key" 2>/dev/null; then break; fi
        warn "Those are not a readable PEM certificate and private key."
      done
      cp "$cert" "$SECRETS/tls_cert.pem" && cp "$key" "$SECRETS/tls_key.pem" || die "cannot copy the certificate"
      ok "certificate and key copied (renewal: tools/setup.sh --redo secrets, then restart)"
    fi
  else
    # Compose mounts both files in every mode; in this mode they are never read.
    [ -e "$SECRETS/tls_cert.pem" ] || : > "$SECRETS/tls_cert.pem"
    [ -e "$SECRETS/tls_key.pem" ] || : > "$SECRETS/tls_key.pem"
    ok "no certificate needed in this mode"
  fi
  chmod 644 "$SECRETS"/* 2>/dev/null
  mark_done secrets; invalidate check
}

# ---------------------------------------------------------------- step 4: image
fingerprint() {    # identifies what the image is built from; "unknown" outside a git checkout, "changed" with local edits
  command -v git >/dev/null 2>&1 && git -C "$ROOT" rev-parse --git-dir >/dev/null 2>&1 || { echo unknown; return; }
  if [ -n "$(git -C "$ROOT" status --porcelain -- atlas requirements/runtime.lock docker/Dockerfile 2>/dev/null)" ]; then echo changed; return; fi
  git -C "$ROOT" rev-parse HEAD:atlas HEAD:requirements/runtime.lock HEAD:docker/Dockerfile 2>/dev/null | tr '\n' '-'
}

step_build() {
  head_ "4/6 Image"
  local now built have=no
  now="$(fingerprint)"; built="$(state_get built_from)"
  dk image inspect "$IMAGE" >/dev/null 2>&1 && have=yes
  if [ "$have" = yes ] && [ "$REDO" != "build" ]; then
    if [ "$now" = "$built" ] && [ "$now" != unknown ] && [ "$now" != changed ]; then
      ok "$IMAGE is already built from this version (not rebuilding)"; return 0
    fi
    if [ "$now" = unknown ] || [ -z "$built" ]; then
      ask_yes "$IMAGE exists, but it is not known what it was built from. Rebuild?" n || { ok "keeping the existing image"; return 0; }
    else
      ask_yes "The source changed since $IMAGE was built. Rebuild?" y || { warn "keeping the older image"; return 0; }
    fi
  fi
  info "Building $IMAGE. The first build downloads the base image, the Python packages and the model"
  info "(a few hundred MB), each checked against a pinned hash. Later builds reuse Docker's cache."
  (cd "$ROOT" && dk build -f docker/Dockerfile -t "$IMAGE" .) || die "the image build failed (see the output above)"
  state_set built_from "$now"; invalidate check
  ok "$IMAGE built"
}

# ---------------------------------------------------------------- step 5: validate, step 6: start
step_check() {
  head_ "5/6 Configuration check"
  if is_done check && [ "$REDO" != "check" ]; then ok "already validated with these settings"; return 0; fi
  compose run --rm atlas check-config || die "the service rejected the configuration (message above). Usually: tools/setup.sh --redo settings, or --redo secrets."
  mark_done check
  ok "configuration and model are valid"
}

step_start() {
  head_ "6/6 Start"
  compose up -d || die "could not start the container"
  local id status="" i=0
  id="$(compose ps -q atlas 2>/dev/null)"
  printf '       waiting for the service '
  while [ $i -lt 45 ]; do
    status="$(dk inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$id" 2>/dev/null)"
    case "$status" in healthy) break ;; exited|dead|unhealthy) break ;; esac
    printf '.'; sleep 2; i=$((i + 1))
  done
  printf '\n'
  if [ "$status" != healthy ]; then
    compose logs --tail 30 atlas
    die "the service did not become healthy (state: ${status:-unknown}); its last log lines are above."
  fi
  local url; url="$(env_get ATLAS_PUBLIC_URL)"
  ok "CodeAtlas is running"
  printf '\n  Open        %s%s%s\n' "$B" "$url" "$N"
  printf '  Sign in as  %s\n' "$(env_get ATLAS_ADMIN_EMAILS)"
  printf '  Google must list this redirect URI:  %s/auth/callback\n' "$url"
  printf '  Logs: docker compose -f docker/compose.yaml logs -f     Stop: docker compose -f docker/compose.yaml down\n\n'
}

# ---------------------------------------------------------------- main
status() {
  printf 'CodeAtlas setup, state in docker/.setup-state\n'
  local s
  for s in $STEPS; do
    if [ "$s" = build ]; then                       # the image itself is the checkpoint of the build step
      if docker image inspect "$IMAGE" >/dev/null 2>&1 || sudo -n docker image inspect "$IMAGE" >/dev/null 2>&1; then printf '  done     build (%s exists)\n' "$IMAGE"; else printf '  pending  build\n'; fi
    elif is_done "$s"; then printf '  done     %s\n' "$s"; else printf '  pending  %s\n' "$s"; fi
  done
  [ -f "$ENV_FILE" ] && show_settings
}

case "${1:-}" in
  "") ;;
  --status) status; exit 0 ;;
  --reset) rm -f "$STATE"; echo "Checkpoints cleared. Settings, secrets and the image are kept."; exit 0 ;;
  --redo)
    case " $STEPS " in *" ${2:-} "*) REDO="$2" ;; *) echo "usage: tools/setup.sh --redo settings|secrets|build|check" >&2; exit 2 ;; esac ;;
  -h|--help) sed -n '2,16p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
  *) echo "unknown option $1 (try --help)" >&2; exit 2 ;;
esac

[ -f "$COMPOSE_FILE" ] || die "docker/compose.yaml not found: run this from a checkout of the repository"
printf '%sCodeAtlas setup%s  (resumable; Ctrl-C is safe at any prompt)\n' "$B" "$N"
step_docker
step_settings
step_secrets
step_build
step_check
step_start
