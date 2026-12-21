#!/usr/bin/env bash
# Times every go-zerocsv case of BenchmarkCompare for two source trees of the
# module, each as built and shifted by half a cache line (scripts/half-page.sh),
# and prints a Markdown table with one verdict per case.
#
# The four binaries run in a shuffled order in each round. benchstat compares
# base with head at each position; a change counts when p < 0.05.
#   slower / faster  both positions changed the same way
#   page break       the positions changed in opposite ways
#   unclear          only one position changed
#   no change        neither position changed
# "more" in the memory column: allocs/op is significantly higher at the head by
# 2 or more, or B/op by more than 1% and 1 KB. Both are averages over the
# iterations: allocs/op is rounded, and testing's own allocations vary B/op by
# hundreds of bytes in short runs.
#
# Usage:
#   scripts/time-ab.sh [-gate] BASE_DIR HEAD_DIR ROUNDS [FILTER]
#   scripts/time-ab.sh [-gate] -verdicts ASIS_CSV HALF_CSV
# BENCHTIME sets -test.benchtime of each run; the default is 200ms.
# FILTER selects cases as KIND/NAME, one regular expression per part, such as
# 'write/quoted_.*'. The default is '.*/.*'.
# -verdicts prints the table from saved `benchstat -format csv` outputs.
# -gate exits 1 when a case is slower by more than 2%, a case uses more memory,
# or the geometric mean of the two positions is more than 0.5% slower.
set -euo pipefail
gate=0
if [ "${1:-}" = -gate ]; then
	gate=1
	shift
fi

# verdicts ASIS_CSV HALF_CSV prints the table and the gate result.
verdicts() {
	awk -F, -v gate="$gate" '
		FNR == 1 { pos++ }
		/^,/ { unit = $3 == "CI" ? $2 : unit; next }
		$1 == "geomean" { if (unit == "sec/op") geo[pos] = $6; next }
		NF < 6 { next }
		{
			name = $1
			sub(/^Compare\//, "", name); sub(/\/zerocsv(-[0-9]+)?$/, "", name)
			if (!(name in seen)) { seen[name] = 1; order[++n] = name }
			if (unit == "sec/op") delta[name, pos] = $6
			if (unit == "allocs/op" && $6 ~ /^\+/ && $4 - $2 >= 2) more[name] = 1
			if (unit == "B/op" && $6 ~ /^\+/ && $4 > $2 * 1.01 && $4 - $2 > 1024) more[name] = 1
		}
		function num(d) { gsub(/[%+]/, "", d); return d == "~" ? 0 : d + 0 }
		END {
			if (n == 0) { print "time-ab: no benchmark results" > "/dev/stderr"; exit 1 }
			print "| Case | As built | Shifted | Verdict | Memory |"
			print "|---|---:|---:|---|---|"
			for (i = 1; i <= n; i++) {
				c = order[i]; a = num(delta[c, 1]); h = num(delta[c, 2])
				if (a > 0 && h > 0) v = "slower"
				else if (a < 0 && h < 0) v = "faster"
				else if (a * h < 0) v = "page break"
				else if (a != 0 || h != 0) v = "unclear"
				else v = "no change"
				if (v == "slower" && (a < h ? a : h) > 2) slow++
				if (c in more) mem++
				printf "| %s | %s | %s | %s | %s |\n", c, delta[c, 1], delta[c, 2], v, (c in more) ? "more" : ""
			}
			g = (num(geo[1]) + num(geo[2])) / 2
			printf "\nGeometric mean of time per operation: as built %s, shifted %s, average %+.2f%%\n", geo[1], geo[2], g
			printf "Slower by more than 2%%: %d. More memory: %d.\n", slow, mem
			if (gate && (slow || mem || g > 0.5)) { print "Gate: failed"; exit 1 }
			if (gate) print "Gate: passed"
		}' "$1" "$2"
}

if [ "${1:-}" = -verdicts ]; then
	verdicts "$2" "$3"
	exit
fi

base=$(cd "$1" && pwd)
head=$(cd "$2" && pwd)
rounds=$3
filter=${4:-.*/.*}
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

"$here/half-page.sh" "$base" "$work/base" >&2
"$here/half-page.sh" "$head" "$work/head" >&2

# Each binary runs in the benchmark directory of the tree it was built from.
declare -A bin=(
	[base-asis]="$work/base/asis.test $base/benchmark"
	[base-half]="$work/base/half.test $work/base/src/benchmark"
	[head-asis]="$work/head/asis.test $head/benchmark"
	[head-half]="$work/head/half.test $work/head/src/benchmark"
)
for r in $(seq "$rounds"); do
	echo "time-ab: round $r of $rounds" >&2
	for id in $(printf '%s\n' "${!bin[@]}" | shuf); do
		read -r exe dir <<<"${bin[$id]}"
		(cd "$dir" && "$exe" -test.run '^$' -test.bench "^BenchmarkCompare/$filter/zerocsv\$" \
			-test.benchtime "${BENCHTIME:-200ms}" -test.count 1 -test.benchmem) >>"$work/$id.txt"
	done
done

benchstat=${BENCHSTAT:-benchstat}
"$benchstat" -format csv "$work/base-asis.txt" "$work/head-asis.txt" >"$work/asis.csv"
"$benchstat" -format csv "$work/base-half.txt" "$work/head-half.txt" >"$work/half.csv"
verdicts "$work/asis.csv" "$work/half.csv"
