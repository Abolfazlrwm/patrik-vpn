#!/usr/bin/env bash
# Linux/CI entry point for the Linux platform lab (needs Docker with
# privileged-capability containers, e.g. GitHub-hosted ubuntu runners).
set -euo pipefail
cd "$(dirname "$0")/../.."
go test -tags linuxlab -count=1 -timeout 30m -v ./tests/linuxlab
