#!/usr/bin/env bash
# Compares the instructions per operation of every go-zerocsv case of
# BenchmarkCompare between two source trees of the module, and prints a
# Markdown table.
#
# Counts are measured with valgrind's callgrind, inside the benchmark loop
# only, at 10 iterations and at N iterations:
#   per op = (count at N - count at 10) / (N - 10)
# N is chosen per case so that the difference covers about 100 million
# instructions. A case whose change exceeds 2%, or that has no count, is
# measured twice more, and the median of the three counts is used.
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

for side in base head; do
	dir=${!side}
	(cd "$dir" && go test -c -o "$work/$side.test" ./benchmark)
	(cd "$dir/benchmark" && GOMAXPROCS=1 "$work/$side.test" -test.run '^$' \
		-test.bench '^BenchmarkCompare/' -test.benchtime 1x) |
		sed -n -E 's#^BenchmarkCompare/(.*)/zerocsv[[:space:]].*#\1#p' >"$work/$side.cases"
done
cat "$work/base.cases" "$work/head.cases" | awk '!seen[$0]++' >"$work/cases"

# measure SIDE INDEX N REP writes the instructions executed in the benchmark
# loop of case number INDEX to $work/SIDE.INDEX.N.REP; empty on failure.
measure() {
	[ $# -eq 4 ] || return 0
	local side=$1 idx=$2 n=$3 rep=$4 name out
	name=$(sed -n "${idx}p" "$work/cases")
	out="$work/$side.$idx.$n.$rep"
	(cd "${!side}/benchmark" && GODEBUG=asyncpreemptoff=1 GOMAXPROCS=1 GOGC=off "$VALGRIND" \
		--tool=callgrind --callgrind-out-file="$out.cg" \
		--toggle-collect='*BenchmarkCompare.bench.func*' \
		--toggle-collect='*benchmark_test.bench.func*' \
		"$work/$side.test" -test.run '^$' -test.bench "^BenchmarkCompare/$name/zerocsv\$" \
		-test.benchtime "${n}x" >/dev/null 2>&1) || true
	sed -n 's/^summary: //p' "$out.cg" >"$out" 2>/dev/null || : >"$out"
	rm -f "$out.cg"
}
export -f measure
run() { xargs -P "$(nproc)" -L 1 bash -c 'measure "$@"' _; }

# sides INDEX prints the sides that have case number INDEX.
sides() {
	local name
	name=$(sed -n "$1p" "$work/cases")
	grep -qxF "$name" "$work/base.cases" && echo base
	grep -qxF "$name" "$work/head.cases" && echo head
	return 0
}

ncases=$(wc -l <"$work/cases")
for idx in $(seq "$ncases"); do
	for side in $(sides "$idx"); do echo "$side $idx 10 1"; done
done | run

# N per case, from the first side's count at 10 iterations (11 operations,
# including the run with N = 1 that testing makes first).
for idx in $(seq "$ncases"); do
	side=$(sides "$idx" | sed -n 1p)
	c=$(cat "$work/$side.$idx.10.1")
	n=30
	if [ -n "$c" ] && [ "$c" -gt 0 ]; then
		n=$((10 + 100000000 * 11 / c))
		[ "$n" -lt 30 ] && n=30
		[ "$n" -gt 100000 ] && n=100000
	fi
	echo "$n" >"$work/n.$idx"
	for s in $(sides "$idx"); do echo "$s $idx $n 1"; done
done | run

# perop SIDE INDEX prints the instructions per operation, using the median of
# the repetitions present, or nothing.
perop() {
	local side=$1 idx=$2 n a b
	n=$(cat "$work/n.$idx")
	a=$(cat "$work/$side.$idx.10."* 2>/dev/null | grep . | sort -n | awk '{v[NR]=$1} END {if (NR) print v[int((NR+1)/2)]}')
	b=$(cat "$work/$side.$idx.$n."* 2>/dev/null | grep . | sort -n | awk '{v[NR]=$1} END {if (NR) print v[int((NR+1)/2)]}')
	[ -n "$a" ] && [ -n "$b" ] && [ "$b" -gt "$a" ] && echo $(((b - a) / (n - 10)))
	return 0
}

# change INDEX prints the change in percent between base and head.
change() {
	local b h
	b=$(perop base "$1") h=$(perop head "$1")
	[ -n "$b" ] && [ -n "$h" ] && awk -v b="$b" -v h="$h" 'BEGIN { printf "%.2f\n", (h - b) * 100 / b }'
	return 0
}

for idx in $(seq "$ncases"); do
	[ "$(sides "$idx" | wc -l)" -eq 2 ] || continue
	d=$(change "$idx")
	if [ -z "$d" ] || awk -v d="$d" 'BEGIN { exit !(d > 2 || d < -2) }'; then
		n=$(cat "$work/n.$idx")
		for side in base head; do
			for rep in 2 3; do echo "$side $idx 10 $rep"; echo "$side $idx $n $rep"; done
		done
	fi
done | run

if ! diff -r "$base/benchmark" "$head/benchmark" >/dev/null; then
	echo "The benchmark code differs between base and head, so some cases measure different work."
	echo
fi
echo "| Case | Base | Head | Change | Label |"
echo "|---|---:|---:|---:|---|"
failed=0
for idx in $(seq "$ncases"); do
	name=$(sed -n "${idx}p" "$work/cases")
	case $(sides "$idx" | tr '\n' ' ') in
	'head ') echo "| $name | | $(perop head "$idx") | | new |" ;;
	'base ') echo "| $name | $(perop base "$idx") | | | removed |" ;;
	*)
		b=$(perop base "$idx") h=$(perop head "$idx")
		if [ -z "$b" ] || [ -z "$h" ]; then
			echo "instr-ab: no instruction count for $name" >&2
			failed=1
			continue
		fi
		awk -v name="$name" -v b="$b" -v h="$h" 'BEGIN {
			d = (h - b) * 100 / b
			label = d > 2 ? "check with timing" : d < -2 ? "gain" : "neutral"
			printf "| %s | %d | %d | %+.2f%% | %s |\n", name, b, h, d, label
		}'
		;;
	esac
done
exit $failed
