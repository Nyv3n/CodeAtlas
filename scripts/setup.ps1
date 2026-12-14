# Setup of this app: scripts/setup.ps1 [--mode local-oidc|team] [--status] [--redo <step>] [--reset] [--yes]
& (Join-Path $PSScriptRoot '../webmcp-kit/tooling/setup/setup.ps1') --root (Join-Path $PSScriptRoot '..') @args
exit $LASTEXITCODE
