#!/usr/bin/env bash
set -euo pipefail

# Surface failed test names in the workflow summary without copying test
# output or request data into public annotations. Preserve go test's status.
go test "$@" ./... 2>&1 | awk '
  { print }
  /^--- FAIL: Test[A-Za-z0-9_]+ / { print "::error::Go test failed: " $3 }
  /^FAIL[[:space:]]+hostlens\/[A-Za-z0-9_/-]+[[:space:]]/ {
    print "::error::Go package failed: " $2
  }
'
