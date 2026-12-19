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
much memory as its largest record. At the end of the input the buffer goes back
to a pool for the next Reader, so reading many small files allocates almost
nothing. You convert the fields you need with `Scan`,
which parses numbers and booleans straight from the buffer.

The Writer takes typed columns, such as `ColumnInt(42)` or
`ColumnFloat64(1.5)`, and formats them into its own buffer. You don't need
`strconv` and don't create a string for each value.

**Use go-zerocsv when** you read or write many records, for example large
imports or exports, and memory use or garbage collection matters.

**Use `encoding/csv` when** you need a delimiter or comment character longer
than one byte, such as `'§'`. See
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
`errors.Is(err, zerocsv.ErrFieldCount)`. `ErrBareQuote`, `ErrQuote` and
`ErrFieldCount` are the same values as in `encoding/csv`, so
`errors.Is(err, csv.ErrFieldCount)` matches too.

`Read` returns these three errors in a `*csv.ParseError`, with the same line
and column as `encoding/csv`. Get it with `errors.As`. The Reader reuses it, so,
like the record, it is valid until the next call; copy the values you need.
The errors that `ReadAll` and `Error()` return stay valid.

A quote error doesn't come with a record. A misplaced quote can hide where a
row really ends, so if partial data is not acceptable, stop at the first
error. If you skip bad rows instead, handle the errors like this:

```go
package main

import (
	"encoding/csv"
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
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				fmt.Printf("skipped line %d: %v\n", pe.StartLine, pe.Err)
			}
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
skipped line 3: bare " in non-quoted-field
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
| `WithComment(c byte)` | Reader | None | Skips lines that start with `c`, as `Comment` in `encoding/csv`. A `c` after leading space or inside a quoted field is part of the field. `c` must be a single ASCII byte other than the delimiter, NUL, `"`, `\r` and `\n`; any other value makes every call return `ErrInvalidDelim` |
| `WithTrimLeadingSpace()` | Reader | Off | Ignores Unicode white space at the start of each field, as `TrimLeadingSpace` in `encoding/csv`, including a delimiter that is white space, such as `'\t'` |
| `WithCRLF()` | Writer | Off | Ends each record with `\r\n` instead of `\n`. As with `encoding/csv`'s `UseCRLF`, a `\n` inside a field is written as `\r\n` and a `\r` inside a field is dropped |
| `WithBufferSize(n int)` | Reader, Writer | `4096` | Initial buffer size in bytes. The Reader's buffer grows for larger records; the Writer's grows or writes a larger record in parts, see [Memory use](#memory-use) |
| `WithMaxBufferSize(n int)` | Reader, Writer | No limit | Maximum record size in bytes. A larger record returns `ErrRecordTooLarge`. The Reader's buffer never grows beyond `n`; the Writer can briefly use more while it adds the field that exceeds it |

`FieldsPerRecord()` on the Reader or Writer returns the expected number of
fields. With the default it is `0` until the first record, then that record's
field count. As in `encoding/csv`, `InputOffset()` on the Reader returns the
number of input bytes read up to the end of the last record, and
`FieldPos(i)` returns the line and column on which field `i` of the last record
starts.

## Differences from `encoding/csv`

go-zerocsv reads CSV the same way as `encoding/csv`, including with
`LazyQuotes` and `FieldsPerRecord`. This is checked by fuzz tests that compare
both libraries on random input. These are the differences:

| | `encoding/csv` | go-zerocsv |
|---|---|---|
| Record from `Read` | A new `[]string`, or a reused one with `ReuseRecord` | A `Record` that is valid until the next `Read` |
| `*csv.ParseError` from `Read` | A new value for each error | One value, reused by the next call |
| `ReadAll` on error | Returns no records | Returns the records read before the error |
| A bad quote in the first row, with the default field count | Expects as many fields as came before the quote | The row doesn't set the field count; the next good row does |
| Values to write | `[]string` | Typed `Column` values, formatted by the Writer |

go-zerocsv doesn't support delimiters and comment characters longer than one
byte, such as `'§'`. It supports single-byte delimiters, such as `,`, `;`, tab
and `|`.

`Reader` and `Writer` are not safe for concurrent use, the same as in
`encoding/csv`. Use one per goroutine.

## Performance

The `benchmark` folder compares go-zerocsv with `encoding/csv` on 67 cases:
36 for reading and 31 for writing. Each case processes the same CSV text with
both libraries, for example a realistic export, fields of 1 byte to 1 MB, quoted
fields, escaped quotes, line breaks inside fields, bad rows, comment lines,
leading space, CRLF, field positions, `ReadAll`, and typed values. Every case runs 10 rounds, alternating the two libraries, and the
table shows the median.

Run it yourself:

```sh
go test ./benchmark -run 'TestCompare$' -compare 10 -benchtime 200ms -timeout 0 -v
```

The results below come from three machines: a desktop with an AMD Ryzen 5
8400F (Go 1.26.5), and the GitHub Actions runners for amd64 (AMD EPYC 9V74, Go
1.26.11) and arm64 (Neoverse-V3, Go 1.26.12). The runners run the same command
in the [Benchmark workflow](.github/workflows/benchmark.yml).

### Speed

A ratio is go-zerocsv's throughput divided by `encoding/csv`'s, so 2.00x means
twice as fast. **go-zerocsv is faster in all 67 cases on all three machines.**
This table shows a selection, including the closest cases:

| Case | AMD Ryzen 5 8400F (desktop) | AMD EPYC 9V74 (GitHub amd64) | Neoverse-V3 (GitHub arm64) |
|---|---:|---:|---:|
| `read/realistic` | 2.27x | 2.04x | 2.32x |
| `read/1B_fields` | 3.81x | 3.73x | 4.03x |
| `read/40B_fields` | 1.22x | 1.05x | 1.14x |
| `read/1KB_fields` | 2.37x | 2.97x | 2.09x |
| `read/1MB_fields` | 1.63x | 1.71x | 1.43x |
| `read/quoted_20B` | 1.84x | 1.68x | 2.15x |
| `read/escaped_quotes` | 1.82x | 1.70x | 2.19x |
| `read/crlf` | 2.46x | 2.35x | 2.44x |
| `read/two_line_file` | 4.86x | 5.42x | 5.28x |
| `read/ReadAll` | 1.19x | 1.12x | 1.47x |
| `read/typed_values` | 1.42x | 1.34x | 1.41x |
| `write/realistic` | 2.07x | 2.11x | 2.33x |
| `write/1B_fields` | 2.05x | 2.44x | 2.44x |
| `write/40B_fields` | 1.85x | 1.89x | 1.96x |
| `write/1KB_fields` | 2.00x | 2.01x | 1.91x |
| `write/1MB_fields` | 2.01x | 2.00x | 1.96x |
| `write/quoted_20B` | 2.67x | 2.67x | 3.28x |
| `write/escaped_quotes` | 2.93x | 2.81x | 2.41x |
| `write/two_line_file` | 10.14x | 11.30x | 15.32x |
| `write/realistic_bufio` | 1.93x | 1.95x | 2.16x |
| `write/one_column_3B_bufio` | 1.17x | 1.05x | 1.18x |
| `write/typed_values` | 1.37x | 1.42x | 1.26x |
| `read/comments` | 1.52x | 1.38x | 1.28x |
| `read/trim_space` | 1.80x | 1.70x | 1.52x |
| `read/crlf_line_breaks` | 1.47x | 1.40x | 1.88x |
| `read/field_positions` | 1.26x | 1.23x | 1.35x |
| `write/crlf_line_breaks` | 1.99x | 1.65x | 2.12x |

The closest cases are:

- `write/one_column_3B_bufio` (1.05x to 1.18x): records of one 3-byte field,
  written to a `*bufio.Writer`. Both libraries pass every record to the
  `*bufio.Writer` right away, and that call is a large part of the work for
  such short records.
- `read/40B_fields` (1.05x to 1.22x): short plain fields, where `encoding/csv`
  is already fast.

`read/two_line_file` (4.9x to 5.4x) and `write/two_line_file` (10x to 15x) read
and write a file of two lines with a new Reader or Writer each time.
`encoding/csv` allocates a 4 KB buffer for every Reader and Writer, while
go-zerocsv takes its buffer from a pool.

<a id="memory"></a>
### Memory

The allocations and KB are for processing a case's whole input once, measured
on the Ryzen; the runners differ by less than 1 KB. **In every case go-zerocsv
allocates no more often and no more memory than `encoding/csv`.** A selection:

| Case | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|
| `read/realistic` | 2,719 | 2 | 258.2 | 0.1 |
| `read/1MB_fields` | 40 | 14 | 30,226.8 | 8,186.2 |
| `read/crlf` | 2,900 | 2 | 230.3 | 0.1 |
| `read/ReadAll` | 5,029 | 23 | 785.5 | 696.8 |
| `read/typed_values` | 7,015 | 5 | 223.4 | 0.1 |
| `write/realistic` | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 21,003 | 1 | 168.1 | 0.2 |

The Reader and the Writer take their 4 KB buffers from a pool (see
[Memory use when reading](#memory-use-when-reading) and
[Memory use](#memory-use)), so the Writer makes 0 allocations. The garbage
collector empties the pool now and then, which shows up as a fraction of a KB,
as in `write/1MB_fields`. The other allocations are the benchmark's own, such
as its `bytes.Reader` and, in `write/typed_values`, the `[]Column` for the row,
and buffers that grew for large records. In `read/1MB_fields` a record has two
1 MB fields, and the buffer doubles from 4 KB until it holds one; the buffers on
the way add up to 8 MB. `ReadAll` keeps every record, so its memory grows with
the input; it stores records in shared blocks instead of a slice for each
record.

<details>
<summary>All 67 cases: AMD Ryzen 5 8400F (desktop)</summary>

| Case | `encoding/csv` MB/s | go-zerocsv MB/s | Ratio | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|---:|---:|---:|
| `read/realistic` | 744 | 1,687 | 2.27x | 2,719 | 2 | 258.2 | 0.1 |
| `read/empty_fields` | 94 | 337 | 3.57x | 14 | 2 | 5.0 | 0.1 |
| `read/1B_fields` | 161 | 613 | 3.81x | 13,124 | 2 | 209.9 | 0.1 |
| `read/4B_fields` | 377 | 1,123 | 2.98x | 5,261 | 2 | 250.9 | 0.1 |
| `read/8B_fields` | 636 | 1,533 | 2.41x | 2,932 | 2 | 232.8 | 0.1 |
| `read/20B_fields` | 1,190 | 2,084 | 1.75x | 1,268 | 2 | 259.5 | 0.1 |
| `read/40B_fields` | 1,837 | 2,237 | 1.22x | 659 | 2 | 266.4 | 0.1 |
| `read/100B_fields` | 3,163 | 7,396 | 2.34x | 279 | 2 | 267.7 | 0.1 |
| `read/300B_fields` | 5,110 | 12,275 | 2.40x | 107 | 2 | 277.1 | 0.1 |
| `read/1KB_fields` | 5,827 | 13,792 | 2.37x | 49 | 4 | 327.5 | 24.1 |
| `read/10KB_fields` | 4,821 | 9,953 | 2.06x | 28 | 6 | 570.1 | 120.4 |
| `read/64KB_fields` | 4,613 | 9,314 | 2.02x | 35 | 10 | 3,874.9 | 1,017.5 |
| `read/1MB_fields` | 3,297 | 5,385 | 1.63x | 40 | 14 | 30,226.8 | 8,186.2 |
| `read/quoted_1B` | 312 | 649 | 2.08x | 6,570 | 2 | 107.5 | 0.1 |
| `read/quoted_3B` | 447 | 978 | 2.19x | 4,387 | 2 | 141.6 | 0.1 |
| `read/quoted_20B` | 1,235 | 2,272 | 1.84x | 1,210 | 2 | 228.9 | 0.1 |
| `read/quoted_300B` | 4,957 | 8,665 | 1.75x | 106 | 2 | 274.1 | 0.1 |
| `read/quoted_64KB` | 4,085 | 6,240 | 1.53x | 35 | 10 | 3,874.9 | 1,017.7 |
| `read/one_column_3B` | 136 | 372 | 2.74x | 65,544 | 2 | 209.0 | 0.1 |
| `read/one_column_40B` | 924 | 1,685 | 1.82x | 6,401 | 2 | 303.9 | 0.1 |
| `read/500_columns` | 485 | 1,116 | 2.30x | 123 | 2 | 275.4 | 0.1 |
| `read/crlf` | 633 | 1,559 | 2.46x | 2,900 | 2 | 230.3 | 0.1 |
| `read/line_breaks` | 713 | 2,103 | 2.95x | 1,709 | 2 | 243.0 | 0.1 |
| `read/escaped_quotes` | 702 | 1,278 | 1.82x | 1,160 | 2 | 219.3 | 0.1 |
| `read/only_quotes` | 268 | 451 | 1.69x | 1,237 | 2 | 138.2 | 0.1 |
| `read/json` | 493 | 1,023 | 2.08x | 2,663 | 2 | 211.5 | 0.1 |
| `read/two_line_file` | 15 | 75 | 4.86x | 11 | 2 | 4.3 | 0.1 |
| `read/lazy_quotes` | 634 | 1,311 | 2.07x | 3,296 | 2 | 261.3 | 0.1 |
| `read/bad_rows` | 184 | 538 | 2.93x | 27,608 | 2 | 759.0 | 0.1 |
| `read/blank_lines` | 129 | 334 | 2.59x | 32,780 | 2 | 106.8 | 0.1 |
| `read/comments` | 826 | 1,252 | 1.52x | 2,219 | 3 | 211.3 | 0.1 |
| `read/trim_space` | 548 | 986 | 1.80x | 2,537 | 2 | 241.1 | 0.1 |
| `read/crlf_line_breaks` | 723 | 1,065 | 1.47x | 1,597 | 2 | 227.2 | 0.1 |
| `read/ReadAll` | 517 | 613 | 1.19x | 5,029 | 23 | 785.5 | 696.8 |
| `read/typed_values` | 273 | 388 | 1.42x | 7,015 | 5 | 223.4 | 0.1 |
| `read/field_positions` | 547 | 689 | 1.26x | 5,016 | 1 | 278.2 | 0.0 |
| `write/realistic` | 772 | 1,599 | 2.07x | 1 | 0 | 4.0 | 0.0 |
| `write/empty_fields` | 145 | 180 | 1.25x | 1 | 0 | 4.0 | 0.0 |
| `write/1B_fields` | 221 | 453 | 2.05x | 1 | 0 | 4.0 | 0.0 |
| `write/4B_fields` | 479 | 924 | 1.93x | 1 | 0 | 4.0 | 0.0 |
| `write/8B_fields` | 725 | 1,301 | 1.80x | 1 | 0 | 4.0 | 0.0 |
| `write/20B_fields` | 1,103 | 1,792 | 1.63x | 1 | 0 | 4.0 | 0.0 |
| `write/40B_fields` | 1,349 | 2,499 | 1.85x | 1 | 0 | 4.0 | 0.0 |
| `write/100B_fields` | 1,574 | 2,945 | 1.87x | 1 | 0 | 4.0 | 0.0 |
| `write/300B_fields` | 1,655 | 3,283 | 1.98x | 1 | 0 | 4.0 | 0.0 |
| `write/1KB_fields` | 1,759 | 3,526 | 2.00x | 1 | 0 | 4.0 | 0.0 |
| `write/10KB_fields` | 1,791 | 3,690 | 2.06x | 1 | 0 | 4.0 | 0.0 |
| `write/64KB_fields` | 1,849 | 3,712 | 2.01x | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1,854 | 3,721 | 2.01x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_1B` | 265 | 400 | 1.51x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_3B` | 275 | 575 | 2.09x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_20B` | 784 | 2,094 | 2.67x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_300B` | 1,931 | 17,948 | 9.29x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_64KB` | 2,297 | 30,553 | 13.30x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_3B` | 382 | 601 | 1.57x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_40B` | 1,320 | 2,205 | 1.67x | 1 | 0 | 4.0 | 0.0 |
| `write/500_columns` | 553 | 1,171 | 2.12x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf` | 726 | 1,306 | 1.80x | 1 | 0 | 4.0 | 0.0 |
| `write/line_breaks` | 580 | 2,367 | 4.08x | 1 | 0 | 4.0 | 0.0 |
| `write/escaped_quotes` | 370 | 1,086 | 2.93x | 1 | 0 | 4.0 | 0.0 |
| `write/only_quotes` | 174 | 412 | 2.37x | 1 | 0 | 4.0 | 0.0 |
| `write/json` | 400 | 973 | 2.43x | 1 | 0 | 4.0 | 0.0 |
| `write/two_line_file` | 25 | 249 | 10.14x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf_line_breaks` | 583 | 1,161 | 1.99x | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 781 | 1,507 | 1.93x | 0 | 0 | 0.0 | 0.0 |
| `write/one_column_3B_bufio` | 386 | 450 | 1.17x | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 290 | 397 | 1.37x | 21,003 | 1 | 168.1 | 0.2 |

</details>

<details>
<summary>All 67 cases: AMD EPYC 9V74 (GitHub amd64)</summary>

| Case | `encoding/csv` MB/s | go-zerocsv MB/s | Ratio | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|---:|---:|---:|
| `read/realistic` | 651 | 1,326 | 2.04x | 2,719 | 2 | 258.2 | 0.1 |
| `read/empty_fields` | 75 | 267 | 3.55x | 14 | 2 | 5.0 | 0.1 |
| `read/1B_fields` | 129 | 480 | 3.73x | 13,124 | 2 | 209.9 | 0.1 |
| `read/4B_fields` | 314 | 889 | 2.83x | 5,261 | 2 | 250.9 | 0.1 |
| `read/8B_fields` | 541 | 1,209 | 2.23x | 2,932 | 2 | 232.8 | 0.1 |
| `read/20B_fields` | 1,046 | 1,639 | 1.57x | 1,268 | 2 | 259.5 | 0.1 |
| `read/40B_fields` | 1,678 | 1,762 | 1.05x | 659 | 2 | 266.4 | 0.1 |
| `read/100B_fields` | 2,700 | 5,777 | 2.14x | 279 | 2 | 267.7 | 0.1 |
| `read/300B_fields` | 4,028 | 9,597 | 2.38x | 107 | 2 | 277.1 | 0.1 |
| `read/1KB_fields` | 4,039 | 11,989 | 2.97x | 49 | 4 | 327.5 | 24.1 |
| `read/10KB_fields` | 3,508 | 8,934 | 2.55x | 28 | 6 | 570.1 | 120.2 |
| `read/64KB_fields` | 3,634 | 8,736 | 2.40x | 35 | 10 | 3,874.9 | 1,016.9 |
| `read/1MB_fields` | 3,560 | 6,096 | 1.71x | 40 | 14 | 30,226.8 | 8,185.5 |
| `read/quoted_1B` | 249 | 511 | 2.05x | 6,570 | 2 | 107.5 | 0.1 |
| `read/quoted_3B` | 356 | 770 | 2.16x | 4,387 | 2 | 141.6 | 0.1 |
| `read/quoted_20B` | 1,063 | 1,786 | 1.68x | 1,210 | 2 | 228.9 | 0.1 |
| `read/quoted_300B` | 3,889 | 6,786 | 1.74x | 106 | 2 | 274.1 | 0.1 |
| `read/quoted_64KB` | 3,386 | 5,900 | 1.74x | 35 | 10 | 3,874.9 | 1,017.0 |
| `read/one_column_3B` | 105 | 294 | 2.79x | 65,544 | 2 | 209.0 | 0.1 |
| `read/one_column_40B` | 834 | 1,326 | 1.59x | 6,401 | 2 | 303.9 | 0.1 |
| `read/500_columns` | 404 | 876 | 2.17x | 123 | 2 | 275.4 | 0.1 |
| `read/crlf` | 525 | 1,232 | 2.35x | 2,900 | 2 | 230.3 | 0.1 |
| `read/line_breaks` | 605 | 1,658 | 2.74x | 1,709 | 2 | 243.0 | 0.1 |
| `read/escaped_quotes` | 583 | 994 | 1.70x | 1,160 | 2 | 219.3 | 0.1 |
| `read/only_quotes` | 209 | 355 | 1.69x | 1,237 | 2 | 138.2 | 0.1 |
| `read/json` | 407 | 812 | 1.99x | 2,663 | 2 | 211.5 | 0.1 |
| `read/two_line_file` | 11 | 61 | 5.42x | 11 | 2 | 4.3 | 0.1 |
| `read/lazy_quotes` | 528 | 1,027 | 1.95x | 3,296 | 2 | 261.3 | 0.1 |
| `read/bad_rows` | 152 | 426 | 2.80x | 27,608 | 2 | 759.0 | 0.1 |
| `read/blank_lines` | 103 | 261 | 2.55x | 32,780 | 2 | 106.8 | 0.1 |
| `read/comments` | 711 | 982 | 1.38x | 2,219 | 3 | 211.3 | 0.1 |
| `read/trim_space` | 456 | 776 | 1.70x | 2,537 | 2 | 241.1 | 0.1 |
| `read/crlf_line_breaks` | 601 | 841 | 1.40x | 1,597 | 2 | 227.2 | 0.1 |
| `read/ReadAll` | 466 | 520 | 1.12x | 5,029 | 24 | 785.5 | 696.6 |
| `read/typed_values` | 221 | 297 | 1.34x | 7,015 | 5 | 223.4 | 0.1 |
| `read/field_positions` | 438 | 539 | 1.23x | 5,016 | 1 | 278.2 | 0.1 |
| `write/realistic` | 601 | 1,269 | 2.11x | 1 | 0 | 4.0 | 0.0 |
| `write/empty_fields` | 113 | 260 | 2.29x | 1 | 0 | 4.0 | 0.0 |
| `write/1B_fields` | 173 | 422 | 2.44x | 1 | 0 | 4.0 | 0.0 |
| `write/4B_fields` | 366 | 725 | 1.98x | 1 | 0 | 4.0 | 0.0 |
| `write/8B_fields` | 556 | 1,029 | 1.85x | 1 | 0 | 4.0 | 0.0 |
| `write/20B_fields` | 850 | 1,438 | 1.69x | 1 | 0 | 4.0 | 0.0 |
| `write/40B_fields` | 1,057 | 1,998 | 1.89x | 1 | 0 | 4.0 | 0.0 |
| `write/100B_fields` | 1,236 | 2,322 | 1.88x | 1 | 0 | 4.0 | 0.0 |
| `write/300B_fields` | 1,294 | 2,584 | 2.00x | 1 | 0 | 4.0 | 0.0 |
| `write/1KB_fields` | 1,378 | 2,765 | 2.01x | 1 | 0 | 4.0 | 0.0 |
| `write/10KB_fields` | 1,251 | 2,894 | 2.31x | 1 | 0 | 4.0 | 0.0 |
| `write/64KB_fields` | 1,451 | 2,905 | 2.00x | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1,457 | 2,915 | 2.00x | 1 | 0 | 4.0 | 0.1 |
| `write/quoted_1B` | 203 | 313 | 1.54x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_3B` | 206 | 450 | 2.18x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_20B` | 612 | 1,636 | 2.67x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_300B` | 1,551 | 14,185 | 9.14x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_64KB` | 1,958 | 24,569 | 12.55x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_3B` | 299 | 424 | 1.42x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_40B` | 1,030 | 1,733 | 1.68x | 1 | 0 | 4.0 | 0.0 |
| `write/500_columns` | 430 | 919 | 2.14x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf` | 560 | 1,035 | 1.85x | 1 | 0 | 4.0 | 0.0 |
| `write/line_breaks` | 473 | 1,874 | 3.96x | 1 | 0 | 4.0 | 0.0 |
| `write/escaped_quotes` | 306 | 860 | 2.81x | 1 | 0 | 4.0 | 0.0 |
| `write/only_quotes` | 140 | 322 | 2.29x | 1 | 0 | 4.0 | 0.0 |
| `write/json` | 322 | 767 | 2.38x | 1 | 0 | 4.0 | 0.0 |
| `write/two_line_file` | 17 | 196 | 11.30x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf_line_breaks` | 480 | 790 | 1.65x | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 606 | 1,181 | 1.95x | 0 | 0 | 0.0 | 0.0 |
| `write/one_column_3B_bufio` | 299 | 314 | 1.05x | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 223 | 315 | 1.42x | 21,003 | 1 | 168.1 | 0.2 |

</details>

<details>
<summary>All 67 cases: Neoverse-V3 (GitHub arm64)</summary>

| Case | `encoding/csv` MB/s | go-zerocsv MB/s | Ratio | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|---:|---:|---:|
| `read/realistic` | 710 | 1,644 | 2.32x | 2,719 | 2 | 258.2 | 0.1 |
| `read/empty_fields` | 68 | 272 | 3.97x | 14 | 2 | 5.0 | 0.1 |
| `read/1B_fields` | 126 | 509 | 4.03x | 13,124 | 2 | 209.9 | 0.1 |
| `read/4B_fields` | 326 | 968 | 2.97x | 5,261 | 2 | 250.9 | 0.1 |
| `read/8B_fields` | 566 | 1,364 | 2.41x | 2,932 | 2 | 232.8 | 0.1 |
| `read/20B_fields` | 1,137 | 1,857 | 1.63x | 1,268 | 2 | 259.5 | 0.1 |
| `read/40B_fields` | 1,694 | 1,931 | 1.14x | 659 | 2 | 266.4 | 0.1 |
| `read/100B_fields` | 2,561 | 4,608 | 1.80x | 279 | 2 | 267.7 | 0.1 |
| `read/300B_fields` | 3,802 | 6,952 | 1.83x | 107 | 2 | 277.1 | 0.1 |
| `read/1KB_fields` | 3,806 | 7,954 | 2.09x | 49 | 4 | 327.5 | 24.1 |
| `read/10KB_fields` | 3,330 | 7,324 | 2.20x | 28 | 6 | 570.1 | 120.3 |
| `read/64KB_fields` | 3,779 | 7,330 | 1.94x | 35 | 10 | 3,874.9 | 1,016.9 |
| `read/1MB_fields` | 4,099 | 5,878 | 1.43x | 40 | 14 | 30,226.8 | 8,185.2 |
| `read/quoted_1B` | 230 | 531 | 2.31x | 6,570 | 2 | 107.5 | 0.1 |
| `read/quoted_3B` | 347 | 795 | 2.29x | 4,387 | 2 | 141.6 | 0.1 |
| `read/quoted_20B` | 1,059 | 2,278 | 2.15x | 1,210 | 2 | 228.9 | 0.1 |
| `read/quoted_300B` | 3,849 | 6,806 | 1.77x | 106 | 2 | 274.1 | 0.1 |
| `read/quoted_64KB` | 3,764 | 5,230 | 1.39x | 35 | 10 | 3,874.9 | 1,016.9 |
| `read/one_column_3B` | 115 | 261 | 2.26x | 65,544 | 2 | 209.0 | 0.1 |
| `read/one_column_40B` | 829 | 1,266 | 1.53x | 6,401 | 2 | 303.9 | 0.1 |
| `read/500_columns` | 421 | 1,037 | 2.46x | 123 | 2 | 275.4 | 0.1 |
| `read/crlf` | 571 | 1,390 | 2.44x | 2,900 | 2 | 230.3 | 0.1 |
| `read/line_breaks` | 610 | 2,244 | 3.68x | 1,709 | 2 | 243.0 | 0.1 |
| `read/escaped_quotes` | 459 | 1,004 | 2.19x | 1,160 | 2 | 219.3 | 0.1 |
| `read/only_quotes` | 134 | 336 | 2.51x | 1,237 | 2 | 138.2 | 0.1 |
| `read/json` | 321 | 800 | 2.49x | 2,663 | 2 | 211.5 | 0.1 |
| `read/two_line_file` | 11 | 60 | 5.28x | 11 | 2 | 4.3 | 0.1 |
| `read/lazy_quotes` | 518 | 1,313 | 2.53x | 3,296 | 2 | 261.3 | 0.1 |
| `read/bad_rows` | 140 | 427 | 3.04x | 27,608 | 2 | 759.0 | 0.1 |
| `read/blank_lines` | 97 | 291 | 3.02x | 32,780 | 2 | 106.8 | 0.1 |
| `read/comments` | 772 | 992 | 1.28x | 2,219 | 3 | 211.3 | 0.1 |
| `read/trim_space` | 539 | 819 | 1.52x | 2,537 | 2 | 241.1 | 0.1 |
| `read/crlf_line_breaks` | 528 | 993 | 1.88x | 1,597 | 2 | 227.2 | 0.1 |
| `read/ReadAll` | 441 | 646 | 1.47x | 5,029 | 24 | 785.5 | 696.6 |
| `read/typed_values` | 273 | 385 | 1.41x | 7,015 | 5 | 223.4 | 0.1 |
| `read/field_positions` | 493 | 663 | 1.35x | 5,016 | 1 | 278.2 | 0.1 |
| `write/realistic` | 719 | 1,675 | 2.33x | 1 | 0 | 4.0 | 0.0 |
| `write/empty_fields` | 122 | 425 | 3.47x | 1 | 0 | 4.0 | 0.0 |
| `write/1B_fields` | 197 | 482 | 2.44x | 1 | 0 | 4.0 | 0.0 |
| `write/4B_fields` | 459 | 1,018 | 2.22x | 1 | 0 | 4.0 | 0.0 |
| `write/8B_fields` | 726 | 1,342 | 1.85x | 1 | 0 | 4.0 | 0.0 |
| `write/20B_fields` | 1,013 | 1,910 | 1.89x | 1 | 0 | 4.0 | 0.0 |
| `write/40B_fields` | 1,311 | 2,571 | 1.96x | 1 | 0 | 4.0 | 0.0 |
| `write/100B_fields` | 1,540 | 2,830 | 1.84x | 1 | 0 | 4.0 | 0.0 |
| `write/300B_fields` | 1,603 | 3,088 | 1.93x | 1 | 0 | 4.0 | 0.0 |
| `write/1KB_fields` | 1,716 | 3,269 | 1.91x | 1 | 0 | 4.0 | 0.0 |
| `write/10KB_fields` | 1,806 | 3,536 | 1.96x | 1 | 0 | 4.0 | 0.0 |
| `write/64KB_fields` | 1,823 | 3,551 | 1.95x | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1,795 | 3,525 | 1.96x | 1 | 0 | 4.0 | 0.1 |
| `write/quoted_1B` | 240 | 352 | 1.47x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_3B` | 274 | 521 | 1.90x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_20B` | 644 | 2,116 | 3.28x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_300B` | 1,392 | 12,925 | 9.28x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_64KB` | 1,586 | 12,964 | 8.17x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_3B` | 341 | 547 | 1.60x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_40B` | 1,279 | 2,174 | 1.70x | 1 | 0 | 4.0 | 0.0 |
| `write/500_columns` | 574 | 1,291 | 2.25x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf` | 720 | 1,352 | 1.88x | 1 | 0 | 4.0 | 0.0 |
| `write/line_breaks` | 404 | 2,290 | 5.67x | 1 | 0 | 4.0 | 0.0 |
| `write/escaped_quotes` | 313 | 755 | 2.41x | 1 | 0 | 4.0 | 0.0 |
| `write/only_quotes` | 124 | 174 | 1.41x | 1 | 0 | 4.0 | 0.0 |
| `write/json` | 251 | 464 | 1.85x | 1 | 0 | 4.0 | 0.0 |
| `write/two_line_file` | 16 | 238 | 15.32x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf_line_breaks` | 417 | 884 | 2.12x | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 727 | 1,573 | 2.16x | 0 | 0 | 0.0 | 0.0 |
| `write/one_column_3B_bufio` | 340 | 400 | 1.18x | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 263 | 331 | 1.26x | 21,003 | 1 | 168.1 | 0.2 |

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
