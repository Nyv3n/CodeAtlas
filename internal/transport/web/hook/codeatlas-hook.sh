#!/bin/sh
# CodeAtlas editor hook for Claude Code (PostToolUse on Write|Edit|MultiEdit), POSIX sh with curl.
# Sends the hook event and the file the agent just wrote to CodeAtlas, which indexes it into your working copy of
# the project and checks its calls; prints the answer as hook output. Never blocks your work: any failure exits 0.
#
# Environment (set in your own shell, never in a committed file):
#   CODEATLAS_HOOK_URL  https://<server>/api/v1/hook/p/<project>/file   (shown on the project page)
#   CODEATLAS_TOKEN     a connection credential of that project
# Register in .claude/settings.json:
#   {"hooks": {"PostToolUse": [{"matcher": "Write|Edit|MultiEdit",
#      "hooks": [{"type": "command", "command": "sh .claude/codeatlas-hook.sh"}]}]}}
[ -n "$CODEATLAS_HOOK_URL" ] && [ -n "$CODEATLAS_TOKEN" ] || exit 0
command -v curl >/dev/null 2>&1 || exit 0
event=$(cat) || exit 0
file=$(printf '%s\n' "$event" | sed -n 's/.*"file_path"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | sed '1!d; s/\\\\/\\/g')
set --
if [ -n "$file" ] && [ -f "$file" ]; then
  set -- -F "file=@\"$file\";type=text/plain"
elif [ -n "$file" ] && [ ! -e "$file" ]; then
  set -- -F "deleted=1"
fi
printf '%s' "$event" | curl -sS --fail --max-time 10 -H "Authorization: Bearer $CODEATLAS_TOKEN" \
  -F "hook=@-;type=application/json" "$@" "$CODEATLAS_HOOK_URL" 2>/dev/null
exit 0
