#!/bin/sh
# Task runner of this app: sh scripts/dev.sh <target> [args] (targets: sh scripts/dev.sh help).
cd "$(dirname "$0")/.." && exec sh webmcp-kit/tooling/tasks.sh "$@"
