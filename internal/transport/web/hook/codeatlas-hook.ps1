# CodeAtlas editor hook for Claude Code (PostToolUse on Write|Edit|MultiEdit), Windows PowerShell 5.1+ with curl.exe.
# Sends the hook event and the file the agent just wrote to CodeAtlas, which indexes it into your working copy of
# the project and checks its calls; prints the answer as hook output. Never blocks your work: any failure exits 0.
#
# Environment (set in your own shell or user environment, never in a committed file):
#   CODEATLAS_HOOK_URL  https://<server>/api/v1/hook/p/<project>/file   (shown on the project page)
#   CODEATLAS_TOKEN     a connection credential of that project
# Register in .claude/settings.json:
#   {"hooks": {"PostToolUse": [{"matcher": "Write|Edit|MultiEdit", "hooks": [{"type": "command",
#      "command": "powershell -NoProfile -ExecutionPolicy Bypass -File .claude/codeatlas-hook.ps1"}]}]}}
$tmp = $null
try {
    $url = $env:CODEATLAS_HOOK_URL; $token = $env:CODEATLAS_TOKEN
    if (-not $url -or -not $token -or -not (Get-Command curl.exe -ErrorAction SilentlyContinue)) { exit 0 }
    $event = [Console]::In.ReadToEnd()
    $file = $null
    try { $file = ($event | ConvertFrom-Json).tool_input.file_path } catch { }
    $tmp = [IO.Path]::GetTempFileName()
    [IO.File]::WriteAllText($tmp, $event, (New-Object Text.UTF8Encoding $false))
    $form = @('-sS', '--fail', '--max-time', '10', '-H', "Authorization: Bearer $token", '-F', "hook=@`"$tmp`";type=application/json")
    if ($file -and (Test-Path -LiteralPath $file -PathType Leaf)) { $form += @('-F', "file=@`"$file`";type=text/plain") }
    elseif ($file -and -not (Test-Path -LiteralPath $file)) { $form += @('-F', 'deleted=1') }
    $answer = & curl.exe @form $url 2>$null
    if ($LASTEXITCODE -eq 0 -and $answer) { [Console]::Out.Write(($answer -join "`n")) }
} catch {
} finally {
    if ($tmp) { Remove-Item -LiteralPath $tmp -ErrorAction SilentlyContinue }
}
exit 0
