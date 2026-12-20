#!/usr/bin/env bash
# Builds the benchmark test binary of a source tree twice: as is, and from a
# copy whose library code starts half a cache line (32 bytes modulo 64) later.
#
# Usage: scripts/half-page.sh SRC DST
#
# SRC is a source tree of the module. DST receives:
#   DST/asis.test  built from SRC
#   DST/src/       a copy of SRC with an added file 0pad.go
#   DST/half.test  built from DST/src
# SRC is not modified. Set GOARCH to build for another architecture.
set -euo pipefail
src=$(cd "$1" && pwd)
mkdir -p "$2"
dst=$(cd "$2" && pwd)
pkg=github.com/fikrimohammad/go-zerocsv
hot='appendQuoted fieldNeedsQuotes indexSpecial (*Writer).Write (*Reader).parseFast (*Reader).scan'

# addrs BINARY prints "name address" for each hot function.
addrs() {
	go tool nm "$1" | awk -v pkg="$pkg." -v hot="$hot" '
		BEGIN { n = split(hot, h, " "); for (i = 1; i <= n; i++) want[pkg h[i]] = h[i] }
		$2 == "T" && ($3 in want) { print want[$3], $1 }'
}

(cd "$src" && go test -c -o "$dst/asis.test" ./benchmark)
addrs "$dst/asis.test" | sort >"$dst/asis.addr"
[ "$(wc -l <"$dst/asis.addr")" -eq 6 ] || { echo "half-page: missing hot functions in $dst/asis.test" >&2; exit 1; }

rm -rf "$dst/src"
mkdir -p "$dst/src"
tar -C "$src" --exclude=.git -cf - . | tar -C "$dst/src" -xf -

for n in 1 2 3 4 5 6 7 8; do
	{
		echo 'package zerocsv'
		echo
		printf 'var padSink = 0'
		for i in $(seq "$n"); do printf ' + pad%d(%d)' "$i" "$i"; done
		echo
		for i in $(seq "$n"); do
			printf '\n//go:noinline\nfunc pad%d(x int) int { return x*3 + %d }\n' "$i" "$i"
		done
	} >"$dst/src/0pad.go"
	(cd "$dst/src" && go test -c -o "$dst/half.test" ./benchmark)
	addrs "$dst/half.test" | sort >"$dst/half.addr"
	shifted=0
	while read -r _ a h; do
		(((16#$h - 16#$a) % 64 == 32 || (16#$h - 16#$a) % 64 == -32)) && shifted=$((shifted + 1))
	done < <(join "$dst/asis.addr" "$dst/half.addr")
	if [ "$shifted" -eq 6 ]; then
		echo "half-page: $n pad functions shift every hot function by 32 bytes modulo 64"
		join "$dst/asis.addr" "$dst/half.addr"
		exit 0
	fi
done
echo "half-page: no pad count from 1 to 8 shifts every hot function by 32 bytes modulo 64" >&2
exit 1
