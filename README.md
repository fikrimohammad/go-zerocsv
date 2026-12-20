[![Go Reference](https://pkg.go.dev/badge/github.com/fikrimohammad/go-zerocsv.svg)](https://pkg.go.dev/github.com/fikrimohammad/go-zerocsv)
[![CI](https://github.com/fikrimohammad/go-zerocsv/actions/workflows/ci.yml/badge.svg)](https://github.com/fikrimohammad/go-zerocsv/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/fikrimohammad/go-zerocsv.svg)](LICENSE)

# go-zerocsv - fast, zero-allocation CSV reader and writer for Go

## Requirement

- Go 1.18 or later
- No dependencies outside the standard library

## Features

- Faster than [encoding/csv](https://pkg.go.dev/encoding/csv) in all 67
  benchmark cases on amd64 and arm64: 1.1x to 5.9x for reading, 1.1x to 15x
  for writing. See [benchmarks](#benchmarks).
- No allocation per record. The Reader and Writer reuse one buffer each, taken
  from a shared pool.
- Parses CSV the same way as `encoding/csv`, including `LazyQuotes`,
  `FieldsPerRecord`, `Comment`, `TrimLeadingSpace` and `UseCRLF`. Checked by
  fuzz tests against `encoding/csv`.
- Returns `encoding/csv`'s errors (`ErrFieldCount`, `ErrBareQuote`, `ErrQuote`)
  in a `*csv.ParseError` with the same line and column.
- Parses numbers and booleans straight from the buffer with `Record.Scan`.
- Writes typed columns (`ColumnInt`, `ColumnFloat64`, ...) without `strconv`
  or a string per value.
- Supports `FieldPos`, `InputOffset` and custom types through `FieldScanner`
  and `FieldValuer`.

## Known limitations

- A `Record` returned by `Read` is valid only until the next `Read` or
  `ReadAll`, including the call that returns `io.EOF`. Records from `ReadAll`
  stay valid.
- The `*csv.ParseError` returned by `Read` is reused by the next call.
- Delimiter and comment character must be a single byte.
- `Reader` and `Writer` are not safe for concurrent use.

## Usage

Reading:

```go
r := zerocsv.NewReader(strings.NewReader("id,name,score\n1,Alice,9.5\n2,Bob,7.25\n"))
for {
	rec, err := r.Read()
	if err == io.EOF {
		break
	}
	if err != nil {
		log.Fatal(err)
	}
	if rec.IsFirst() {
		continue
	}
	var id int
	var name string
	var score float64
	if err := rec.Scan(&id, &name, &score); err != nil {
		log.Fatal(err)
	}
	fmt.Println(id, name, score)
}

// Output:
// 1 Alice 9.5
// 2 Bob 7.25
```

Writing:

```go
w := zerocsv.NewWriter(os.Stdout)
row := make([]zerocsv.Column, 3)
for _, u := range []struct {
	id    int
	name  string
	score float64
}{{1, "Alice", 9.5}, {2, "Bob, Jr.", 7.25}} {
	row[0] = zerocsv.ColumnInt(u.id)
	row[1] = zerocsv.ColumnString(u.name)
	row[2] = zerocsv.ColumnFloat64(u.score)
	if err := w.Write(row...); err != nil {
		log.Fatal(err)
	}
}
if err := w.Flush(); err != nil {
	log.Fatal(err)
}

// Output:
// 1,Alice,9.5
// 2,"Bob, Jr.",7.25
```

Options, errors and types are documented at
[pkg.go.dev](https://pkg.go.dev/github.com/fikrimohammad/go-zerocsv).

## Performance tips

- Reuse one `[]Column` for every record and pass it as `Write(row...)`.
- Pass a pointer to `ColumnValuer`. A value larger than a pointer is copied to
  the heap.
- Use `Read` instead of `ReadAll` when records are not kept.
- Read every Reader to the end. Its buffer then goes back to the pool.
- Set `WithMaxBufferSize` to limit memory for untrusted input.

## Benchmarks

Go 1.26.5, AMD Ryzen 5 8400F. Each case processes about 256 KB of CSV.

- `realistic` - rows with text, numbers, a quoted field, a date, a bool and an
  empty field.
- `1B_fields` - rows of ten 1-byte fields.
- `1MB_fields` - rows of two 1 MB fields.
- `quoted_20B` - rows of ten 20-byte quoted fields.
- `typed_values` - reading: `Scan` into typed values against `strconv` on
  `[]string`. Writing: typed columns against `strconv` and `[]string`.
- `realistic_bufio` - `realistic` written to a `*bufio.Writer`.
- `stdlib` - `encoding/csv` with `ReuseRecord`.

```
$ go test ./benchmark -run '^$' -bench 'Compare/(read|write)/(realistic|1B_fields|quoted_20B|1MB_fields|typed_values)/' -benchmem
goos: linux
goarch: amd64
pkg: github.com/fikrimohammad/go-zerocsv/benchmark
cpu: AMD Ryzen 5 8400F 6-Core Processor
BenchmarkCompare/read/realistic/stdlib-12            3337     346239 ns/op   757.25 MB/s    264386 B/op   2719 allocs/op
BenchmarkCompare/read/realistic/zerocsv-12           7544     155564 ns/op  1685.42 MB/s        64 B/op      2 allocs/op
BenchmarkCompare/read/1B_fields/stdlib-12             727    1639362 ns/op   159.92 MB/s    214896 B/op  13124 allocs/op
BenchmarkCompare/read/1B_fields/zerocsv-12           2796     437867 ns/op   598.72 MB/s        67 B/op      2 allocs/op
BenchmarkCompare/read/1MB_fields/stdlib-12            235    5098441 ns/op  3290.66 MB/s  30952212 B/op     40 allocs/op
BenchmarkCompare/read/1MB_fields/zerocsv-12           364    3162123 ns/op  5305.69 MB/s   8382550 B/op     14 allocs/op
BenchmarkCompare/read/quoted_20B/stdlib-12           5858     213677 ns/op  1227.27 MB/s    234368 B/op   1210 allocs/op
BenchmarkCompare/read/quoted_20B/zerocsv-12          9409     115202 ns/op  2276.36 MB/s        64 B/op      2 allocs/op
BenchmarkCompare/read/typed_values/stdlib-12         1350     830837 ns/op   311.73 MB/s    228736 B/op   7015 allocs/op
BenchmarkCompare/read/typed_values/zerocsv-12        1755     682606 ns/op   379.43 MB/s       124 B/op      5 allocs/op
BenchmarkCompare/write/realistic/stdlib-12           3469     339421 ns/op   772.46 MB/s      4096 B/op      1 allocs/op
BenchmarkCompare/write/realistic/zerocsv-12          7384     166872 ns/op  1571.21 MB/s         0 B/op      0 allocs/op
BenchmarkCompare/write/1B_fields/stdlib-12            998    1183896 ns/op   221.44 MB/s      4096 B/op      1 allocs/op
BenchmarkCompare/write/1B_fields/zerocsv-12          1861     615436 ns/op   425.97 MB/s         3 B/op      0 allocs/op
BenchmarkCompare/write/1MB_fields/stdlib-12           133    9062911 ns/op  1851.20 MB/s      4096 B/op      1 allocs/op
BenchmarkCompare/write/1MB_fields/zerocsv-12          264    4566597 ns/op  3673.90 MB/s        22 B/op      0 allocs/op
BenchmarkCompare/write/quoted_20B/stdlib-12          3442     338106 ns/op   775.61 MB/s      4096 B/op      1 allocs/op
BenchmarkCompare/write/quoted_20B/zerocsv-12         9428     128705 ns/op  2037.53 MB/s         0 B/op      0 allocs/op
BenchmarkCompare/write/realistic_bufio/stdlib-12     3499     338175 ns/op   775.31 MB/s         0 B/op      0 allocs/op
BenchmarkCompare/write/realistic_bufio/zerocsv-12    6495     174138 ns/op  1505.65 MB/s         0 B/op      0 allocs/op
BenchmarkCompare/write/typed_values/stdlib-12        1338     902741 ns/op   286.90 MB/s    172176 B/op  21003 allocs/op
BenchmarkCompare/write/typed_values/zerocsv-12       1840     656542 ns/op   394.49 MB/s       160 B/op      1 allocs/op
```

All 67 cases, 10 rounds each, as a ratio table:

```
$ go test ./benchmark -run 'TestCompare$' -compare 10 -benchtime 200ms -timeout 0 -v
```

The same command runs on GitHub's amd64 and arm64 runners in the
[Benchmark workflow](.github/workflows/benchmark.yml).

## Fuzzing

```
go test -run='^$' -fuzz='^FuzzReaderConformance$' -fuzztime=60s .
```

All fuzz targets are listed in [ci.yml](.github/workflows/ci.yml).

## License

MIT. See [LICENSE](LICENSE).
