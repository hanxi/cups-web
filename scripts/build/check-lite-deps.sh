#!/usr/bin/env bash
# Test the production dependency graph, not test-only imports.
set -euo pipefail
deps=$(CGO_ENABLED=0 go list -deps -tags web_lite,timetzdata ./cmd/server)
if grep -Fxq 'github.com/hanxi/docconvert' <<< "$deps"; then
  echo 'Web Lite imports the native converter. Use docconvert/format for Office extensions and password errors.' >&2
  exit 1
fi
