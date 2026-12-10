# CodeAtlas interactive setup for Windows (the Linux twin is tools/setup.sh; keep the two in step).
#
# Takes a fresh checkout to a running container: checks Docker, asks for the settings, creates the secret files,
# builds the image, validates the configuration and starts the service. Explained in README.md.
#
#   - Resumable: every finished step is recorded in docker\.setup-state; a second run continues after the last
#     finished step. Answers are kept in docker\.env and offered as defaults when a step is repeated.
#   - Nothing is installed, generated or built twice: Docker, the secret key and the image are reused when present.
#   - Secrets are only ever written to docker\secrets\ (never to the state file, never printed).
#
#   tools\setup.cmd                 run or resume (starts this script; works with script execution disabled)
#   tools\setup.cmd -Status         show what is done, change nothing
#   tools\setup.cmd -Redo STEP      repeat one step: settings | secrets | build | check
#   tools\setup.cmd -Reset          forget the checkpoints (settings, secrets and the image are kept)
#
# Written for Windows PowerShell 5.1 and newer.
param(
    [switch]$Status,
    [switch]$Reset,
    [ValidateSet('', 'settings', 'secrets', 'build', 'check')][string]$Redo = ''
)
$ErrorActionPreference = 'Continue'

$Root = Split-Path -Parent $PSScriptRoot
$DockerDir = Join-Path $Root 'docker'
$EnvFile = Join-Path $DockerDir '.env'
$Secrets = Join-Path $DockerDir 'secrets'
$State = Join-Path $DockerDir '.setup-state'
$ComposeFile = Join-Path $DockerDir 'compose.yaml'
$Image = 'codeatlas:2.0.0'
$MinDocker = 24
$Steps = 'settings', 'secrets', 'build', 'check'
$Utf8 = New-Object System.Text.UTF8Encoding($false)      # no byte-order mark: Compose and the service read these files

function Write-Head($t) { Write-Host ''; Write-Host "== $t ==" -ForegroundColor White }
function Write-Ok($t) { Write-Host '  ok   ' -ForegroundColor Green -NoNewline; Write-Host $t }
function Write-Info($t) { Write-Host "       $t" }
function Write-Note($t) { Write-Host '  note ' -ForegroundColor Yellow -NoNewline; Write-Host $t }
function Stop-Setup($t) {
    Write-Host '  stop ' -ForegroundColor Red -NoNewline; Write-Host $t
    Write-Host '       Fix this and run tools\setup.cmd again: it continues where it stopped.'
    exit 1
}

# ---------------------------------------------------------------- state (checkpoints) and settings (docker\.env)
function Get-Kv($file, $key) {
    if (-not (Test-Path -LiteralPath $file)) { return '' }
    $value = ''
    foreach ($line in [System.IO.File]::ReadAllLines($file)) {
        if ($line.StartsWith("$key=")) { $value = $line.Substring($key.Length + 1) }
    }
    return $value
}
function Set-Kv($file, $key, $value) {
    $lines = @()
    if (Test-Path -LiteralPath $file) { $lines = @([System.IO.File]::ReadAllLines($file) | Where-Object { -not $_.StartsWith("$key=") }) }
    $lines += "$key=$value"
    [System.IO.File]::WriteAllText($file, (($lines -join "`n") + "`n"), $Utf8)
}
function Get-State($key) { Get-Kv $State $key }
function Set-State($key, $value) { Set-Kv $State $key $value }
function Test-Done($step) { (Get-State "done_$step") -eq '1' }
function Set-Done($step) { Set-State "done_$step" '1' }
function Clear-Done { foreach ($s in $args) { Set-State "done_$s" '0' } }
function Get-Setting($key) { Get-Kv $EnvFile $key }
function Set-Setting($key, $value) { Set-Kv $EnvFile $key $value }
function Write-Secret($name, $text) { [System.IO.File]::WriteAllText((Join-Path $Secrets $name), $text, $Utf8) }
function Test-Filled($name) { $p = Join-Path $Secrets $name; (Test-Path -LiteralPath $p) -and ((Get-Item -LiteralPath $p).Length -gt 0) }

# ---------------------------------------------------------------- prompts
function Read-Answer($question, $default) {
    if ($default) { $answer = Read-Host "  $question [$default]" } else { $answer = Read-Host "  $question" }
    if ($null -eq $answer) { Stop-Setup 'no input (setup needs an interactive terminal)' }
    if ($answer -eq '') { return [string]$default }
    return $answer
}
function Read-Yes($question, $default) {
    if ($default -eq 'y') { $hint = 'Y/n' } else { $hint = 'y/N' }
    while ($true) {
        $a = Read-Answer "$question ($hint)" ''
        if ($a -eq '') { $a = $default }
        if ($a -match '^(y|yes)$') { return $true }
        if ($a -match '^(n|no)$') { return $false }
    }
}
function Read-SecretText($question) {
    $secure = Read-Host "  $question (input is hidden)" -AsSecureString
    $ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
    try { return [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr) } finally { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr) }
}
function Read-Choice($default, $options) {
    for ($i = 0; $i -lt $options.Count; $i++) { Write-Host ("    {0}) {1}" -f ($i + 1), $options[$i]) }
    while ($true) {
        $a = Read-Answer "Choose 1-$($options.Count)" $default
        if ($a -match '^\d+$' -and [int]$a -ge 1 -and [int]$a -le $options.Count) { return [int]$a }
    }
}

# ---------------------------------------------------------------- step 1: Docker (checked on every run)
function Invoke-Compose { & docker compose -f $ComposeFile @args }
function Test-Docker { & docker info *> $null; return ($LASTEXITCODE -eq 0) }

function Step-Docker {
    Write-Head '1/6 Docker'
    if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
        Write-Note 'Docker is not installed.'
        if (Get-Command winget -ErrorAction SilentlyContinue) {
            Write-Info 'Docker Desktop can be installed with winget (package Docker.DockerDesktop, from Docker Inc.).'
            if (Read-Yes 'Install Docker Desktop now?' 'n') {
                & winget install --exact --id Docker.DockerDesktop
                if ($LASTEXITCODE -ne 0) { Stop-Setup 'winget could not install Docker Desktop' }
                Stop-Setup 'Docker Desktop is installed. Start it once (it may ask you to sign out or restart), then run setup again.'
            }
        }
        Stop-Setup "Install Docker Desktop (https://docs.docker.com/desktop/setup/install/windows-install/), start it, then run setup again."
    }
    Write-Ok 'Docker is installed (not installing anything)'
    while (-not (Test-Docker)) {
        Write-Note "Docker does not answer. Start Docker Desktop and wait until it says 'Engine running'."
        if (-not (Read-Yes 'Try again?' 'y')) { Stop-Setup 'Docker is not running' }
    }
    $version = (& docker version --format '{{.Server.Version}}' 2>$null | Select-Object -First 1)
    if ("$version" -notmatch '^(\d+)\.') { Stop-Setup 'cannot read the Docker version' }
    if ([int]$Matches[1] -lt $MinDocker) { Stop-Setup "Docker $version is too old: the build needs Docker Engine $MinDocker or newer (update Docker Desktop)." }
    & docker compose version *> $null
    if ($LASTEXITCODE -ne 0) { Stop-Setup "the Compose plugin is missing ('docker compose version' fails); update Docker Desktop." }
    Write-Ok "Docker $version with Compose"
}

# ---------------------------------------------------------------- step 2: settings -> docker\.env
function Test-Emails($text) {
    $parts = @($text -split ',' | ForEach-Object { $_.Trim() })
    if ($parts.Count -eq 0 -or -not $text) { return $false }
    foreach ($e in $parts) { if ($e -notmatch '^[^@\s]+@[^@\s]+$') { return $false } }
    return $true
}
function Show-Settings {
    Write-Info "address        $(Get-Setting 'ATLAS_PUBLIC_URL')"
    Write-Info "mode           $(Get-State 'tls_mode')"
    Write-Info "administrators $(Get-Setting 'ATLAS_ADMIN_EMAILS')"
    Write-Info "Google client  $(Get-Setting 'ATLAS_GOOGLE_CLIENT_ID')"
}

function Step-Settings {
    Write-Head '2/6 Settings'
    if ((Test-Done 'settings') -and $Redo -ne 'settings') {
        Write-Ok 'already answered (change with: tools\setup.cmd -Redo settings)'; Show-Settings; return
    }
    Write-Info 'How will people reach the service?'
    switch (Get-State 'tls_mode') { 'tls' { $def = 2 } 'proxy' { $def = 3 } default { $def = 1 } }
    $choice = Read-Choice $def @(
        'Try it on this machine only (http://localhost, no certificate needed)',
        'On a host name, with my own certificate (the service does HTTPS itself)',
        'On a host name, behind a reverse proxy that does HTTPS')
    $mode = @('local', 'tls', 'proxy')[$choice - 1]

    if ($mode -eq 'local') {
        $port = (Get-Setting 'ATLAS_PUBLISH') -replace '^.*:', ''
        if ($port -notmatch '^\d+$') { $port = '8443' }
        do { $port = Read-Answer 'Port on this machine' $port } until ($port -match '^\d+$')
        $url = "http://localhost:$port"
        Set-Setting 'ATLAS_PUBLISH' "127.0.0.1:$port"
        Set-Setting 'ATLAS_TLS_CERT_FILE' ''; Set-Setting 'ATLAS_TLS_KEY_FILE' ''; Set-Setting 'ATLAS_TRUSTED_PROXIES' ''
    } else {
        $def = Get-Setting 'ATLAS_PUBLIC_URL'
        if ($def -notmatch '^https://') { $def = '' }
        while ($true) {
            $url = (Read-Answer 'External address, for example https://atlas.example.org' $def).TrimEnd('/')
            if ($url -match '^https://[A-Za-z0-9.-]+(:[0-9]+)?$') { break }
            Write-Note 'It must look like https://host or https://host:port, without a path.'
        }
        if ($mode -eq 'tls') {
            $port = Get-Setting 'ATLAS_PUBLISH'
            if ($port -notmatch '^\d+$') { $port = '8443' }
            Set-Setting 'ATLAS_PUBLISH' (Read-Answer 'Port to publish on this host (443 for a plain https:// address)' $port)
            Set-Setting 'ATLAS_TLS_CERT_FILE' '/run/secrets/tls_cert'; Set-Setting 'ATLAS_TLS_KEY_FILE' '/run/secrets/tls_key'
            Set-Setting 'ATLAS_TRUSTED_PROXIES' ''
        } else {
            $proxies = Get-Setting 'ATLAS_TRUSTED_PROXIES'
            if (-not $proxies) { $proxies = '172.18.0.1' }
            Write-Info "The proxy's address as the container sees it. For a proxy on this host that is usually the gateway"
            Write-Info 'of the Compose network (172.18.0.1); check with: docker network inspect codeatlas_default'
            while ($true) {
                $proxies = Read-Answer 'Trusted proxy address(es), comma separated' $proxies
                if ($proxies -and $proxies -notmatch '\*') { break }
                Write-Note "List real addresses; '*' is refused."
            }
            Set-Setting 'ATLAS_TRUSTED_PROXIES' $proxies; Set-Setting 'ATLAS_PUBLISH' '127.0.0.1:8443'
            Set-Setting 'ATLAS_TLS_CERT_FILE' ''; Set-Setting 'ATLAS_TLS_KEY_FILE' ''
        }
    }
    Set-Setting 'ATLAS_PUBLIC_URL' $url
    Set-State 'tls_mode' $mode

    $emails = Get-Setting 'ATLAS_ADMIN_EMAILS'
    if ($emails -eq 'you@example.org') { $emails = '' }
    while ($true) {
        $emails = Read-Answer 'Administrator email(s), comma separated (Google accounts)' $emails
        if (Test-Emails $emails) { break }
        Write-Note 'Enter at least one email address.'
    }
    Set-Setting 'ATLAS_ADMIN_EMAILS' ($emails -replace '\s', '')

    Write-Info 'Sign-in needs a Google OAuth client (free). In the Google Cloud console: APIs & Services > Credentials >'
    Write-Info 'Create credentials > OAuth client ID > Web application, with this authorised redirect URI:'
    Write-Host "           $url/auth/callback" -ForegroundColor White
    $client = Get-Setting 'ATLAS_GOOGLE_CLIENT_ID'
    do { $client = Read-Answer 'Client ID' $client } until ($client)
    if ($client -notmatch '\.apps\.googleusercontent\.com$') { Write-Note 'Client IDs normally end in .apps.googleusercontent.com; keeping what you entered.' }
    Set-Setting 'ATLAS_GOOGLE_CLIENT_ID' $client

    Set-Done 'settings'; Clear-Done 'secrets' 'check'
    Write-Ok 'written to docker\.env'
}

# ---------------------------------------------------------------- step 3: secrets -> docker\secrets\
function Step-Secrets {
    Write-Head '3/6 Secrets'
    if ((Test-Done 'secrets') -and $Redo -ne 'secrets') { Write-Ok 'already in place (change with: tools\setup.cmd -Redo secrets)'; return }
    New-Item -ItemType Directory -Force -Path $Secrets | Out-Null
    $again = ($Redo -eq 'secrets')

    if (Test-Filled 'secret_key') {
        Write-Ok 'secret key exists (kept; it must never change once data exists)'
    } else {
        $bytes = New-Object byte[] 32
        $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
        $rng.GetBytes($bytes); $rng.Dispose()
        Write-Secret 'secret_key' ([Convert]::ToBase64String($bytes))
        Write-Ok 'secret key generated'
        Write-Note 'Keep a copy of docker\secrets\secret_key with your backups, stored separately from them.'
    }

    if ((Test-Filled 'google_client_secret') -and -not ($again -and (Read-Yes 'Replace the stored Google client secret?' 'n'))) {
        Write-Ok 'Google client secret exists (kept)'
    } else {
        do { $secret = Read-SecretText 'Client secret of the Google OAuth client' } until ($secret)
        Write-Secret 'google_client_secret' $secret.Trim()
        $secret = $null
        Write-Ok 'Google client secret stored'
    }

    if ((Get-State 'tls_mode') -eq 'tls') {
        if ((Test-Filled 'tls_cert.pem') -and (Test-Filled 'tls_key.pem') -and -not ($again -and (Read-Yes 'Replace the stored certificate and key?' 'n'))) {
            Write-Ok 'certificate and key exist (kept)'
        } else {
            while ($true) {
                $cert = (Read-Answer 'Path of the certificate chain (PEM)' '').Trim('"')
                $key = (Read-Answer 'Path of its private key (PEM)' '').Trim('"')
                if ($cert -and $key -and (Test-Path -LiteralPath $cert) -and (Test-Path -LiteralPath $key) -and
                    (Select-String -LiteralPath $cert -Pattern 'BEGIN CERTIFICATE' -Quiet) -and (Select-String -LiteralPath $key -Pattern 'PRIVATE KEY' -Quiet)) { break }
                Write-Note 'Those are not a readable PEM certificate and private key.'
            }
            Copy-Item -LiteralPath $cert -Destination (Join-Path $Secrets 'tls_cert.pem') -Force
            Copy-Item -LiteralPath $key -Destination (Join-Path $Secrets 'tls_key.pem') -Force
            Write-Ok 'certificate and key copied (renewal: tools\setup.cmd -Redo secrets, then restart)'
        }
    } else {
        # Compose mounts both files in every mode; in this mode they are never read.
        foreach ($f in 'tls_cert.pem', 'tls_key.pem') { if (-not (Test-Path -LiteralPath (Join-Path $Secrets $f))) { Write-Secret $f '' } }
        Write-Ok 'no certificate needed in this mode'
    }
    Set-Done 'secrets'; Clear-Done 'check'
}

# ---------------------------------------------------------------- step 4: image
function Get-Fingerprint {   # identifies what the image is built from; 'unknown' outside a git checkout, 'changed' with local edits
    if (-not (Get-Command git -ErrorAction SilentlyContinue)) { return 'unknown' }
    & git -C $Root rev-parse --git-dir *> $null
    if ($LASTEXITCODE -ne 0) { return 'unknown' }
    $dirty = & git -C $Root status --porcelain -- atlas requirements/runtime.lock docker/Dockerfile 2>$null
    if ($dirty) { return 'changed' }
    $ids = & git -C $Root rev-parse HEAD:atlas HEAD:requirements/runtime.lock HEAD:docker/Dockerfile 2>$null
    if ($LASTEXITCODE -ne 0) { return 'unknown' }
    return (($ids -join '-') + '-')
}

function Step-Build {
    Write-Head '4/6 Image'
    $now = Get-Fingerprint
    $built = Get-State 'built_from'
    & docker image inspect $Image *> $null
    $have = ($LASTEXITCODE -eq 0)
    if ($have -and $Redo -ne 'build') {
        if ($now -eq $built -and $now -ne 'unknown' -and $now -ne 'changed') { Write-Ok "$Image is already built from this version (not rebuilding)"; return }
        if ($now -eq 'unknown' -or -not $built) {
            if (-not (Read-Yes "$Image exists, but it is not known what it was built from. Rebuild?" 'n')) { Write-Ok 'keeping the existing image'; return }
        } elseif (-not (Read-Yes "The source changed since $Image was built. Rebuild?" 'y')) { Write-Note 'keeping the older image'; return }
    }
    Write-Info "Building $Image. The first build downloads the base image, the Python packages and the model"
    Write-Info "(a few hundred MB), each checked against a pinned hash. Later builds reuse Docker's cache."
    Push-Location $Root
    try { & docker build -f docker/Dockerfile -t $Image . ; $code = $LASTEXITCODE } finally { Pop-Location }
    if ($code -ne 0) { Stop-Setup 'the image build failed (see the output above)' }
    Set-State 'built_from' $now; Clear-Done 'check'
    Write-Ok "$Image built"
}

# ---------------------------------------------------------------- step 5: validate, step 6: start
function Step-Check {
    Write-Head '5/6 Configuration check'
    if ((Test-Done 'check') -and $Redo -ne 'check') { Write-Ok 'already validated with these settings'; return }
    Invoke-Compose run --rm atlas check-config
    if ($LASTEXITCODE -ne 0) { Stop-Setup 'the service rejected the configuration (message above). Usually: tools\setup.cmd -Redo settings, or -Redo secrets.' }
    Set-Done 'check'
    Write-Ok 'configuration and model are valid'
}

function Step-Start {
    Write-Head '6/6 Start'
    Invoke-Compose up -d
    if ($LASTEXITCODE -ne 0) { Stop-Setup 'could not start the container' }
    $id = (Invoke-Compose ps -q atlas 2>$null | Select-Object -First 1)
    $state = ''
    Write-Host '       waiting for the service ' -NoNewline
    for ($i = 0; $i -lt 45; $i++) {
        $state = (& docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' $id 2>$null | Select-Object -First 1)
        if ($state -in 'healthy', 'exited', 'dead', 'unhealthy') { break }
        Write-Host '.' -NoNewline; Start-Sleep -Seconds 2
    }
    Write-Host ''
    if ($state -ne 'healthy') {
        Invoke-Compose logs --tail 30 atlas
        Stop-Setup "the service did not become healthy (state: $state); its last log lines are above."
    }
    $url = Get-Setting 'ATLAS_PUBLIC_URL'
    Write-Ok 'CodeAtlas is running'
    Write-Host ''
    Write-Host "  Open        $url" -ForegroundColor White
    Write-Host "  Sign in as  $(Get-Setting 'ATLAS_ADMIN_EMAILS')"
    Write-Host "  Google must list this redirect URI:  $url/auth/callback"
    Write-Host '  Logs: docker compose -f docker/compose.yaml logs -f     Stop: docker compose -f docker/compose.yaml down'
    Write-Host ''
}

# ---------------------------------------------------------------- main
if ($Status) {
    Write-Host 'CodeAtlas setup, state in docker\.setup-state'
    foreach ($s in $Steps) {
        if ($s -eq 'build') {                          # the image itself is the checkpoint of the build step
            $have = $false
            if (Get-Command docker -ErrorAction SilentlyContinue) { & docker image inspect $Image *> $null; $have = ($LASTEXITCODE -eq 0) }
            if ($have) { Write-Host "  done     build ($Image exists)" } else { Write-Host '  pending  build' }
        } elseif (Test-Done $s) { Write-Host "  done     $s" } else { Write-Host "  pending  $s" }
    }
    if (Test-Path -LiteralPath $EnvFile) { Show-Settings }
    exit 0
}
if ($Reset) {
    if (Test-Path -LiteralPath $State) { Remove-Item -LiteralPath $State -Force -Confirm:$false }
    Write-Host 'Checkpoints cleared. Settings, secrets and the image are kept.'
    exit 0
}
if (-not (Test-Path -LiteralPath $ComposeFile)) { Stop-Setup 'docker\compose.yaml not found: run this from a checkout of the repository' }
Write-Host 'CodeAtlas setup  (resumable; Ctrl-C is safe at any prompt)' -ForegroundColor White
Step-Docker
Step-Settings
Step-Secrets
Step-Build
Step-Check
Step-Start
