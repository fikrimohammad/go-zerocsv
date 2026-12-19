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
| `read/realistic` | 2.21x | 2.05x | 2.44x |
| `read/1B_fields` | 3.78x | 3.69x | 4.42x |
| `read/40B_fields` | 1.21x | 1.07x | 1.47x |
| `read/1KB_fields` | 2.33x | 2.86x | 2.58x |
| `read/1MB_fields` | 1.62x | 1.71x | 1.79x |
| `read/quoted_20B` | 1.43x | 1.23x | 1.39x |
| `read/escaped_quotes` | 1.51x | 1.37x | 1.66x |
| `read/crlf` | 2.44x | 2.29x | 2.74x |
| `read/two_line_file` | 4.47x | 5.13x | 5.33x |
| `read/ReadAll` | 1.19x | 1.18x | 1.42x |
| `read/typed_values` | 1.23x | 1.21x | 1.47x |
| `write/realistic` | 2.11x | 2.11x | 2.20x |
| `write/1B_fields` | 2.18x | 2.52x | 1.57x |
| `write/40B_fields` | 1.89x | 1.89x | 1.84x |
| `write/1KB_fields` | 2.00x | 2.01x | 1.77x |
| `write/1MB_fields` | 1.99x | 2.00x | 1.80x |
| `write/quoted_20B` | 2.68x | 2.71x | 2.67x |
| `write/escaped_quotes` | 2.91x | 2.81x | 2.39x |
| `write/two_line_file` | 9.42x | 11.15x | 16.06x |
| `write/realistic_bufio` | 1.96x | 1.97x | 2.04x |
| `write/one_column_3B_bufio` | 1.04x | 1.11x | 1.07x |
| `write/typed_values` | 1.38x | 1.40x | 1.47x |

The closest cases are:

- `write/one_column_3B_bufio` (1.04x to 1.11x): records of one 3-byte field,
  written to a `*bufio.Writer`. Both libraries pass every record to the
  `*bufio.Writer` right away, and that call is a large part of the work for
  such short records.
- `read/40B_fields` (1.07x to 1.47x): short plain fields, where `encoding/csv`
  is already fast.

`read/two_line_file` (4.5x to 5.3x) and `write/two_line_file` (9x to 16x) read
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
| `read/1MB_fields` | 40 | 14 | 30,226.8 | 8,186.3 |
| `read/crlf` | 2,900 | 2 | 230.3 | 0.1 |
| `read/ReadAll` | 5,029 | 23 | 785.5 | 696.8 |
| `read/typed_values` | 7,015 | 5 | 223.4 | 0.1 |
| `write/realistic` | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1 | 0 | 4.0 | 0.1 |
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
<summary>All 62 cases: AMD Ryzen 5 8400F (desktop)</summary>

| Case | `encoding/csv` MB/s | go-zerocsv MB/s | Ratio | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|---:|---:|---:|
| `read/realistic` | 754 | 1,666 | 2.21x | 2,719 | 2 | 258.2 | 0.1 |
| `read/empty_fields` | 94 | 328 | 3.51x | 14 | 2 | 5.0 | 0.1 |
| `read/1B_fields` | 158 | 598 | 3.78x | 13,124 | 2 | 209.9 | 0.1 |
| `read/4B_fields` | 380 | 1,107 | 2.91x | 5,261 | 2 | 250.9 | 0.1 |
| `read/8B_fields` | 635 | 1,510 | 2.38x | 2,932 | 2 | 232.8 | 0.1 |
| `read/20B_fields` | 1,205 | 2,085 | 1.73x | 1,268 | 2 | 259.5 | 0.1 |
| `read/40B_fields` | 1,840 | 2,234 | 1.21x | 659 | 2 | 266.4 | 0.1 |
| `read/100B_fields` | 3,199 | 7,318 | 2.29x | 279 | 2 | 267.7 | 0.1 |
| `read/300B_fields` | 5,134 | 12,045 | 2.35x | 107 | 2 | 277.1 | 0.1 |
| `read/1KB_fields` | 5,910 | 13,767 | 2.33x | 49 | 4 | 327.5 | 24.1 |
| `read/10KB_fields` | 4,937 | 10,220 | 2.07x | 28 | 6 | 570.1 | 120.4 |
| `read/64KB_fields` | 4,744 | 9,426 | 1.99x | 35 | 10 | 3,874.9 | 1,017.5 |
| `read/1MB_fields` | 3,308 | 5,368 | 1.62x | 40 | 14 | 30,226.8 | 8,186.3 |
| `read/quoted_1B` | 299 | 409 | 1.37x | 6,570 | 2 | 107.5 | 0.1 |
| `read/quoted_3B` | 422 | 606 | 1.44x | 4,387 | 2 | 141.6 | 0.1 |
| `read/quoted_20B` | 1,201 | 1,714 | 1.43x | 1,210 | 2 | 228.9 | 0.1 |
| `read/quoted_300B` | 4,980 | 7,763 | 1.56x | 106 | 2 | 274.1 | 0.1 |
| `read/quoted_64KB` | 4,403 | 6,595 | 1.50x | 35 | 10 | 3,874.9 | 1,017.6 |
| `read/one_column_3B` | 134 | 366 | 2.74x | 65,544 | 2 | 209.0 | 0.1 |
| `read/one_column_40B` | 975 | 1,660 | 1.70x | 6,401 | 2 | 303.9 | 0.1 |
| `read/500_columns` | 500 | 1,107 | 2.21x | 123 | 2 | 275.4 | 0.1 |
| `read/crlf` | 630 | 1,539 | 2.44x | 2,900 | 2 | 230.3 | 0.1 |
| `read/line_breaks` | 718 | 2,048 | 2.85x | 1,709 | 2 | 243.0 | 0.1 |
| `read/escaped_quotes` | 689 | 1,043 | 1.51x | 1,160 | 2 | 219.3 | 0.1 |
| `read/only_quotes` | 261 | 407 | 1.56x | 1,237 | 2 | 138.2 | 0.1 |
| `read/json` | 479 | 976 | 2.04x | 2,663 | 2 | 211.5 | 0.1 |
| `read/two_line_file` | 17 | 75 | 4.47x | 11 | 2 | 4.3 | 0.1 |
| `read/lazy_quotes` | 649 | 1,296 | 2.00x | 3,296 | 3 | 261.3 | 0.1 |
| `read/bad_rows` | 185 | 409 | 2.22x | 27,608 | 2 | 759.0 | 0.1 |
| `read/blank_lines` | 129 | 253 | 1.96x | 32,780 | 2 | 106.8 | 0.1 |
| `read/ReadAll` | 530 | 631 | 1.19x | 5,029 | 23 | 785.5 | 696.8 |
| `read/typed_values` | 300 | 369 | 1.23x | 7,015 | 5 | 223.4 | 0.1 |
| `write/realistic` | 755 | 1,593 | 2.11x | 1 | 0 | 4.0 | 0.0 |
| `write/empty_fields` | 145 | 179 | 1.24x | 1 | 0 | 4.0 | 0.0 |
| `write/1B_fields` | 213 | 463 | 2.18x | 1 | 0 | 4.0 | 0.0 |
| `write/4B_fields` | 480 | 922 | 1.92x | 1 | 0 | 4.0 | 0.0 |
| `write/8B_fields` | 727 | 1,291 | 1.78x | 1 | 0 | 4.0 | 0.0 |
| `write/20B_fields` | 1,088 | 1,815 | 1.67x | 1 | 0 | 4.0 | 0.0 |
| `write/40B_fields` | 1,333 | 2,518 | 1.89x | 1 | 0 | 4.0 | 0.0 |
| `write/100B_fields` | 1,562 | 2,914 | 1.87x | 1 | 0 | 4.0 | 0.0 |
| `write/300B_fields` | 1,636 | 3,260 | 1.99x | 1 | 0 | 4.0 | 0.0 |
| `write/1KB_fields` | 1,743 | 3,483 | 2.00x | 1 | 0 | 4.0 | 0.0 |
| `write/10KB_fields` | 1,818 | 3,651 | 2.01x | 1 | 0 | 4.0 | 0.0 |
| `write/64KB_fields` | 1,843 | 3,709 | 2.01x | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1,843 | 3,670 | 1.99x | 1 | 0 | 4.0 | 0.1 |
| `write/quoted_1B` | 262 | 405 | 1.54x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_3B` | 274 | 582 | 2.13x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_20B` | 776 | 2,078 | 2.68x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_300B` | 1,896 | 17,926 | 9.45x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_64KB` | 2,291 | 30,314 | 13.23x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_3B` | 375 | 551 | 1.47x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_40B` | 1,311 | 2,176 | 1.66x | 1 | 0 | 4.0 | 0.0 |
| `write/500_columns` | 554 | 1,169 | 2.11x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf` | 726 | 1,315 | 1.81x | 1 | 0 | 4.0 | 0.0 |
| `write/line_breaks` | 576 | 2,365 | 4.10x | 1 | 0 | 4.0 | 0.0 |
| `write/escaped_quotes` | 367 | 1,067 | 2.91x | 1 | 0 | 4.0 | 0.0 |
| `write/only_quotes` | 172 | 407 | 2.36x | 1 | 0 | 4.0 | 0.0 |
| `write/json` | 398 | 964 | 2.42x | 1 | 0 | 4.0 | 0.0 |
| `write/two_line_file` | 26 | 245 | 9.42x | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 767 | 1,503 | 1.96x | 0 | 0 | 0.0 | 0.0 |
| `write/one_column_3B_bufio` | 379 | 394 | 1.04x | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 287 | 395 | 1.38x | 21,003 | 1 | 168.1 | 0.2 |

</details>

<details>
<summary>All 62 cases: AMD EPYC 9V74 (GitHub amd64)</summary>

| Case | `encoding/csv` MB/s | go-zerocsv MB/s | Ratio | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|---:|---:|---:|
| `read/realistic` | 653 | 1,340 | 2.05x | 2,719 | 2 | 258.2 | 0.1 |
| `read/empty_fields` | 75 | 267 | 3.56x | 14 | 2 | 5.0 | 0.1 |
| `read/1B_fields` | 130 | 479 | 3.69x | 13,124 | 2 | 209.9 | 0.1 |
| `read/4B_fields` | 315 | 894 | 2.84x | 5,261 | 2 | 250.9 | 0.1 |
| `read/8B_fields` | 538 | 1,210 | 2.25x | 2,932 | 2 | 232.8 | 0.1 |
| `read/20B_fields` | 1,047 | 1,627 | 1.55x | 1,268 | 2 | 259.5 | 0.1 |
| `read/40B_fields` | 1,651 | 1,761 | 1.07x | 659 | 2 | 266.4 | 0.1 |
| `read/100B_fields` | 2,693 | 5,774 | 2.14x | 279 | 2 | 267.7 | 0.1 |
| `read/300B_fields` | 3,958 | 9,465 | 2.39x | 107 | 2 | 277.1 | 0.1 |
| `read/1KB_fields` | 4,229 | 12,088 | 2.86x | 49 | 4 | 327.5 | 24.1 |
| `read/10KB_fields` | 3,430 | 9,422 | 2.75x | 28 | 6 | 570.1 | 120.2 |
| `read/64KB_fields` | 3,626 | 8,687 | 2.40x | 35 | 10 | 3,874.9 | 1,016.9 |
| `read/1MB_fields` | 3,570 | 6,120 | 1.71x | 40 | 14 | 30,226.8 | 8,185.0 |
| `read/quoted_1B` | 252 | 322 | 1.28x | 6,570 | 2 | 107.5 | 0.1 |
| `read/quoted_3B` | 366 | 482 | 1.32x | 4,387 | 2 | 141.6 | 0.1 |
| `read/quoted_20B` | 1,109 | 1,358 | 1.23x | 1,210 | 2 | 228.9 | 0.1 |
| `read/quoted_300B` | 4,096 | 6,128 | 1.50x | 106 | 2 | 274.1 | 0.1 |
| `read/quoted_64KB` | 3,635 | 6,138 | 1.69x | 35 | 10 | 3,874.9 | 1,016.9 |
| `read/one_column_3B` | 110 | 295 | 2.68x | 65,544 | 2 | 209.0 | 0.1 |
| `read/one_column_40B` | 837 | 1,326 | 1.58x | 6,401 | 2 | 303.9 | 0.1 |
| `read/500_columns` | 412 | 880 | 2.13x | 123 | 2 | 275.4 | 0.1 |
| `read/crlf` | 537 | 1,229 | 2.29x | 2,900 | 2 | 230.3 | 0.1 |
| `read/line_breaks` | 615 | 1,622 | 2.64x | 1,709 | 2 | 243.0 | 0.1 |
| `read/escaped_quotes` | 598 | 819 | 1.37x | 1,160 | 2 | 219.3 | 0.1 |
| `read/only_quotes` | 212 | 319 | 1.51x | 1,237 | 2 | 138.2 | 0.1 |
| `read/json` | 418 | 772 | 1.84x | 2,663 | 2 | 211.5 | 0.1 |
| `read/two_line_file` | 12 | 61 | 5.13x | 11 | 2 | 4.3 | 0.1 |
| `read/lazy_quotes` | 544 | 1,036 | 1.91x | 3,296 | 3 | 261.3 | 0.1 |
| `read/bad_rows` | 155 | 326 | 2.11x | 27,608 | 2 | 759.0 | 0.1 |
| `read/blank_lines` | 102 | 200 | 1.96x | 32,780 | 2 | 106.8 | 0.1 |
| `read/ReadAll` | 460 | 543 | 1.18x | 5,029 | 24 | 785.5 | 696.6 |
| `read/typed_values` | 242 | 293 | 1.21x | 7,015 | 5 | 223.4 | 0.1 |
| `write/realistic` | 600 | 1,265 | 2.11x | 1 | 0 | 4.0 | 0.0 |
| `write/empty_fields` | 110 | 265 | 2.40x | 1 | 0 | 4.0 | 0.0 |
| `write/1B_fields` | 169 | 428 | 2.52x | 1 | 0 | 4.0 | 0.0 |
| `write/4B_fields` | 361 | 732 | 2.02x | 1 | 0 | 4.0 | 0.0 |
| `write/8B_fields` | 550 | 1,033 | 1.88x | 1 | 0 | 4.0 | 0.0 |
| `write/20B_fields` | 845 | 1,444 | 1.71x | 1 | 0 | 4.0 | 0.0 |
| `write/40B_fields` | 1,051 | 1,987 | 1.89x | 1 | 0 | 4.0 | 0.0 |
| `write/100B_fields` | 1,238 | 2,326 | 1.88x | 1 | 0 | 4.0 | 0.0 |
| `write/300B_fields` | 1,298 | 2,599 | 2.00x | 1 | 0 | 4.0 | 0.0 |
| `write/1KB_fields` | 1,380 | 2,770 | 2.01x | 1 | 0 | 4.0 | 0.0 |
| `write/10KB_fields` | 1,231 | 2,897 | 2.35x | 1 | 0 | 4.0 | 0.0 |
| `write/64KB_fields` | 1,454 | 2,910 | 2.00x | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1,458 | 2,917 | 2.00x | 1 | 0 | 4.0 | 0.1 |
| `write/quoted_1B` | 199 | 322 | 1.62x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_3B` | 208 | 466 | 2.24x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_20B` | 613 | 1,662 | 2.71x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_300B` | 1,549 | 14,118 | 9.11x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_64KB` | 1,931 | 24,423 | 12.65x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_3B` | 301 | 437 | 1.45x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_40B` | 1,032 | 1,717 | 1.66x | 1 | 0 | 4.0 | 0.0 |
| `write/500_columns` | 426 | 922 | 2.16x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf` | 554 | 1,045 | 1.89x | 1 | 0 | 4.0 | 0.0 |
| `write/line_breaks` | 473 | 1,891 | 4.00x | 1 | 0 | 4.0 | 0.0 |
| `write/escaped_quotes` | 307 | 863 | 2.81x | 1 | 0 | 4.0 | 0.0 |
| `write/only_quotes` | 141 | 325 | 2.31x | 1 | 0 | 4.0 | 0.0 |
| `write/json` | 322 | 761 | 2.36x | 1 | 0 | 4.0 | 0.0 |
| `write/two_line_file` | 17 | 193 | 11.15x | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 607 | 1,196 | 1.97x | 0 | 0 | 0.0 | 0.0 |
| `write/one_column_3B_bufio` | 297 | 328 | 1.11x | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 225 | 315 | 1.40x | 21,003 | 1 | 168.1 | 0.2 |

</details>

<details>
<summary>All 62 cases: Neoverse-N2 (GitHub arm64)</summary>

| Case | `encoding/csv` MB/s | go-zerocsv MB/s | Ratio | `encoding/csv` allocations | go-zerocsv allocations | `encoding/csv` KB | go-zerocsv KB |
|---|---:|---:|---:|---:|---:|---:|---:|
| `read/realistic` | 522 | 1,274 | 2.44x | 2,719 | 2 | 258.2 | 0.1 |
| `read/empty_fields` | 66 | 247 | 3.75x | 14 | 2 | 5.0 | 0.1 |
| `read/1B_fields` | 101 | 449 | 4.42x | 13,124 | 2 | 209.9 | 0.1 |
| `read/4B_fields` | 231 | 843 | 3.64x | 5,261 | 2 | 250.9 | 0.1 |
| `read/8B_fields` | 393 | 1,065 | 2.71x | 2,932 | 2 | 232.8 | 0.1 |
| `read/20B_fields` | 799 | 1,610 | 2.02x | 1,268 | 2 | 259.5 | 0.1 |
| `read/40B_fields` | 1,145 | 1,683 | 1.47x | 659 | 2 | 266.4 | 0.1 |
| `read/100B_fields` | 1,687 | 3,934 | 2.33x | 279 | 2 | 267.7 | 0.1 |
| `read/300B_fields` | 2,498 | 6,116 | 2.45x | 107 | 2 | 277.1 | 0.1 |
| `read/1KB_fields` | 2,561 | 6,610 | 2.58x | 49 | 4 | 327.5 | 24.1 |
| `read/10KB_fields` | 2,235 | 5,202 | 2.33x | 28 | 6 | 570.1 | 120.3 |
| `read/64KB_fields` | 2,558 | 5,417 | 2.12x | 35 | 10 | 3,874.9 | 1,016.8 |
| `read/1MB_fields` | 3,320 | 5,926 | 1.79x | 40 | 14 | 30,226.8 | 8,185.7 |
| `read/quoted_1B` | 193 | 269 | 1.39x | 6,570 | 2 | 107.5 | 0.1 |
| `read/quoted_3B` | 276 | 400 | 1.45x | 4,387 | 2 | 141.6 | 0.1 |
| `read/quoted_20B` | 839 | 1,162 | 1.39x | 1,210 | 2 | 228.9 | 0.1 |
| `read/quoted_300B` | 2,603 | 4,479 | 1.72x | 106 | 2 | 274.1 | 0.1 |
| `read/quoted_64KB` | 2,430 | 3,943 | 1.62x | 35 | 10 | 3,874.9 | 1,017.0 |
| `read/one_column_3B` | 77 | 243 | 3.14x | 65,544 | 2 | 209.0 | 0.1 |
| `read/one_column_40B` | 618 | 1,200 | 1.94x | 6,401 | 2 | 303.9 | 0.1 |
| `read/500_columns` | 336 | 890 | 2.65x | 123 | 2 | 275.4 | 0.1 |
| `read/crlf` | 395 | 1,084 | 2.74x | 2,900 | 2 | 230.3 | 0.1 |
| `read/line_breaks` | 463 | 1,453 | 3.14x | 1,709 | 2 | 243.0 | 0.1 |
| `read/escaped_quotes` | 423 | 704 | 1.66x | 1,160 | 2 | 219.3 | 0.1 |
| `read/only_quotes` | 140 | 290 | 2.07x | 1,237 | 2 | 138.2 | 0.1 |
| `read/json` | 294 | 698 | 2.38x | 2,663 | 2 | 211.5 | 0.1 |
| `read/two_line_file` | 9 | 47 | 5.33x | 11 | 2 | 4.3 | 0.1 |
| `read/lazy_quotes` | 447 | 907 | 2.03x | 3,296 | 3 | 261.3 | 0.1 |
| `read/bad_rows` | 107 | 284 | 2.66x | 27,608 | 2 | 759.0 | 0.1 |
| `read/blank_lines` | 81 | 180 | 2.21x | 32,780 | 2 | 106.8 | 0.1 |
| `read/ReadAll` | 349 | 494 | 1.42x | 5,029 | 24 | 785.5 | 696.6 |
| `read/typed_values` | 182 | 267 | 1.47x | 7,015 | 5 | 223.4 | 0.1 |
| `write/realistic` | 534 | 1,173 | 2.20x | 1 | 0 | 4.0 | 0.0 |
| `write/empty_fields` | 109 | 251 | 2.31x | 1 | 0 | 4.0 | 0.0 |
| `write/1B_fields` | 167 | 262 | 1.57x | 1 | 0 | 4.0 | 0.0 |
| `write/4B_fields` | 354 | 702 | 1.98x | 1 | 0 | 4.0 | 0.0 |
| `write/8B_fields` | 480 | 850 | 1.77x | 1 | 0 | 4.0 | 0.0 |
| `write/20B_fields` | 774 | 1,261 | 1.63x | 1 | 0 | 4.0 | 0.0 |
| `write/40B_fields` | 941 | 1,728 | 1.84x | 1 | 0 | 4.0 | 0.0 |
| `write/100B_fields` | 1,095 | 1,961 | 1.79x | 1 | 0 | 4.0 | 0.0 |
| `write/300B_fields` | 1,199 | 2,037 | 1.70x | 1 | 0 | 4.0 | 0.0 |
| `write/1KB_fields` | 1,244 | 2,195 | 1.77x | 1 | 0 | 4.0 | 0.0 |
| `write/10KB_fields` | 1,307 | 2,377 | 1.82x | 1 | 0 | 4.0 | 0.0 |
| `write/64KB_fields` | 1,332 | 2,385 | 1.79x | 1 | 0 | 4.0 | 0.0 |
| `write/1MB_fields` | 1,330 | 2,388 | 1.80x | 1 | 0 | 4.0 | 0.1 |
| `write/quoted_1B` | 184 | 257 | 1.39x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_3B` | 199 | 379 | 1.91x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_20B` | 503 | 1,347 | 2.67x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_300B` | 1,317 | 9,151 | 6.95x | 1 | 0 | 4.0 | 0.0 |
| `write/quoted_64KB` | 1,562 | 10,497 | 6.72x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_3B` | 282 | 443 | 1.57x | 1 | 0 | 4.0 | 0.0 |
| `write/one_column_40B` | 917 | 1,539 | 1.68x | 1 | 0 | 4.0 | 0.0 |
| `write/500_columns` | 416 | 897 | 2.16x | 1 | 0 | 4.0 | 0.0 |
| `write/crlf` | 481 | 870 | 1.81x | 1 | 0 | 4.0 | 0.0 |
| `write/line_breaks` | 367 | 1,540 | 4.19x | 1 | 0 | 4.0 | 0.0 |
| `write/escaped_quotes` | 247 | 590 | 2.39x | 1 | 0 | 4.0 | 0.0 |
| `write/only_quotes` | 117 | 177 | 1.51x | 1 | 0 | 4.0 | 0.0 |
| `write/json` | 236 | 475 | 2.02x | 1 | 0 | 4.0 | 0.0 |
| `write/two_line_file` | 12 | 193 | 16.06x | 1 | 0 | 4.0 | 0.0 |
| `write/realistic_bufio` | 540 | 1,100 | 2.04x | 0 | 0 | 0.0 | 0.0 |
| `write/one_column_3B_bufio` | 283 | 302 | 1.07x | 0 | 0 | 0.0 | 0.0 |
| `write/typed_values` | 180 | 266 | 1.47x | 21,003 | 1 | 168.1 | 0.2 |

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
