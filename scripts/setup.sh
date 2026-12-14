#!/bin/sh
# Setup of this app: sh scripts/setup.sh [--mode local-oidc|team] [--status] [--redo <step>] [--reset] [--yes] [--container-inputs]
cd "$(dirname "$0")/.." && exec sh webmcp-kit/tooling/setup/setup.sh "$@"
