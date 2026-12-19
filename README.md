# go-zerocsv

[![Go Reference](https://pkg.go.dev/badge/github.com/fikrimohammad/go-zerocsv.svg)](https://pkg.go.dev/github.com/fikrimohammad/go-zerocsv)
[![CI](https://github.com/fikrimohammad/go-zerocsv/actions/workflows/ci.yml/badge.svg)](https://github.com/fikrimohammad/go-zerocsv/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/fikrimohammad/go-zerocsv.svg)](LICENSE)

A CSV reader and writer for Go that does not allocate per record. It parses
CSV the same way as `encoding/csv` and is faster than it in all 67 benchmark
cases on amd64 and arm64.

```bash
go get github.com/fikrimohammad/go-zerocsv
```

Requires Go 1.18 or later. No dependencies outside the standard library.

## Reading

```go
r := zerocsv.NewReader(strings.NewReader("id,name,score\n1,Alice,9.5\n"))
for {
	rec, err := r.Read()
	if err == io.EOF {
		break
	}
	if err != nil {
		log.Fatal(err)
	}
	if rec.IsFirst() {
		continue // header
	}
	var id int
	var name string
	var score float64
	if err := rec.Scan(&id, &name, &score); err != nil {
		log.Fatal(err)
	}
}
```

**A `Record` from `Read` is valid only until the next `Read` or `ReadAll`**,
including the call that returns `io.EOF`. Copy what you keep. Records from
`ReadAll` stay valid.

| Method | Returns | Allocates |
|---|---|---|
| `Len()` | Number of fields | No |
| `Scan(&a, &b, ...)` | Converts each field into its destination | Only for `*string`, a too-small `*[]byte`, and errors |
| `String(i)` | Field `i`, or `""` if out of range | Yes |
| `Bytes(i, dst)` | Field `i` copied into `dst` | Only if `dst` is too small |
| `Strings()` | All fields | Yes |
| `IsFirst()` | Whether this is the first row | No |
| `Error()` | The error returned with the record, or nil | No |

`Scan` takes one destination per field: `*string`, `*[]byte`, `*bool`, all
`*int` and `*uint` types, `*float32`, `*float64`, or a `FieldScanner`. Numbers
and booleans are parsed with `strconv`.

## Writing

```go
w := zerocsv.NewWriter(os.Stdout)
row := make([]zerocsv.Column, 3)
for _, u := range users {
	row[0] = zerocsv.ColumnInt(u.ID)
	row[1] = zerocsv.ColumnString(u.Name)
	row[2] = zerocsv.ColumnFloat64(u.Score)
	if err := w.Write(row...); err != nil {
		log.Fatal(err)
	}
}
if err := w.Flush(); err != nil {
	log.Fatal(err)
}
```

| Column | Written as |
|---|---|
| `ColumnString`, `ColumnBytes` | The text. `ColumnBytes` does not copy the slice |
| `ColumnInt`, `ColumnInt8` … `ColumnInt64` | Decimal |
| `ColumnUint`, `ColumnUint8` … `ColumnUint64`, `ColumnUintptr` | Decimal |
| `ColumnFloat64`, `ColumnFloat32` | Shortest exact decimal, no exponent; `NaN`, `+Inf`, `-Inf` |
| `ColumnBool` | `true` or `false` |
| `ColumnValuer` | The text from `AppendCSV`; nil is an empty field |

`Write` does not allocate, except through a `ColumnValuer`. Quoting follows
`encoding/csv`. `WriteAll` writes many records and flushes. Call `Flush` when
done; until then the last records are only in memory.

## Custom types

```go
type FieldScanner interface{ ScanCSV(field []byte) error }            // field is valid only during the call
type FieldValuer interface{ AppendCSV(dst []byte) ([]byte, error) }  // append unquoted text to dst
```

An error from `AppendCSV` stops the Writer, and nothing of that record is
written.

## Options

| Option | Applies to | Default | Effect |
|---|---|---|---|
| `WithDelimiter(d byte)` | Reader, Writer | `','` | Single ASCII byte other than NUL, `"`, `\r`, `\n` |
| `WithFieldsPerRecord(n)` | Reader, Writer | `0` | `n > 0`: exactly `n` fields. `0`: as many as the first record. `n < 0`: no check |
| `WithLazyQuotes()` | Reader | Off | As `LazyQuotes` in `encoding/csv` |
| `WithComment(c byte)` | Reader | None | As `Comment` in `encoding/csv` |
| `WithTrimLeadingSpace()` | Reader | Off | As `TrimLeadingSpace` in `encoding/csv` |
| `WithCRLF()` | Writer | Off | As `UseCRLF` in `encoding/csv` |
| `WithBufferSize(n)` | Reader, Writer | `4096` | Initial buffer size |
| `WithMaxBufferSize(n)` | Reader, Writer | No limit | Larger records return `ErrRecordTooLarge` |

Reader and Writer have `FieldsPerRecord()`. The Reader has `InputOffset()` and
`FieldPos(i)`, as in `encoding/csv`.

## Errors

| Error | Returned by | Reading continues |
|---|---|---|
| `ErrFieldCount` | `Read`, `ReadAll`, `Write` | Yes; the record is returned or written |
| `ErrBareQuote`, `ErrQuote` | `Read`, `ReadAll` | Yes; the line is skipped |
| `ErrRecordTooLarge` | All read and write methods | No |
| `ErrInvalidDelim` | All read and write methods | No |
| `ErrEmptyRecord` | `Write`, `Scan` | Yes |
| `ErrNilDestination`, `ErrNilDestinationPointer` | `Scan` | Yes |
| I/O and `AppendCSV` errors | Read and write methods | No |

`ErrFieldCount`, `ErrBareQuote` and `ErrQuote` are the `encoding/csv` values.
`Read` wraps them in a `*csv.ParseError` with the same line and column as
`encoding/csv`. The Reader reuses that value until the next call.

## Differences from `encoding/csv`

| | `encoding/csv` | go-zerocsv |
|---|---|---|
| Record from `Read` | `[]string` | `Record`, valid until the next `Read` |
| `*csv.ParseError` from `Read` | New per error | Reused per Reader |
| `ReadAll` on error | No records | Records read before the error |
| Bad quote in the first row | Sets the field count | Does not set the field count |
| Values to write | `[]string` | Typed `Column` values |
| Delimiter and comment | Any rune | Single byte |

Reader and Writer are not safe for concurrent use.

## Performance

Throughput of go-zerocsv divided by `encoding/csv`, median of 10 rounds:

| Case | Ryzen 5 8400F | EPYC 9V45 (GitHub amd64) | Neoverse-N2 (GitHub arm64) |
|---|---:|---:|---:|
| `read/realistic` | 2.21x | 1.95x | 2.53x |
| `read/1B_fields` | 3.74x | 3.42x | 4.60x |
| `read/40B_fields` | 1.22x | 1.07x | 1.48x |
| `read/1MB_fields` | 1.62x | 1.44x | 1.77x |
| `read/quoted_20B` | 1.82x | 1.77x | 2.08x |
| `read/ReadAll` | 1.21x | 1.20x | 1.46x |
| `read/typed_values` | 1.24x | 1.17x | 1.48x |
| `read/field_positions` | 1.14x | 1.08x | 1.31x |
| `write/realistic` | 2.07x | 2.20x | 2.14x |
| `write/1B_fields` | 2.13x | 2.61x | 1.90x |
| `write/1MB_fields` | 2.00x | 1.53x | 1.81x |
| `write/quoted_1B` | 2.01x | 2.11x | 1.92x |
| `write/quoted_300B` | 9.10x | 9.50x | 6.82x |
| `write/one_column_3B_bufio` | 1.17x | 1.08x | 1.05x |
| `write/typed_values` | 1.36x | 1.45x | 1.45x |

Allocations for one pass over each case's input:

| Case | `encoding/csv` | go-zerocsv |
|---|---:|---:|
| `read/realistic` | 2,719 (258 KB) | 2 (0.1 KB) |
| `read/1MB_fields` | 40 (30,227 KB) | 14 (8,186 KB) |
| `read/ReadAll` | 5,029 (786 KB) | 23 (697 KB) |
| `write/realistic` | 1 (4 KB) | 0 |
| `write/typed_values` | 21,003 (168 KB) | 1 (0.2 KB) |

All 67 cases:

```sh
go test ./benchmark -run 'TestCompare$' -compare 10 -benchtime 200ms -timeout 0 -v
```

## Contributing

```bash
golangci-lint run ./...
go test -race -count=1 ./...
go test -run='^$' -fuzz='^FuzzReaderConformance$' -fuzztime=60s .
```

The fuzz targets are listed in `.github/workflows/ci.yml`.

## License

MIT. See [LICENSE](LICENSE).
