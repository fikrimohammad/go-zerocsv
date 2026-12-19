# go-zerocsv

[![Go Reference](https://pkg.go.dev/badge/github.com/fikrimohammad/go-zerocsv.svg)](https://pkg.go.dev/github.com/fikrimohammad/go-zerocsv)
[![CI](https://github.com/fikrimohammad/go-zerocsv/actions/workflows/ci.yml/badge.svg)](https://github.com/fikrimohammad/go-zerocsv/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/fikrimohammad/go-zerocsv.svg)](LICENSE)

go-zerocsv reads and writes CSV in Go without allocating memory for each
record. It reads CSV the same way as the standard library's `encoding/csv`. In
every case of its comparison suite it is faster than `encoding/csv` and
allocates no more memory, on amd64 and arm64 (see [Performance](#performance)).

The Reader keeps one buffer and reuses it for every record. A record returned
by `Read` points into that buffer, so reading a file of any size uses about as
much memory as its largest record. You convert the fields you need with `Scan`,
which parses numbers and booleans straight from the buffer.

The Writer takes typed columns, such as `ColumnInt(42)` or
`ColumnFloat64(1.5)`, and formats them into its own buffer. You don't need
`strconv` and don't create a string for each value.

**Use go-zerocsv when** you read or write many records, for example large
imports or exports, and memory use or garbage collection matters.

**Use `encoding/csv` when** you need a feature go-zerocsv doesn't have:
comment lines, trimming leading spaces, error positions (line and column), or
writing `\r\n` inside fields. See
[Differences from `encoding/csv`](#differences-from-encodingcsv).

## Contents

- [Installation](#installation)
- [Quick start](#quick-start)
- [Reading](#reading)
- [Handling errors](#handling-errors)
- [Writing](#writing)
- [Options](#options)
- [Differences from `encoding/csv`](#differences-from-encodingcsv)
- [Performance](#performance)
- [How it works](#how-it-works)
- [Contributing](#contributing)
- [License](#license)

## Installation

```bash
go get github.com/fikrimohammad/go-zerocsv
```

go-zerocsv needs Go 1.18 or later and has no dependencies outside the standard
library.

## Quick start

### Reading

This program reads a header row and two records, and converts each record's
fields into Go values:

```go
package main

import (
	"fmt"
	"io"
	"log"
	"strings"

	zerocsv "github.com/fikrimohammad/go-zerocsv"
)

func main() {
	input := "id,name,score,active\n1,Alice,9.5,true\n2,Bob,7.25,false\n"
	r := zerocsv.NewReader(strings.NewReader(input))

	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatal(err)
		}
		if rec.IsFirst() {
			continue // skip the header row
		}

		var (
			id     int
			name   string
			score  float64
			active bool
		)
		if err := rec.Scan(&id, &name, &score, &active); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%d %s %.2f %t\n", id, name, score, active)
	}
}
```

Output:

```text
1 Alice 9.50 true
2 Bob 7.25 false
```

### Writing

This program writes a header row and two records to standard output:

```go
package main

import (
	"log"
	"os"

	zerocsv "github.com/fikrimohammad/go-zerocsv"
)

type user struct {
	id     int
	name   string
	score  float64
	active bool
}

func main() {
	users := []user{
		{1, "Alice", 9.5, true},
		{2, "Bob, Jr.", 7.25, false},
	}

	w := zerocsv.NewWriter(os.Stdout)
	err := w.Write(
		zerocsv.ColumnString("id"),
		zerocsv.ColumnString("name"),
		zerocsv.ColumnString("score"),
		zerocsv.ColumnString("active"),
	)
	if err != nil {
		log.Fatal(err)
	}

	row := make([]zerocsv.Column, 4) // reused for every record
	for _, u := range users {
		row[0] = zerocsv.ColumnInt(u.id)
		row[1] = zerocsv.ColumnString(u.name)
		row[2] = zerocsv.ColumnFloat64(u.score)
		row[3] = zerocsv.ColumnBool(u.active)
		if err := w.Write(row...); err != nil {
			log.Fatal(err)
		}
	}

	// Flush writes the buffered records. Without it, output can be lost.
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
}
```

Output:

```text
id,name,score,active
1,Alice,9.5,true
2,"Bob, Jr.",7.25,false
```

The name `Bob, Jr.` contains the delimiter, so the Writer puts it in quotes.

## Reading

### Records and how long they stay valid

`NewReader(r, options...)` returns a Reader. Each call to `Read` returns the
next record as a `Record`, or `io.EOF` when no records remain.

A `Record` from `Read` points into the Reader's buffer. **Its fields are valid
only until the next call to `Read` or `ReadAll`.** If you need a value later,
convert or copy it before reading on: `Scan` and `String` create values of
their own, and `Bytes` copies into a slice you provide.

This includes the call that returns `io.EOF` or a final error. At that point
the Reader gives its memory back to a pool, and other Readers and Writers reuse
it, so the last record also changes. See
[Memory use when reading](#memory-use-when-reading).

Empty lines are skipped. A line ends with `\n` or `\r\n`. A quoted field can
contain the delimiter, quotes written as `""`, and line breaks. In a quoted
field, `\r\n` becomes `\n`, as in `encoding/csv`.

### Getting fields

| Method | Returns | Allocates |
|---|---|---|
| `rec.Len()` | Number of fields | No |
| `rec.Scan(&a, &b, ...)` | Converts every field into the value that each pointer points to (see below) | Only for `*string`, for `*[]byte` without enough capacity, and for errors |
| `rec.String(i)` | Field `i` as a string, or `""` if `i` is out of range | Yes |
| `rec.Bytes(i, dst)` | Field `i`, copied into `dst`'s memory. Returns `dst[:0]` if `i` is out of range | Only if `dst` is too small |
| `rec.Strings()` | All fields as a `[]string` | Yes |
| `rec.IsFirst()` | Whether the record is the first row of the input, for example a header | No |
| `rec.Error()` | The error `Read` returned with the record, such as `ErrFieldCount`, or nil | No |

`Scan` needs exactly one destination for each field, in order. It accepts
these destination types:

| Destination | Conversion |
|---|---|
| `*string` | The field text. Allocates a new string |
| `*[]byte` | The field text, copied into the slice's existing memory if it fits |
| `*bool` | `strconv.ParseBool`: `1`, `t`, `T`, `TRUE`, `true`, `True`, and the same for false |
| `*int`, `*int8`, `*int16`, `*int32`, `*int64` | `strconv.ParseInt`, base 10, with a range check for the type |
| `*uint`, `*uint8`, `*uint16`, `*uint32`, `*uint64`, `*uintptr` | `strconv.ParseUint`, base 10, with a range check for the type |
| `*float32`, `*float64` | `strconv.ParseFloat` |
| A `FieldScanner` | Your own method, see [Custom types](#custom-types) |

When a field cannot be converted, `Scan` returns an error that names the
field, for example
`zerocsv: scan field 0: strconv.ParseInt: parsing "abc": invalid syntax`.
Fields before it have already been stored.

### Reading every record at once

`ReadAll` reads all remaining records and returns them as a `[]Record`. Unlike
records from `Read`, **these records stay valid**. At the end of the input,
`ReadAll` returns a nil error, not `io.EOF`.

```go
package main

import (
	"fmt"
	"log"
	"strings"

	zerocsv "github.com/fikrimohammad/go-zerocsv"
)

func main() {
	input := "id,name\n1,Alice\n2,Bob\n"
	records, err := zerocsv.NewReader(strings.NewReader(input)).ReadAll()
	if err != nil {
		log.Fatal(err)
	}
	for _, rec := range records {
		fmt.Println(rec.Len(), rec.Strings())
	}
}
```

Output:

```text
2 [id name]
2 [1 Alice]
2 [2 Bob]
```

`ReadAll` stores the text of many records together in blocks of memory of up
to 48 KB, or more for a larger record. A block is freed when none of its
records is in use, so keeping a single record keeps its whole block in memory.
To keep only a few records for a long time, copy them with `Strings`.

### Memory use when reading

The Reader's buffer has 4 KB by default (`WithBufferSize` changes it). When
`Read` or `ReadAll` reports the end of the input or a final error, a 4 KB
buffer goes back to a pool shared by all Readers and Writers, together with the
Reader's other memory. Creating a Reader for every file or request therefore
usually doesn't allocate.

- **Records larger than the buffer** make the buffer double until a record
  fits, for example from 4 KB to 128 KB for a 100 KB field. Only the 4 KB
  buffer goes back to the pool; larger buffers stay with their Reader.
- **A Reader that you stop reading before its end** keeps its memory, and the
  garbage collector frees it with the Reader.
- **The garbage collector empties the pool now and then**, so a busy program
  still allocates a buffer once in a while.

## Handling errors

| Error | Returned by | Cause | Can you continue? |
|---|---|---|---|
| `io.EOF` | `Read` | No records remain | No, reading is done |
| `ErrFieldCount` | `Read`, `ReadAll`, `Write` | The record has a different number of fields than expected (see `WithFieldsPerRecord`) | Yes. `Read` returns the record with the error, and `Write` still writes it |
| `ErrBareQuote` | `Read`, `ReadAll` | A `"` inside a field that doesn't start with a quote, such as `ab"c` | Yes. The line is skipped and the next `Read` starts on the next line |
| `ErrQuote` | `Read`, `ReadAll` | A quoted field with a `"` that isn't doubled, such as `"ab"c"` | Yes, as for `ErrBareQuote` |
| `ErrRecordTooLarge` | `Read`, `ReadAll`, `Write`, `WriteAll`, `Flush` | The record is larger than `WithMaxBufferSize` | No |
| `ErrInvalidDelim` | `Read`, `ReadAll`, `Write`, `WriteAll`, `Flush` | The delimiter given to `WithDelimiter` is not allowed | No |
| `ErrEmptyRecord` | `Write`, `Scan` | `Write` was called without columns, or `Scan` on a record without fields | Yes |
| `ErrNilDestination` | `Scan` | A destination is `nil` | Yes |
| `ErrNilDestinationPointer` | `Scan` | A destination is a nil pointer, such as `(*int)(nil)` | Yes |
| An error from the `io.Reader` or `io.Writer` | `Read`, `ReadAll`, `Write`, `WriteAll`, `Flush` | Reading or writing failed | No |
| An error from `AppendCSV` | `Write`, `WriteAll`, `Flush` | Your `FieldValuer` failed | No |

When you can't continue, every later call returns the same error. `Error()` on
the Reader or Writer returns the first error that stopped it, or nil. On the
Reader, it also returns a bad-quote error after reading has continued past it. Compare errors with `errors.Is`, for example
`errors.Is(err, zerocsv.ErrFieldCount)`. They are this package's own values, so
they don't match `encoding/csv`'s errors.

A quote error doesn't come with a record. A misplaced quote can hide where a
row really ends, so if partial data is not acceptable, stop at the first
error. If you skip bad rows instead, handle the errors like this:

```go
package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"strings"

	zerocsv "github.com/fikrimohammad/go-zerocsv"
)

func main() {
	input := "id,name\n1,Alice\n2,Bo\"b\n3,Carol,extra\n4,Dave\n"
	r := zerocsv.NewReader(strings.NewReader(input))

	for {
		rec, err := r.Read()
		switch {
		case err == io.EOF:
			return
		case errors.Is(err, zerocsv.ErrBareQuote), errors.Is(err, zerocsv.ErrQuote):
			fmt.Println("skipped a row:", err)
			continue
		case errors.Is(err, zerocsv.ErrFieldCount):
			fmt.Println("wrong number of fields:", rec.Strings())
			continue
		case err != nil:
			log.Fatal(err)
		}
		fmt.Println("row:", rec.Strings())
	}
}
```

Output:

```text
row: [id name]
row: [1 Alice]
skipped a row: bare " in non-quoted field
wrong number of fields: [3 Carol extra]
row: [4 Dave]
```

The first row has two fields, so every row must have two fields. That's the
default; `WithFieldsPerRecord` changes it.

## Writing

### Columns

`NewWriter(w, options...)` returns a Writer. `Write(columns...)` writes one
record. Each column is a value of type `Column`, created by one of these
functions:

| Function | Written as |
|---|---|
| `ColumnString(s)` | `s` |
| `ColumnBytes(b)` | `b`. The slice is not copied, so don't change it before `Write` returns |
| `ColumnInt`, `ColumnInt8`, `ColumnInt16`, `ColumnInt32`, `ColumnInt64` | Decimal, such as `-42` |
| `ColumnUint`, `ColumnUint8`, `ColumnUint16`, `ColumnUint32`, `ColumnUint64`, `ColumnUintptr` | Decimal, such as `42` |
| `ColumnFloat64(v)` | The shortest decimal that reads back as exactly `v`, never with an exponent: `1.5`, `0.1`, `1e21` as `1000000000000000000000`. `NaN`, `+Inf` and `-Inf` as those words |
| `ColumnFloat32(v)` | As `ColumnFloat64`, for 32-bit precision: `float32(0.1)` as `0.1` |
| `ColumnBool(v)` | `true` or `false` |
| `ColumnValuer(v)` | The text your `AppendCSV` method returns, see [Custom types](#custom-types). A nil `v` is an empty field |

A field is put in quotes if it contains the delimiter, `"`, `\r` or `\n`, if it
starts with a space or another Unicode space character, or if it is exactly
`\.`. Quotes inside a field are written as `""`. These are the same rules as in
`encoding/csv`. An empty field is not quoted, so a record with a single empty
field is written as an empty line, which readers skip.

### Allocation-free writing

`Write` doesn't allocate, whether you pass the columns as separate arguments,
as in `Write(a, b, c)`, or reuse one `[]Column` for every record and pass it as
`Write(row...)`, as in the [quick start](#writing). The exception is a custom
type, see [Custom types](#custom-types).

`WriteAll(rows)` writes many records and then calls `Flush`.

### Flushing

The Writer collects records in a buffer and writes them to the `io.Writer` when
the buffer is full. **Call `Flush` when you're done**, and check its error:
until then, the last records are only in memory.

If you pass a `*bufio.Writer` whose buffer is at least as large as the Writer's
buffer size (4 KB by default), the Writer passes each record to it as soon as
the record is complete, so you can mix records with your own writes to the
`*bufio.Writer`. `Flush` on the Writer then also flushes the `*bufio.Writer`.

### Memory use

The Writer's buffer has 4 KB by default (`WithBufferSize` changes it). A 4 KB
buffer comes from a pool shared by all Readers and Writers and goes back to it
on `Flush`, so creating a Writer for every file or request doesn't allocate.

A record larger than the buffer is handled in one of two ways:

- **Written in parts.** If no `WithMaxBufferSize` limit is set and no later
  column of the record is a custom type (`ColumnValuer`), nothing can stop the
  record halfway. The Writer writes the part it has built and continues, so it
  needs no more than its buffer, even for a field of many megabytes.
- **Kept whole.** Otherwise a later column could still fail, and nothing of a
  failed record may be written. The buffer grows to hold the whole record and
  keeps that size for later records. `WithMaxBufferSize` limits the size of a
  record.

## Custom types

A type can parse itself when read and format itself when written:

- **`FieldScanner`**: `ScanCSV(field []byte) error`. `Scan` calls it with the
  field's text. `field` points into the Reader's buffer and is valid only
  during the call, so copy any part you keep.
- **`FieldValuer`**: `AppendCSV(dst []byte) ([]byte, error)`. Append the field
  text, without quotes, to `dst` and return the result. The Writer adds quotes
  if needed. The memory behind `dst` is reused, so appending usually doesn't
  allocate. An error stops the Writer: nothing of the record is written, and
  every later `Write` and `Flush` returns the error.

```go
package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	zerocsv "github.com/fikrimohammad/go-zerocsv"
)

// Date is a date written as YYYY-MM-DD.
type Date time.Time

// ScanCSV implements zerocsv.FieldScanner.
func (d *Date) ScanCSV(field []byte) error {
	t, err := time.Parse("2006-01-02", string(field))
	if err != nil {
		return err
	}
	*d = Date(t)
	return nil
}

// AppendCSV implements zerocsv.FieldValuer.
func (d Date) AppendCSV(dst []byte) ([]byte, error) {
	return time.Time(d).AppendFormat(dst, "2006-01-02"), nil
}

func main() {
	r := zerocsv.NewReader(strings.NewReader("alice,2026-12-17\n"))
	rec, err := r.Read()
	if err != nil && err != io.EOF {
		log.Fatal(err)
	}
	var name string
	var joined Date
	if err := rec.Scan(&name, &joined); err != nil {
		log.Fatal(err)
	}
	fmt.Println(name, time.Time(joined).Weekday())

	next := Date(time.Time(joined).AddDate(0, 0, 1))
	w := zerocsv.NewWriter(os.Stdout)
	if err := w.Write(zerocsv.ColumnString(name), zerocsv.ColumnValuer(&next)); err != nil {
		log.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
}
```

Output:

```text
alice Thursday
alice,2026-12-18
```

Whether a custom type allocates depends on its methods and on how you pass it:

- This `ScanCSV` allocates once per value on Go 1.18, for `string(field)`, and
  not at all on Go 1.26.
- `ColumnValuer(&next)` passes a pointer and doesn't allocate.
  `ColumnValuer(next)` would allocate once per call, because Go copies a value
  larger than a pointer, such as a `time.Time`, into new memory when it is
  stored in an interface.

## Options

Pass options to `NewReader` or `NewWriter`. Each option affects only the side
it applies to.

| Option | Applies to | Default | Effect |
|---|---|---|---|
| `WithDelimiter(d byte)` | Reader, Writer | `','` | Field delimiter, for example `'\t'` or `';'`. Must be a single ASCII byte other than NUL, `"`, `\r` and `\n`; any other value makes every call return `ErrInvalidDelim` |
| `WithFieldsPerRecord(n int)` | Reader, Writer | `0` | `n > 0`: every record must have `n` fields. `0`: every record must have as many fields as the first. `n < 0`: no check. A mismatch returns `ErrFieldCount` |
| `WithLazyQuotes()` | Reader | Off | A bare `"` in an unquoted field, or a `"` that isn't doubled in a quoted field, is read as text instead of returning `ErrBareQuote` or `ErrQuote` |
| `WithCRLF()` | Writer | Off | Ends each record with `\r\n` instead of `\n`. Line breaks inside fields are written unchanged |
| `WithBufferSize(n int)` | Reader, Writer | `4096` | Initial buffer size in bytes. The Reader's buffer grows for larger records; the Writer's grows or writes a larger record in parts, see [Memory use](#memory-use) |
| `WithMaxBufferSize(n int)` | Reader, Writer | No limit | Maximum record size in bytes. A larger record returns `ErrRecordTooLarge`. The Reader's buffer never grows beyond `n`; the Writer can briefly use more while it adds the field that exceeds it |

`FieldsPerRecord()` on the Reader or Writer returns the expected number of
fields. With the default it is `0` until the first record, then that record's
field count.

## Differences from `encoding/csv`

go-zerocsv reads CSV the same way as `encoding/csv`, including with
`LazyQuotes` and `FieldsPerRecord`. This is checked by fuzz tests that compare
both libraries on random input. These are the differences:

| | `encoding/csv` | go-zerocsv |
|---|---|---|
| Record from `Read` | A new `[]string`, or a reused one with `ReuseRecord` | A `Record` that is valid until the next `Read` |
| Error position | `*csv.ParseError` with line and column | The plain error value, such as `ErrBareQuote`, without a position |
| `ReadAll` on error | Returns no records | Returns the records read before the error |
| A bad quote in the first row, with the default field count | Expects as many fields as came before the quote | The row doesn't set the field count; the next good row does |
| Line breaks in fields with CRLF output | `UseCRLF` writes `\n` inside a field as `\r\n` and drops a lone `\r` | `WithCRLF` writes fields unchanged |
| Values to write | `[]string` | Typed `Column` values, formatted by the Writer |

`encoding/csv` features that go-zerocsv doesn't have:

- `Comment`: lines starting with a comment character
- `TrimLeadingSpace`
- `FieldPos` and `InputOffset`
- Delimiters longer than one byte, such as `'§'` or `"||"`. These are planned
  for v2.

`Reader` and `Writer` are not safe for concurrent use, the same as in
`encoding/csv`. Use one per goroutine.

## Performance

The `benchmark` folder compares go-zerocsv with `encoding/csv` on 62 cases:
32 for reading and 30 for writing. Each case processes the same CSV text with
both libraries, for example a realistic export, fields of 1 byte to 1 MB, quoted
fields, escaped quotes, line breaks inside fields, bad rows, `ReadAll`, and
typed values. Every case runs 10 rounds, alternating the two libraries, and the
table shows the median.

Run it yourself:

```sh
go test ./benchmark -run 'TestCompare$' -compare 10 -benchtime 200ms -timeout 0 -v
```

The results below come from three machines: a desktop with an AMD Ryzen 5
8400F (Go 1.26.5), and the GitHub Actions runners for amd64 (AMD EPYC 9V74, Go
1.26.11) and arm64 (Neoverse-N2, Go 1.26.12). The runners run the same command
in the [Benchmark workflow](.github/workflows/benchmark.yml).

### Speed

A ratio is go-zerocsv's throughput divided by `encoding/csv`'s, so 2.00x means
twice as fast. **go-zerocsv is faster in all 62 cases on all three machines.**
This table shows a selection, including the closest cases:

| Case | AMD Ryzen 5 8400F (desktop) | AMD EPYC 9V74 (GitHub amd64) | Neoverse-N2 (GitHub arm64) |
|---|---:|---:|---:|
| `read/realistic` | 2.17x | 2.01x | 2.41x |
| `read/1B_fields` | 3.68x | 3.65x | 4.42x |
| `read/40B_fields` | 1.18x | 1.05x | 1.47x |
| `read/1KB_fields` | 2.19x | 2.78x | 2.59x |
| `read/1MB_fields` | 1.62x | 1.87x | 1.76x |
| `read/quoted_20B` | 1.30x | 1.22x | 1.36x |
| `read/escaped_quotes` | 1.43x | 1.39x | 1.64x |
| `read/crlf` | 2.38x | 2.36x | 2.69x |
| `read/two_line_file` | 1.13x | 1.11x | 1.11x |
| `read/ReadAll` | 1.20x | 1.17x | 1.47x |
| `read/typed_values` | 1.23x | 1.23x | 1.47x |
| `write/realistic` | 2.12x | 2.14x | 2.22x |
| `write/1B_fields` | 2.08x | 2.33x | 2.02x |
| `write/40B_fields` | 1.90x | 1.89x | 1.84x |
| `write/1KB_fields` | 2.00x | 1.99x | 1.76x |
| `write/1MB_fields` | 1.99x | 1.97x | 1.79x |
| `write/quoted_20B` | 2.64x | 2.59x | 2.69x |
| `write/escaped_quotes` | 2.88x | 2.74x | 2.35x |
| `write/two_line_file` | 9.49x | 13.02x | 16.16x |
| `write/realistic_bufio` | 1.97x | 2.01x | 2.02x |
| `write/one_column_3B_bufio` | 1.04x | 1.22x | 1.06x |
| `write/typed_values` | 1.38x | 1.42x | 1.49x |

The closest cases are:

- `write/one_column_3B_bufio` (1.04x to 1.22x): records of one 3-byte field,
  written to a `*bufio.Writer`. Both libraries pass every record to the
  `*bufio.Writer` right away, and that call is a large part of the work for
  such short records.
- `read/40B_fields` (1.05x to 1.47x) and `read/two_line_file` (1.11x to 1.13x):
  short plain fields, where `encoding/csv` is already fast, and a file of two
  lines, where setting up the Reader and its 4 KB buffer outweighs parsing.

`write/two_line_file` (9x to 16x) writes a file of two lines with a new Writer
each time. `encoding/csv` allocates a 4 KB buffer for every Writer, while
go-zerocsv takes its buffer from a pool.

<a id="memory"></a>
### Memory

The allocations and KB are for processing a case's whole input once, measured
on the Ryzen; the runners differ by less than 1 KB. **In every case go-zerocsv
allocates no more often and no more memory than `encoding/csv`.** A selection:

| Case | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|
| `read/realistic` | 2,719 | 7 | 258.2 | 4.4 |
| `read/1MB_fields` | 40 | 17 | 30,226.8 | 8,188.8 |
| `read/crlf` | 2,900 | 8 | 230.3 | 4.8 |
| `read/ReadAll` | 5,029 | 28 | 785.5 | 700.4 |
| `read/typed_values` | 7,015 | 10 | 223.4 | 4.5 |
| `write/realistic` | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1 | 0 | 4.0 | 0.1 |
| `write/realistic_bufio` | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 21,003 | 1 | 168.1 | 0.2 |

The Writer makes 0 allocations: its buffer comes from a pool (see
[Memory use](#memory-use)). The one allocation in `write/typed_values` is the
benchmark's own `[]Column` for the row. The garbage collector empties the pool now and then,
which shows up as a fraction of a KB, as in `write/1MB_fields`. The Reader's few
allocations are its buffer, which it creates once. In `read/1MB_fields` a record
has two 1 MB fields, and the buffer doubles from 4 KB until it holds one; the
buffers on the way add up to 8 MB. `ReadAll` keeps every record,
so its memory grows with the input; it stores records in shared blocks instead
of a slice for each record.

<details>
<summary>All 62 cases: AMD Ryzen 5 8400F (desktop)</summary>

| Case | `encoding/csv` MB/s | go-zerocsv MB/s | Ratio | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|---:|---:|---:|
| `read/realistic` | 761 | 1,653 | 2.17x | 2,719 | 7 | 258.2 | 4.4 |
| `read/empty_fields` | 94 | 326 | 3.48x | 14 | 8 | 5.0 | 4.8 |
| `read/1B_fields` | 161 | 593 | 3.68x | 13,124 | 8 | 209.9 | 4.8 |
| `read/4B_fields` | 383 | 1,099 | 2.87x | 5,261 | 8 | 250.9 | 4.8 |
| `read/8B_fields` | 637 | 1,497 | 2.35x | 2,932 | 8 | 232.8 | 4.8 |
| `read/20B_fields` | 1,197 | 2,027 | 1.69x | 1,268 | 8 | 259.5 | 4.8 |
| `read/40B_fields` | 1,847 | 2,181 | 1.18x | 659 | 8 | 266.4 | 4.8 |
| `read/100B_fields` | 3,088 | 7,033 | 2.28x | 279 | 8 | 267.7 | 4.8 |
| `read/300B_fields` | 5,047 | 11,472 | 2.27x | 107 | 8 | 277.1 | 4.8 |
| `read/1KB_fields` | 5,797 | 12,675 | 2.19x | 49 | 15 | 327.5 | 29.5 |
| `read/10KB_fields` | 4,800 | 9,973 | 2.08x | 28 | 13 | 570.1 | 124.5 |
| `read/64KB_fields` | 4,159 | 9,000 | 2.16x | 35 | 16 | 3,874.9 | 1,020.7 |
| `read/1MB_fields` | 3,179 | 5,144 | 1.62x | 40 | 17 | 30,226.8 | 8,188.8 |
| `read/quoted_1B` | 312 | 406 | 1.30x | 6,570 | 8 | 107.5 | 4.8 |
| `read/quoted_3B` | 452 | 601 | 1.33x | 4,387 | 8 | 141.6 | 4.8 |
| `read/quoted_20B` | 1,266 | 1,643 | 1.30x | 1,210 | 8 | 228.9 | 4.8 |
| `read/quoted_300B` | 5,151 | 7,348 | 1.43x | 106 | 8 | 274.1 | 4.8 |
| `read/quoted_64KB` | 4,176 | 6,223 | 1.49x | 35 | 16 | 3,874.9 | 1,020.7 |
| `read/one_column_3B` | 134 | 367 | 2.73x | 65,544 | 4 | 209.0 | 4.1 |
| `read/one_column_40B` | 970 | 1,637 | 1.69x | 6,401 | 4 | 303.9 | 4.1 |
| `read/500_columns` | 497 | 1,055 | 2.12x | 123 | 13 | 275.4 | 35.4 |
| `read/crlf` | 639 | 1,519 | 2.38x | 2,900 | 8 | 230.3 | 4.8 |
| `read/line_breaks` | 720 | 2,006 | 2.79x | 1,709 | 7 | 243.0 | 4.4 |
| `read/escaped_quotes` | 715 | 1,026 | 1.43x | 1,160 | 10 | 219.3 | 5.9 |
| `read/only_quotes` | 267 | 402 | 1.51x | 1,237 | 10 | 138.2 | 5.6 |
| `read/json` | 505 | 965 | 1.91x | 2,663 | 8 | 211.5 | 4.5 |
| `read/two_line_file` | 17 | 19 | 1.13x | 11 | 5 | 4.3 | 4.1 |
| `read/lazy_quotes` | 646 | 1,275 | 1.98x | 3,296 | 9 | 261.3 | 4.8 |
| `read/bad_rows` | 184 | 406 | 2.20x | 27,608 | 7 | 759.0 | 4.3 |
| `read/blank_lines` | 128 | 248 | 1.93x | 32,780 | 6 | 106.8 | 4.2 |
| `read/ReadAll` | 525 | 630 | 1.20x | 5,029 | 28 | 785.5 | 700.4 |
| `read/typed_values` | 303 | 373 | 1.23x | 7,015 | 10 | 223.4 | 4.5 |
| `write/realistic` | 751 | 1,594 | 2.12x | 1 | 0 | 4.0 | 0.0 |
| `write/empty_fields` | 145 | 176 | 1.22x | 1 | 0 | 4.0 | 0.0 |
| `write/1B_fields` | 217 | 451 | 2.08x | 1 | 0 | 4.0 | 0.0 |
| `write/4B_fields` | 483 | 919 | 1.90x | 1 | 0 | 4.0 | 0.0 |
| `write/8B_fields` | 726 | 1,295 | 1.78x | 1 | 0 | 4.0 | 0.0 |
| `write/20B_fields` | 1,096 | 1,819 | 1.66x | 1 | 0 | 4.0 | 0.0 |
| `write/40B_fields` | 1,332 | 2,537 | 1.90x | 1 | 0 | 4.0 | 0.0 |
| `write/100B_fields` | 1,560 | 2,937 | 1.88x | 1 | 0 | 4.0 | 0.0 |
| `write/300B_fields` | 1,646 | 3,260 | 1.98x | 1 | 0 | 4.0 | 0.0 |
| `write/1KB_fields` | 1,751 | 3,494 | 2.00x | 1 | 0 | 4.0 | 0.0 |
| `write/10KB_fields` | 1,812 | 3,651 | 2.01x | 1 | 0 | 4.0 | 0.0 |
| `write/64KB_fields` | 1,835 | 3,683 | 2.01x | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1,847 | 3,668 | 1.99x | 1 | 0 | 4.0 | 0.1 |
| `write/quoted_1B` | 263 | 402 | 1.53x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_3B` | 276 | 576 | 2.08x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_20B` | 778 | 2,055 | 2.64x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_300B` | 1,836 | 17,906 | 9.75x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_64KB` | 2,269 | 30,580 | 13.47x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_3B` | 375 | 547 | 1.46x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_40B` | 1,311 | 2,167 | 1.65x | 1 | 0 | 4.0 | 0.0 |
| `write/500_columns` | 555 | 1,157 | 2.09x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf` | 723 | 1,302 | 1.80x | 1 | 0 | 4.0 | 0.0 |
| `write/line_breaks` | 576 | 2,381 | 4.14x | 1 | 0 | 4.0 | 0.0 |
| `write/escaped_quotes` | 371 | 1,067 | 2.88x | 1 | 0 | 4.0 | 0.0 |
| `write/only_quotes` | 173 | 411 | 2.37x | 1 | 0 | 4.0 | 0.0 |
| `write/json` | 394 | 956 | 2.43x | 1 | 0 | 4.0 | 0.0 |
| `write/two_line_file` | 25 | 241 | 9.49x | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 762 | 1,503 | 1.97x | 0 | 0 | 0.0 | 0.0 |
| `write/one_column_3B_bufio` | 379 | 396 | 1.04x | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 288 | 396 | 1.38x | 21,003 | 1 | 168.1 | 0.2 |

</details>

<details>
<summary>All 62 cases: AMD EPYC 9V74 (GitHub amd64)</summary>

| Case | `encoding/csv` MB/s | go-zerocsv MB/s | Ratio | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|---:|---:|---:|
| `read/realistic` | 555 | 1,115 | 2.01x | 2,719 | 7 | 258.2 | 4.4 |
| `read/empty_fields` | 63 | 217 | 3.44x | 14 | 8 | 5.0 | 4.8 |
| `read/1B_fields` | 111 | 404 | 3.65x | 13,124 | 8 | 209.9 | 4.8 |
| `read/4B_fields` | 266 | 738 | 2.77x | 5,261 | 8 | 250.9 | 4.8 |
| `read/8B_fields` | 460 | 1,035 | 2.25x | 2,932 | 8 | 232.8 | 4.8 |
| `read/20B_fields` | 860 | 1,336 | 1.55x | 1,268 | 8 | 259.5 | 4.8 |
| `read/40B_fields` | 1,372 | 1,443 | 1.05x | 659 | 8 | 266.4 | 4.8 |
| `read/100B_fields` | 2,240 | 4,716 | 2.11x | 279 | 8 | 267.7 | 4.8 |
| `read/300B_fields` | 3,308 | 7,920 | 2.39x | 107 | 8 | 277.1 | 4.8 |
| `read/1KB_fields` | 3,471 | 9,658 | 2.78x | 49 | 15 | 327.5 | 29.5 |
| `read/10KB_fields` | 2,795 | 7,113 | 2.55x | 28 | 13 | 570.1 | 124.4 |
| `read/64KB_fields` | 2,800 | 7,235 | 2.58x | 35 | 16 | 3,874.9 | 1,020.5 |
| `read/1MB_fields` | 2,633 | 4,933 | 1.87x | 40 | 17 | 30,226.8 | 8,188.4 |
| `read/quoted_1B` | 207 | 274 | 1.33x | 6,570 | 8 | 107.5 | 4.8 |
| `read/quoted_3B` | 304 | 412 | 1.35x | 4,387 | 8 | 141.6 | 4.8 |
| `read/quoted_20B` | 930 | 1,135 | 1.22x | 1,210 | 8 | 228.9 | 4.8 |
| `read/quoted_300B` | 3,127 | 4,773 | 1.53x | 106 | 8 | 274.1 | 4.8 |
| `read/quoted_64KB` | 2,393 | 4,350 | 1.82x | 35 | 16 | 3,874.9 | 1,020.5 |
| `read/one_column_3B` | 91 | 250 | 2.74x | 65,544 | 4 | 209.0 | 4.1 |
| `read/one_column_40B` | 666 | 1,103 | 1.66x | 6,401 | 4 | 303.9 | 4.1 |
| `read/500_columns` | 329 | 715 | 2.17x | 123 | 13 | 275.4 | 35.4 |
| `read/crlf` | 427 | 1,009 | 2.36x | 2,900 | 8 | 230.3 | 4.8 |
| `read/line_breaks` | 504 | 1,351 | 2.68x | 1,709 | 7 | 243.0 | 4.4 |
| `read/escaped_quotes` | 496 | 690 | 1.39x | 1,160 | 10 | 219.3 | 5.9 |
| `read/only_quotes` | 179 | 274 | 1.53x | 1,237 | 10 | 138.2 | 5.6 |
| `read/json` | 341 | 644 | 1.89x | 2,663 | 8 | 211.5 | 4.5 |
| `read/two_line_file` | 9 | 10 | 1.11x | 11 | 5 | 4.3 | 4.1 |
| `read/lazy_quotes` | 448 | 873 | 1.95x | 3,296 | 9 | 261.3 | 4.8 |
| `read/bad_rows` | 124 | 278 | 2.23x | 27,608 | 7 | 759.0 | 4.3 |
| `read/blank_lines` | 84 | 163 | 1.93x | 32,780 | 6 | 106.8 | 4.2 |
| `read/ReadAll` | 370 | 434 | 1.17x | 5,029 | 28 | 785.5 | 700.4 |
| `read/typed_values` | 205 | 252 | 1.23x | 7,015 | 10 | 223.4 | 4.5 |
| `write/realistic` | 513 | 1,097 | 2.14x | 1 | 0 | 4.0 | 0.0 |
| `write/empty_fields` | 92 | 137 | 1.49x | 1 | 0 | 4.0 | 0.0 |
| `write/1B_fields` | 144 | 336 | 2.33x | 1 | 0 | 4.0 | 0.0 |
| `write/4B_fields` | 313 | 606 | 1.93x | 1 | 0 | 4.0 | 0.0 |
| `write/8B_fields` | 483 | 854 | 1.77x | 1 | 0 | 4.0 | 0.0 |
| `write/20B_fields` | 709 | 1,241 | 1.75x | 1 | 0 | 4.0 | 0.0 |
| `write/40B_fields` | 902 | 1,704 | 1.89x | 1 | 0 | 4.0 | 0.0 |
| `write/100B_fields` | 1,104 | 2,056 | 1.86x | 1 | 0 | 4.0 | 0.0 |
| `write/300B_fields` | 1,148 | 2,258 | 1.97x | 1 | 0 | 4.0 | 0.0 |
| `write/1KB_fields` | 1,183 | 2,357 | 1.99x | 1 | 0 | 4.0 | 0.0 |
| `write/10KB_fields` | 1,048 | 2,497 | 2.38x | 1 | 0 | 4.0 | 0.0 |
| `write/64KB_fields` | 1,193 | 2,401 | 2.01x | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1,246 | 2,458 | 1.97x | 1 | 0 | 4.0 | 0.1 |
| `write/quoted_1B` | 175 | 261 | 1.49x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_3B` | 180 | 361 | 2.00x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_20B` | 510 | 1,322 | 2.59x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_300B` | 1,326 | 12,230 | 9.22x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_64KB` | 1,700 | 21,081 | 12.40x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_3B` | 250 | 410 | 1.64x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_40B` | 857 | 1,443 | 1.68x | 1 | 0 | 4.0 | 0.0 |
| `write/500_columns` | 356 | 761 | 2.14x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf` | 469 | 857 | 1.83x | 1 | 0 | 4.0 | 0.0 |
| `write/line_breaks` | 407 | 1,635 | 4.02x | 1 | 0 | 4.0 | 0.0 |
| `write/escaped_quotes` | 263 | 722 | 2.74x | 1 | 0 | 4.0 | 0.0 |
| `write/only_quotes` | 119 | 275 | 2.31x | 1 | 0 | 4.0 | 0.0 |
| `write/json` | 275 | 655 | 2.38x | 1 | 0 | 4.0 | 0.0 |
| `write/two_line_file` | 13 | 167 | 13.02x | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 518 | 1,042 | 2.01x | 0 | 0 | 0.0 | 0.0 |
| `write/one_column_3B_bufio` | 246 | 299 | 1.22x | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 185 | 264 | 1.42x | 21,003 | 1 | 168.1 | 0.2 |

</details>

<details>
<summary>All 62 cases: Neoverse-N2 (GitHub arm64)</summary>

| Case | `encoding/csv` MB/s | go-zerocsv MB/s | Ratio | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|---:|---:|---:|
| `read/realistic` | 525 | 1,268 | 2.41x | 2,719 | 7 | 258.2 | 4.4 |
| `read/empty_fields` | 66 | 247 | 3.74x | 14 | 8 | 5.0 | 4.8 |
| `read/1B_fields` | 102 | 450 | 4.42x | 13,124 | 8 | 209.9 | 4.8 |
| `read/4B_fields` | 233 | 836 | 3.59x | 5,261 | 8 | 250.9 | 4.8 |
| `read/8B_fields` | 399 | 1,051 | 2.64x | 2,932 | 8 | 232.8 | 4.8 |
| `read/20B_fields` | 801 | 1,572 | 1.96x | 1,268 | 8 | 259.5 | 4.8 |
| `read/40B_fields` | 1,137 | 1,670 | 1.47x | 659 | 8 | 266.4 | 4.8 |
| `read/100B_fields` | 1,669 | 3,837 | 2.30x | 279 | 8 | 267.7 | 4.8 |
| `read/300B_fields` | 2,437 | 5,873 | 2.41x | 107 | 8 | 277.1 | 4.8 |
| `read/1KB_fields` | 2,430 | 6,301 | 2.59x | 49 | 15 | 327.5 | 29.5 |
| `read/10KB_fields` | 2,145 | 4,747 | 2.21x | 28 | 13 | 570.1 | 124.4 |
| `read/64KB_fields` | 2,464 | 5,008 | 2.03x | 35 | 16 | 3,874.9 | 1,020.5 |
| `read/1MB_fields` | 3,033 | 5,326 | 1.76x | 40 | 17 | 30,226.8 | 8,188.4 |
| `read/quoted_1B` | 194 | 266 | 1.37x | 6,570 | 8 | 107.5 | 4.8 |
| `read/quoted_3B` | 278 | 397 | 1.43x | 4,387 | 8 | 141.6 | 4.8 |
| `read/quoted_20B` | 854 | 1,162 | 1.36x | 1,210 | 8 | 228.9 | 4.8 |
| `read/quoted_300B` | 2,587 | 4,421 | 1.71x | 106 | 8 | 274.1 | 4.8 |
| `read/quoted_64KB` | 2,542 | 3,873 | 1.52x | 35 | 16 | 3,874.9 | 1,020.5 |
| `read/one_column_3B` | 78 | 247 | 3.18x | 65,544 | 4 | 209.0 | 4.1 |
| `read/one_column_40B` | 625 | 1,213 | 1.94x | 6,401 | 4 | 303.9 | 4.1 |
| `read/500_columns` | 336 | 853 | 2.54x | 123 | 13 | 275.4 | 35.4 |
| `read/crlf` | 399 | 1,074 | 2.69x | 2,900 | 8 | 230.3 | 4.8 |
| `read/line_breaks` | 467 | 1,454 | 3.11x | 1,709 | 7 | 243.0 | 4.4 |
| `read/escaped_quotes` | 428 | 702 | 1.64x | 1,160 | 10 | 219.3 | 5.9 |
| `read/only_quotes` | 141 | 295 | 2.09x | 1,237 | 10 | 138.2 | 5.6 |
| `read/json` | 297 | 705 | 2.38x | 2,663 | 8 | 211.5 | 4.5 |
| `read/two_line_file` | 9 | 10 | 1.11x | 11 | 5 | 4.3 | 4.1 |
| `read/lazy_quotes` | 451 | 881 | 1.96x | 3,296 | 9 | 261.3 | 4.8 |
| `read/bad_rows` | 110 | 284 | 2.58x | 27,608 | 7 | 759.0 | 4.3 |
| `read/blank_lines` | 82 | 179 | 2.19x | 32,780 | 6 | 106.8 | 4.2 |
| `read/ReadAll` | 342 | 501 | 1.47x | 5,029 | 28 | 785.5 | 700.4 |
| `read/typed_values` | 182 | 266 | 1.47x | 7,015 | 10 | 223.4 | 4.5 |
| `write/realistic` | 534 | 1,186 | 2.22x | 1 | 0 | 4.0 | 0.0 |
| `write/empty_fields` | 109 | 228 | 2.11x | 1 | 0 | 4.0 | 0.0 |
| `write/1B_fields` | 168 | 339 | 2.02x | 1 | 0 | 4.0 | 0.0 |
| `write/4B_fields` | 357 | 710 | 1.99x | 1 | 0 | 4.0 | 0.0 |
| `write/8B_fields` | 482 | 851 | 1.77x | 1 | 0 | 4.0 | 0.0 |
| `write/20B_fields` | 776 | 1,282 | 1.65x | 1 | 0 | 4.0 | 0.0 |
| `write/40B_fields` | 944 | 1,734 | 1.84x | 1 | 0 | 4.0 | 0.0 |
| `write/100B_fields` | 1,100 | 1,968 | 1.79x | 1 | 0 | 4.0 | 0.0 |
| `write/300B_fields` | 1,210 | 2,052 | 1.70x | 1 | 0 | 4.0 | 0.0 |
| `write/1KB_fields` | 1,249 | 2,202 | 1.76x | 1 | 0 | 4.0 | 0.0 |
| `write/10KB_fields` | 1,316 | 2,382 | 1.81x | 1 | 0 | 4.0 | 0.0 |
| `write/64KB_fields` | 1,332 | 2,391 | 1.79x | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1,332 | 2,391 | 1.79x | 1 | 0 | 4.0 | 0.1 |
| `write/quoted_1B` | 184 | 261 | 1.42x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_3B` | 200 | 384 | 1.92x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_20B` | 507 | 1,362 | 2.69x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_300B` | 1,320 | 9,021 | 6.83x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_64KB` | 1,567 | 10,611 | 6.77x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_3B` | 282 | 442 | 1.57x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_40B` | 918 | 1,540 | 1.68x | 1 | 0 | 4.0 | 0.0 |
| `write/500_columns` | 419 | 913 | 2.18x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf` | 483 | 867 | 1.80x | 1 | 0 | 4.0 | 0.0 |
| `write/line_breaks` | 368 | 1,547 | 4.21x | 1 | 0 | 4.0 | 0.0 |
| `write/escaped_quotes` | 247 | 580 | 2.35x | 1 | 0 | 4.0 | 0.0 |
| `write/only_quotes` | 118 | 175 | 1.49x | 1 | 0 | 4.0 | 0.0 |
| `write/json` | 236 | 467 | 1.98x | 1 | 0 | 4.0 | 0.0 |
| `write/two_line_file` | 12 | 198 | 16.16x | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 545 | 1,102 | 2.02x | 0 | 0 | 0.0 | 0.0 |
| `write/one_column_3B_bufio` | 283 | 301 | 1.06x | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 180 | 269 | 1.49x | 21,003 | 1 | 168.1 | 0.2 |

</details>

## How it works

**Reading.** The Reader reads the input into one buffer. A record is a list of
field positions in that buffer, so returning a record copies nothing. When a
record continues past the end of the buffer, the Reader moves the unread data
to the front and reads more. If the record is larger than the whole buffer, the
buffer doubles in size and keeps that size for later records. Complete records
are searched several bytes at a time: one 64-bit operation checks eight bytes
for the delimiter, a quote or a line break, and long fields are searched with
`bytes.IndexByte`. Records with unusual content, such as
bad quotes or a record larger than the buffer, go to a byte-by-byte parser,
which decides every edge case.

**Writing.** The Writer formats each record straight into its buffer: numbers
with `strconv.AppendInt` and similar functions, text by copying. A field
shorter than eight bytes is checked and stored as one 64-bit word. When the
buffer is full, the complete records in it are written to the `io.Writer`. A
field that doesn't fit is written in parts or makes the buffer grow, as
described in [Memory use](#memory-use).

**Where allocations remain.** The Reader and the Writer take their default
buffers from a pool, and both buffers grow only for larger records. The
allocations left in the [memory table](#memory) are the benchmark's own and the
grown buffers. Apart from those, reading and writing records allocates only
for the things listed above: `Scan` into a `*string`, a too-small `*[]byte`,
errors, and values you convert yourself.

## Contributing

Bug reports and pull requests are welcome. Before opening a pull request, run
the checks that CI runs:

```bash
# Lint (https://golangci-lint.run)
golangci-lint run ./...

# Tests with the race detector
go test -race -count=1 ./...

# A fuzz target, for example the comparison of reading with encoding/csv
go test -run='^$' -fuzz='^FuzzReaderConformance$' -fuzztime=60s .
```

The fuzz targets are listed in `.github/workflows/ci.yml`. To compare
performance with `encoding/csv`, see [Performance](#performance).

## License

MIT. See [LICENSE](LICENSE).
