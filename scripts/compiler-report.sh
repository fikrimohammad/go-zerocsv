#!/usr/bin/env bash
# Writes the compiler's inlining, bounds-check and escape decisions for the
# library package to scripts/compiler-report.txt, without line numbers.
# The first line is the Go version that produced the report.
#
# Usage: scripts/compiler-report.sh
set -euo pipefail
cd "$(dirname "$0")/.."

diagnostics=$(go build -gcflags='-m -d=ssa/check_bce/debug=1' . 2>&1)
{
  go version
  sed -n -E 's#^\./([^:]+):[0-9]+:[0-9]+: (.*)$#\1 \2#p' <<<"$diagnostics" |
    sed -n -E \
      -e 's/^([^ ]+) (can inline [^ ]+).*/\1: \2/p' \
      -e 's/^([^ ]+) (inlining call to [^ ]+).*/\1: \2/p' \
      -e 's/^([^ ]+) Found Is(Slice)?InBounds$/\1: bounds check/p' \
      -e 's/^([^ ]+) (moved to heap: .*)/\1: \2/p' \
      -e 's/^([^ ]+) (.* escapes to heap)$/\1: \2/p' |
    LC_ALL=C sort | uniq -c | sed -E 's/^ *([0-9]+) (.*)/\2 (\1)/'
} >scripts/compiler-report.txt
