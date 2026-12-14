# Task runner of this app: scripts/dev.ps1 <target> [args] (targets: scripts/dev.ps1 help).
& (Join-Path $PSScriptRoot '../webmcp-kit/tooling/tasks.ps1') -Root (Join-Path $PSScriptRoot '..') @args
exit $LASTEXITCODE
