#!/usr/bin/env bash
# Compares the instructions per operation of every go-zerocsv case of
# BenchmarkCompare between two source trees of the module, and prints a
# Markdown table.
#
# valgrind's cachegrind counts the instructions of the whole process at 5
# iterations and at 5 + W iterations:
#   per op = (count at 5 + W - count at 5) / W
# The subtraction removes the setup. W is the number of iterations that take
# about 30 ms without valgrind, and at least 10.
#
# Labels: "check with timing" above +2%, "gain" below -2%, else "neutral".
# Exits non-zero when a case cannot be measured.
#
# Usage: scripts/instr-ab.sh BASE_DIR HEAD_DIR
# Set VALGRIND to use a valgrind other than the one in PATH.
set -euo pipefail
base=$(cd "$1" && pwd)
head=$(cd "$2" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export VALGRIND=${VALGRIND:-valgrind} work base head

# $work/SIDE.cases has one line per case: its name and W.
for side in base head; do
	(cd "${!side}" && go test -c -o "$work/$side.test" ./benchmark)
	(cd "${!side}/benchmark" && GOMAXPROCS=1 "$work/$side.test" -test.run '^$' \
		-test.bench '^BenchmarkCompare/.*/.*/zerocsv$' -test.benchtime 30ms) |
		awk 'sub(/^BenchmarkCompare\//, "") && sub(/\/zerocsv$/, "", $1) {
			w = int(3e7 / $3); print $1, (w < 10 ? 10 : w)
		}' >"$work/$side.cases"
	[ -s "$work/$side.cases" ] || { echo "instr-ab: no benchmark cases in ${!side}" >&2; exit 1; }
done

# count SIDE CASE W N prints "SIDE CASE W N COUNT"; COUNT is empty on failure.
# Each part of the pattern is anchored, because Go matches parts as substrings:
# "crlf" alone also selects crlf_line_breaks.
count() {
	local refs
	refs=$(cd "${!1}/benchmark" && GODEBUG=asyncpreemptoff=1 GOMAXPROCS=1 GOGC=off "$VALGRIND" \
		--tool=cachegrind --cache-sim=no --cachegrind-out-file=/dev/null \
		"$work/$1.test" -test.run '^$' -test.bench "^BenchmarkCompare\$/^${2/\//\$/^}\$/^zerocsv\$" \
		-test.benchtime "$4x" -test.memprofilerate 1000000000 2>&1 >/dev/null | sed -n 's/.*I *refs: *//p' | tr -d ,) || true
	echo "$1 $2 $3 $4 $refs"
}
export -f count

# Both sides use the same W for a case: that of the base if it has the case.
awk 'FNR == 1 { side = side == "" ? "base" : "head" }
	{ if (!($1 in w)) w[$1] = $2
	  print side, $1, w[$1], 5; print side, $1, w[$1], 5 + w[$1] }' \
	"$work/base.cases" "$work/head.cases" |
	xargs -P "$(nproc)" -L 1 bash -c 'count "$@"' _ >"$work/counts"

if ! diff -r "$base/benchmark" "$head/benchmark" >/dev/null; then
	echo "The benchmark code differs between base and head, so some cases may measure different work."
	echo
fi
awk '
	FILENAME ~ /counts$/ {
		if ($5 == "") next
		if ($4 == 5) low[$1, $2] = $5
		else { high[$1, $2] = $5; w[$2] = $3 }
		next
	}
	FNR == 1 { side = side == "" ? "base" : "head" }
	{ has[side, $1] = 1; if (!($1 in seen)) { seen[$1] = 1; order[++n] = $1 } }
	function perop(side, c) {
		if (!((side, c) in has)) return ""
		if (!((side, c) in low) || !((side, c) in high) || high[side, c] <= low[side, c]) {
			print "instr-ab: no instruction count for " c " (" side ")" > "/dev/stderr"
			failed = 1
			return ""
		}
		return sprintf("%.0f", (high[side, c] - low[side, c]) / w[c])
	}
	END {
		print "| Case | Base | Head | Change | Label |"
		print "|---|---:|---:|---:|---|"
		for (i = 1; i <= n; i++) {
			c = order[i]; b = perop("base", c); h = perop("head", c); change = ""
			if (!(("base", c) in has)) label = "new"
			else if (!(("head", c) in has)) label = "removed"
			else if (b == "" || h == "") label = "not measured"
			else {
				d = (h - b) * 100 / b
				change = sprintf("%+.2f%%", d)
				label = d > 2 ? "check with timing" : d < -2 ? "gain" : "neutral"
			}
			printf "| %s | %s | %s | %s | %s |\n", c, b, h, change, label
		}
		exit failed
	}' "$work/counts" "$work/base.cases" "$work/head.cases"
