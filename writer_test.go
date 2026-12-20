package zerocsv

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"unsafe"
)

func TestColumnConstructors(t *testing.T) {
	if c := ColumnString("hi"); c.kind != ColumnKindString || c.Kind() != ColumnKindString || c.s != "hi" {
		t.Fatalf("ColumnString: %+v", c)
	}
	if c := ColumnBytes([]byte("hi")); c.kind != ColumnKindBytes || c.Kind() != ColumnKindBytes || c.s != "hi" {
		t.Fatalf("ColumnBytes: %+v", c)
	}
	if c := ColumnInt(-42); c.kind != ColumnKindInt || c.Kind() != ColumnKindInt || int64(c.n) != -42 {
		t.Fatalf("ColumnInt: %+v", c)
	}
	if c := ColumnUint(42); c.kind != ColumnKindUint || c.Kind() != ColumnKindUint || c.n != 42 {
		t.Fatalf("ColumnUint: %+v", c)
	}
	if c := ColumnFloat64(2.5); c.kind != ColumnKindFloat || c.Kind() != ColumnKindFloat || math.Float64frombits(c.n) != 2.5 {
		t.Fatalf("ColumnFloat64: %+v", c)
	}
	if c := ColumnFloat32(1.5); c.kind != ColumnKindFloat32 || c.Kind() != ColumnKindFloat32 || math.Float64frombits(c.n) != 1.5 {
		t.Fatalf("ColumnFloat32: %+v", c)
	}
	if c := ColumnBool(true); c.kind != ColumnKindBool || c.Kind() != ColumnKindBool || c.n != 1 {
		t.Fatalf("ColumnBool(true): %+v", c)
	}
	if c := ColumnBool(false); c.kind != ColumnKindBool || c.Kind() != ColumnKindBool || c.n != 0 {
		t.Fatalf("ColumnBool(false): %+v", c)
	}
	tv := testFieldValuer{"x"}
	if c := ColumnValuer(tv); c.kind != ColumnKindValuer || c.Kind() != ColumnKindValuer || c.valuer != tv {
		t.Fatalf("ColumnValuer: %+v", c)
	}
}

func TestColumnStructSize(t *testing.T) {
	if sz := unsafe.Sizeof(Column{}); sz != 48 {
		t.Fatalf("sizeof(Column) = %d bytes, want 48 bytes", sz)
	}
}

func TestColumnIntegerWidths(t *testing.T) {
	cases := []Column{
		ColumnInt8(-8), ColumnInt16(-16), ColumnInt32(-32), ColumnInt64(-64),
		ColumnUint8(8), ColumnUint16(16), ColumnUint32(32), ColumnUint64(64), ColumnUintptr(0xbad),
	}
	want := []string{"-8", "-16", "-32", "-64", "8", "16", "32", "64", "2989"}
	var buf bytes.Buffer
	w := NewWriter(&buf)
	for i, c := range cases {
		if err := w.Write(c); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	var lines []string
	for _, l := range bytes.Split(bytes.TrimRight(buf.Bytes(), "\n"), []byte("\n")) {
		lines = append(lines, string(l))
	}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d", len(lines), len(want))
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("line %d: got %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestWriteBasic(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.Write(ColumnString("a"), ColumnString("b"), ColumnString("c")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "a,b,c\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWriteEmptyRecord(t *testing.T) {
	for _, opts := range [][]Option{nil, {WithCRLF()}} {
		var buf bytes.Buffer
		w := NewWriter(&buf, opts...)
		if err := w.Write(); err != ErrEmptyRecord {
			t.Fatalf("%d options: Write() error = %v, want %v", len(opts), err, ErrEmptyRecord)
		}
		if err := w.Flush(); err != nil {
			t.Fatalf("%d options: Flush: %v", len(opts), err)
		}
		if got, want := buf.String(), ""; got != want {
			t.Fatalf("%d options: got %q, want %q", len(opts), got, want)
		}
	}
}

func TestWriteNumbers(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	cols := []Column{
		ColumnInt(-42),
		ColumnInt64(9223372036854775807),
		ColumnUint(42),
		ColumnUint64(18446744073709551615),
		ColumnFloat32(2.5),
		ColumnFloat64(3.14),
		ColumnFloat64(1e10),
		ColumnBool(true),
		ColumnBool(false),
	}
	if err := w.Write(cols...); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	want := "-42,9223372036854775807,42,18446744073709551615,2.5,3.14,10000000000,true,false\n"
	if got := buf.String(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriteBytes(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.Write(ColumnBytes([]byte("a,b")), ColumnBytes([]byte("plain"))); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "\"a,b\",plain\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWriteFloat32(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.Write(ColumnFloat32(0.1), ColumnFloat32(2.5), ColumnFloat32(1.0/3.0)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "0.1,2.5,0.33333334\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWithDelimiterInvalid(t *testing.T) {
	for _, c := range []byte{0, '"', '\r', '\n', 0x80, 0xff, 'é'} {
		w := NewWriter(io.Discard, WithDelimiter(c))
		if err := w.Error(); err != ErrInvalidDelim {
			t.Errorf("WithDelimiter(%q): got err %v, want %v", c, err, ErrInvalidDelim)
		}
	}
	for _, c := range []byte{',', '\t', ';', '|', ' '} {
		w := NewWriter(io.Discard, WithDelimiter(c))
		if err := w.Error(); err != nil {
			t.Errorf("WithDelimiter(%q): unexpected error %v", c, err)
		}
	}
}

func TestWriteAll(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	rows := [][]Column{
		{ColumnString("a"), ColumnInt(1)},
		{ColumnString("c"), ColumnFloat64(2.5)},
	}
	if err := w.WriteAll(rows); err != nil {
		t.Fatalf("WriteAll: %v", err)
	}
	if got, want := buf.String(), "a,1\nc,2.5\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWriteQuoting(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	rows := [][]Column{
		{ColumnString("simple"), ColumnString("field")},
		{ColumnString("comma,inside"), ColumnString("plain")},
		{ColumnString(`quote"inside`), ColumnString("plain")},
		{ColumnString("newline\ninside"), ColumnString("plain")},
		{ColumnString(`"both,edge"`), ColumnString("plain")},
		{ColumnString(""), ColumnString("empty")},
	}
	if err := w.WriteAll(rows); err != nil {
		t.Fatalf("WriteAll: %v", err)
	}
	want := "" +
		"simple,field\n" +
		`"comma,inside",plain` + "\n" +
		`"quote""inside",plain` + "\n" +
		"\"newline\ninside\",plain\n" +
		`"""both,edge""",plain` + "\n" +
		",empty\n"
	if got := buf.String(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriteValuerQuotes(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.Write(ColumnValuer(testFieldValuer{"a,b"}), ColumnValuer(testFieldValuer{"plain"}), ColumnValuer(nil)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "\"a,b\",plain,\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFieldNeedsQuotes(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"plain", false},
		{"with,comma", true},
		{`with"quote`, true},
		{"with\nnewline", true},
		{"with\rreturn", true},
		{"", false},
		{" leading", true},
		{"trailing ", false},
		{"\tleading", true},
	}
	for _, c := range cases {
		if got := fieldNeedsQuotes(c.in, ','); got != c.want {
			t.Errorf("fieldNeedsQuotes(%q): got %v, want %v", c.in, got, c.want)
		}
	}
}

// TestWriteQuotingPositions checks fields of every length up to 40 with a
// special byte at every position.
func TestWriteQuotingPositions(t *testing.T) {
	for _, comma := range []byte{',', 'k', ' ', '\\', '\t', 0x7f, 1} {
		var out bytes.Buffer
		w := NewWriter(&out, WithDelimiter(comma))
		for length := 0; length <= 40; length++ {
			for pos := 0; pos <= length; pos++ {
				for _, c := range []byte{comma, '"', '\r', '\n', ' ', '\t', '\\', '.', 0, 0x7f, 0x80, 0xc2, 0xff, comma ^ 0x80, comma + 1, comma - 1} {
					field := []byte(strings.Repeat("a", length))
					if pos < length {
						field[pos] = c
					}
					want := length > 0 && (bytes.IndexByte(field, comma) >= 0 ||
						bytes.ContainsAny(field, "\"\r\n") || field[0] == ' ' || field[0] == '\t')
					if got := fieldNeedsQuotes(string(field), comma); got != want {
						t.Fatalf("fieldNeedsQuotes(%q, %q) = %v, want %v", field, comma, got, want)
					}
					text := string(field)
					if want {
						text = `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
					}
					out.Reset()
					if err := w.Write(ColumnBytes(field)); err != nil {
						t.Fatal(err)
					}
					if err := w.Flush(); err != nil {
						t.Fatal(err)
					}
					if got := out.String(); got != text+"\n" {
						t.Fatalf("delimiter %q: field %q was written as %q, want %q", comma, field, got, text)
					}
				}
			}
		}
	}
}

func TestWriteCustomComma(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, WithDelimiter('\t'))
	if err := w.Write(ColumnString("a"), ColumnInt(1), ColumnString("b,c")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	// tab is the delimiter, so a comma inside a field no longer forces quotes
	if got, want := buf.String(), "a\t1\tb,c\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWriteCRLF(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, WithCRLF())
	if err := w.Write(ColumnString("a"), ColumnString("b")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "a,b\r\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWriteCRLFLineBreaks(t *testing.T) {
	tests := []struct {
		field string
		crlf  bool
		want  string
	}{
		{"abc\ndef", true, "\"abc\r\ndef\"\r\n"},
		{"abc\rdef", true, "\"abcdef\"\r\n"},
		{"abc\r\ndef", true, "\"abc\r\ndef\"\r\n"},
		{"abc\rdef", false, "\"abc\rdef\"\n"},
	}
	for _, tt := range tests {
		var opts []Option
		if tt.crlf {
			opts = append(opts, WithCRLF())
		}
		for _, col := range []Column{ColumnString(tt.field), ColumnBytes([]byte(tt.field)), ColumnValuer(testFieldValuer{tt.field})} {
			var buf bytes.Buffer
			w := NewWriter(&buf, opts...)
			if err := w.Write(col); err != nil {
				t.Fatalf("Write(%q): %v", tt.field, err)
			}
			if err := w.Flush(); err != nil {
				t.Fatalf("Flush: %v", err)
			}
			if got := buf.String(); got != tt.want {
				t.Errorf("CRLF %v, column kind %d, field %q: got %q, want %q", tt.crlf, col.Kind(), tt.field, got, tt.want)
			}
		}
	}
}

func TestWriteCRLFLargeField(t *testing.T) {
	field := strings.Repeat(strings.Repeat("x", 99)+"\n", 1000)
	var want bytes.Buffer
	std := csv.NewWriter(&want)
	std.UseCRLF = true
	if err := std.Write([]string{"a", field, "b"}); err != nil {
		t.Fatal(err)
	}
	std.Flush()
	for _, out := range []func(*bytes.Buffer) io.Writer{
		func(b *bytes.Buffer) io.Writer { return b },
		func(b *bytes.Buffer) io.Writer { return iotest.TruncateWriter(b, 1<<30) },
	} {
		var got bytes.Buffer
		w := NewWriter(out(&got), WithCRLF())
		if err := w.Write(ColumnString("a"), ColumnString(field), ColumnString("b")); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		if got.String() != want.String() {
			t.Fatalf("output differs from encoding/csv with UseCRLF: %d bytes, want %d", got.Len(), want.Len())
		}
	}
}

func TestWriteCRLFSizeLimit(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, WithCRLF(), WithMaxBufferSize(7))
	if err := w.Write(ColumnString("a\nb")); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Write error = %v, want ErrRecordTooLarge", err)
	}
	if err := w.Flush(); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Flush error = %v, want ErrRecordTooLarge", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("wrote %q, want nothing", buf.String())
	}
	buf.Reset()
	w = NewWriter(&buf, WithCRLF(), WithMaxBufferSize(8))
	if err := w.Write(ColumnString("a\nb")); err != nil {
		t.Fatalf("Write with a limit of 8: %v", err)
	}
	if err := w.Flush(); err != nil || buf.String() != "\"a\r\nb\"\r\n" {
		t.Fatalf("got %q, %v; want \"a\r\nb\"\r\n", buf.String(), err)
	}
}

func TestWriteCombinedOptions(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, WithDelimiter(';'), WithCRLF())
	if err := w.Write(ColumnString("a"), ColumnString("b;c")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "a;\"b;c\"\r\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

type testFieldValuer struct {
	text string
}

func (v testFieldValuer) AppendCSV(dst []byte) ([]byte, error) {
	return append(dst, v.text...), nil
}

func TestWriteFieldValuer(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.Write(ColumnValuer(testFieldValuer{"custom,val"}), ColumnValuer(nil)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "\"custom,val\",\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

type failWriter struct{ n int }

func (f *failWriter) Write(p []byte) (int, error) {
	if f.n == 0 {
		return 0, errors.New("boom")
	}
	f.n--
	return len(p), nil
}

func TestErrorSticky(t *testing.T) {
	w := NewWriter(&failWriter{})
	// small writes are buffered, so the underlying error surfaces on Flush
	if err := w.Write(ColumnString("a"), ColumnString("b")); err != nil {
		t.Fatalf("unexpected error before flush: %v", err)
	}
	if err := w.Flush(); err == nil {
		t.Fatal("expected error on flush")
	}
	if err := w.Write(ColumnString("c"), ColumnString("d")); err == nil {
		t.Fatal("expected sticky error")
	}
	if err := w.Flush(); err == nil {
		t.Fatal("expected sticky error on flush")
	}
	if err := w.Error(); err == nil {
		t.Fatal("expected Error() to return sticky error")
	}
}

func TestErrorDuringWrite(t *testing.T) {
	// write enough to overflow the bufio buffer so the error surfaces on Write
	big := make([]byte, 8192)
	for i := range big {
		big[i] = 'x'
	}
	w := NewWriter(&failWriter{})
	if err := w.Write(ColumnBytes(big)); err == nil {
		t.Fatal("expected error from oversized write")
	}
	if err := w.Error(); err == nil {
		t.Fatal("expected Error() to be set")
	}
}

func TestRoundTripAgainstEncodingCSV(t *testing.T) {
	records := [][]string{
		{"a", "b", "c"},
		{"x,y", "z"},
		{`q"r`, "s"},
		{"multi\nline", "t"},
		{"", ""},
		{" tab", "trailing "},
	}
	var ours, std bytes.Buffer
	wo := NewWriter(&ours, WithFieldsPerRecord(-1))
	ws := csv.NewWriter(&std)
	for _, r := range records {
		cols := make([]Column, len(r))
		for i, f := range r {
			cols[i] = ColumnString(f)
		}
		if err := wo.Write(cols...); err != nil {
			t.Fatalf("ours: %v", err)
		}
		if err := ws.Write(r); err != nil {
			t.Fatalf("std: %v", err)
		}
	}
	if err := wo.Flush(); err != nil {
		t.Fatalf("ours flush: %v", err)
	}
	ws.Flush()
	if ours.String() != std.String() {
		t.Fatalf("mismatch:\nours=%q\nstd =%q", ours.String(), std.String())
	}
}

func TestWriteWithBufioUnderlying(t *testing.T) {
	var buf bytes.Buffer
	outer := bufio.NewWriter(&buf)
	w := NewWriter(outer)
	if err := w.WriteAll([][]Column{
		{ColumnString("a"), ColumnString("b,c")},
		{ColumnInt(1), ColumnBool(true)},
	}); err != nil {
		t.Fatalf("WriteAll: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "a,\"b,c\"\n1,true\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWriteSharedBufioOrder(t *testing.T) {
	var buf bytes.Buffer
	shared := bufio.NewWriter(&buf)
	w := NewWriter(shared)
	if err := w.Write(ColumnString("a"), ColumnInt(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := shared.WriteString("# note\n"); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(ColumnString("b"), ColumnInt(2)); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if got, want := buf.String(), "a,1\n# note\nb,2\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestWriteSharedBufioLengths writes records of many lengths through a shared
// *bufio.Writer, which holds some of them in its free space and some in the
// Writer's own buffer.
func TestWriteSharedBufioLengths(t *testing.T) {
	lengths := []int{1, 3, 70, 4000, 2, 5000, 10000, 1, 63, 64, 65, 4096, 8}
	var rows [][]Column
	for i := 0; i < 40; i++ {
		for _, n := range lengths {
			rows = append(rows, []Column{ColumnString(strings.Repeat("x", n)), ColumnInt(i), ColumnString("a\"b")})
		}
	}
	var want, got bytes.Buffer
	if err := NewWriter(&want).WriteAll(rows); err != nil {
		t.Fatal(err)
	}
	bw := bufio.NewWriterSize(&got, 4096)
	if err := NewWriter(bw).WriteAll(rows); err != nil {
		t.Fatal(err)
	}
	if got.String() != want.String() {
		t.Fatalf("output through a shared *bufio.Writer differs: %d bytes, want %d", got.Len(), want.Len())
	}
}

func TestWriteZeroAllocs(t *testing.T) {
	stringCols := []Column{ColumnString("alpha"), ColumnString("beta"), ColumnString("gamma")}
	mixedCols := []Column{ColumnString("alpha"), ColumnInt(42), ColumnFloat64(3.14), ColumnBool(true)}
	bytesCols := []Column{ColumnString("ts"), ColumnBytes([]byte("2026-08-17T12:34:56Z"))}
	valuerCols := []Column{ColumnString("val"), ColumnValuer(testFieldValuer{"custom"})}

	tests := []struct {
		name string
		cols []Column
		opts []Option
	}{
		{"strings", stringCols, nil},
		{"mixed", mixedCols, nil},
		{"bytes", bytesCols, nil},
		{"valuer", valuerCols, nil},
		{"fields per record", stringCols, []Option{WithFieldsPerRecord(3)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWriter(io.Discard, tc.opts...)
			if got := testing.AllocsPerRun(1000, func() {
				if err := w.Write(tc.cols...); err != nil {
					t.Fatalf("Write: %v", err)
				}
			}); got != 0 {
				t.Fatalf("Write allocated %v times per run, want 0", got)
			}
		})
	}
}

func TestWriteZeroAllocsBufioUnderlying(t *testing.T) {
	cols := []Column{ColumnString("alpha"), ColumnInt(42), ColumnFloat64(3.14), ColumnBool(true)}
	outer := bufio.NewWriter(io.Discard)
	w := NewWriter(outer)
	if got := testing.AllocsPerRun(1000, func() {
		if err := w.Write(cols...); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}); got != 0 {
		t.Fatalf("Write allocated %v times per run, want 0", got)
	}
}

// TestNewWriterAllocs checks that a Writer created without options and used
// only in one function does not allocate: its buffer comes from a pool, and
// Flush returns it.
func TestNewWriterAllocs(t *testing.T) {
	if got := testing.AllocsPerRun(1000, func() {
		w := NewWriter(io.Discard)
		if err := w.Write(ColumnString("id"), ColumnInt(1)); err != nil {
			t.Fatalf("Write: %v", err)
		}
		if err := w.Flush(); err != nil {
			t.Fatalf("Flush: %v", err)
		}
	}); got != 0 {
		t.Fatalf("NewWriter, Write and Flush allocated %v times per run, want 0", got)
	}
}

func TestFirstWriteZeroAllocs(t *testing.T) {
	cols := []Column{ColumnString("text"), ColumnString(`a "quoted", text`), ColumnInt(42), ColumnFloat64(3.14),
		ColumnBytes([]byte("raw-bytes")), ColumnBool(true)}
	for _, delim := range []byte{',', '4'} {
		w := NewWriter(io.Discard, WithDelimiter(delim))

		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		if err := w.Write(cols...); err != nil {
			t.Fatalf("Write: %v", err)
		}
		runtime.ReadMemStats(&m1)
		if got := m1.Mallocs - m0.Mallocs; got != 0 {
			t.Errorf("delimiter %q: first Write allocated %d times, want 0", delim, got)
		}
	}
}

// FuzzWriterConformance verifies that writing arbitrary string fields produces
// byte-identical output to encoding/csv, with and without CRLF, including
// buffers smaller than a field.
func FuzzWriterConformance(f *testing.F) {
	f.Add("", "", "", false, uint8(255))
	f.Add("a,b", `"q"`, "multi\nline", false, uint8(255))
	f.Add(" leading", "trailing ", `\.`, false, uint8(255))
	f.Add("tab\tvalue", "üñïçø∂é", "日本語", false, uint8(255))
	f.Add("a\r\nb", "c\rd", "\"e\nf\"", true, uint8(3))

	f.Fuzz(func(t *testing.T, a, b, c string, crlf bool, bufSize uint8) {
		rec := []string{a, b, c}
		cols := []Column{ColumnString(a), ColumnString(b), ColumnString(c)}

		var ours, std bytes.Buffer
		opts := []Option{WithBufferSize(1 + int(bufSize))}
		if crlf {
			opts = append(opts, WithCRLF())
		}
		wo := NewWriter(&ours, opts...)
		ws := csv.NewWriter(&std)
		ws.UseCRLF = crlf

		if err := wo.Write(cols...); err != nil {
			t.Fatalf("zerocsv Write: %v", err)
		}
		if err := ws.Write(rec); err != nil {
			t.Fatalf("stdlib Write: %v", err)
		}
		if err := wo.Flush(); err != nil {
			t.Fatalf("zerocsv Flush: %v", err)
		}
		ws.Flush()

		if ours.String() != std.String() {
			t.Fatalf("record %q:\n  zerocsv=%q\n  stdlib =%q", rec, ours.String(), std.String())
		}
	})
}

// TestWriteFieldsPerRecord checks the field count in every mode. A
// mismatched record is still written, and no case reports an error through
// Error.
func TestWriteFieldsPerRecord(t *testing.T) {
	type write struct {
		fields []string // nil writes an empty record
		err    error
	}
	tests := []struct {
		name   string
		opts   []Option
		writes []write
		want   string
	}{
		{"exact", []Option{WithFieldsPerRecord(2)},
			[]write{{[]string{"a", "b"}, nil}, {[]string{"c", "d"}, nil}}, "a,b\nc,d\n"},
		{"mismatch continues", []Option{WithFieldsPerRecord(3)},
			[]write{{[]string{"a", "b"}, ErrFieldCount}, {[]string{"x", "y", "z"}, nil}}, "a,b\nx,y,z\n"},
		{"auto by default", nil,
			[]write{{[]string{"a", "b", "c"}, nil}, {[]string{"1", "2"}, ErrFieldCount}}, "a,b,c\n1,2\n"},
		{"auto with 0", []Option{WithFieldsPerRecord(0)},
			[]write{{[]string{"a", "b", "c"}, nil}, {[]string{"1", "2"}, ErrFieldCount}}, "a,b,c\n1,2\n"},
		{"disabled", []Option{WithFieldsPerRecord(-1)},
			[]write{{[]string{"a", "b", "c"}, nil}, {[]string{"1"}, nil}, {[]string{"x", "y"}, nil}}, "a,b,c\n1\nx,y\n"},
		{"empty record does not set the count", []Option{WithFieldsPerRecord(2)},
			[]write{{nil, ErrEmptyRecord}, {[]string{"a", "b"}, nil}, {[]string{"x"}, ErrFieldCount}}, "a,b\nx\n"},
		{"with CRLF and a delimiter", []Option{WithFieldsPerRecord(2), WithCRLF(), WithDelimiter(';')},
			[]write{{[]string{"a", "b"}, nil}, {[]string{"c", "d;e", "f"}, ErrFieldCount}}, "a;b\r\nc;\"d;e\";f\r\n"},
	}
	for _, tt := range tests {
		var buf bytes.Buffer
		w := NewWriter(&buf, tt.opts...)
		for i, wr := range tt.writes {
			var cols []Column
			for _, f := range wr.fields {
				cols = append(cols, ColumnString(f))
			}
			if err := w.Write(cols...); !errors.Is(err, wr.err) || (wr.err == nil && err != nil) {
				t.Fatalf("%s: Write(%d) error = %v, want %v", tt.name, i, err, wr.err)
			}
			if err := w.Error(); err != nil {
				t.Fatalf("%s: Error() = %v after Write(%d), want nil", tt.name, err, i)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatalf("%s: Flush: %v", tt.name, err)
		}
		if got := buf.String(); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestWriteAllFieldsPerRecord(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, WithFieldsPerRecord(2))
	rows := [][]Column{
		{ColumnString("a"), ColumnString("b")},
		{ColumnString("c")},
		{ColumnString("d"), ColumnString("e")},
	}
	// WriteAll stops at the first error: the third row is never written.
	if err := w.WriteAll(rows); !errors.Is(err, ErrFieldCount) {
		t.Fatalf("WriteAll error = %v, want ErrFieldCount", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got, want := buf.String(), "a,b\nc\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWriterFieldsPerRecordAccessor(t *testing.T) {
	tests := []struct {
		opts          []Option
		before, after int
	}{
		{nil, 0, 2}, // learned from the first record
		{[]Option{WithFieldsPerRecord(5)}, 5, 5},
		{[]Option{WithFieldsPerRecord(-1)}, -1, -1},
	}
	for _, tt := range tests {
		w := NewWriter(io.Discard, tt.opts...)
		before := w.FieldsPerRecord()
		_ = w.Write(ColumnString("a"), ColumnString("b"))
		if after := w.FieldsPerRecord(); before != tt.before || after != tt.after {
			t.Errorf("%v: FieldsPerRecord() = %d before and %d after the write, want %d and %d", tt.opts, before, after, tt.before, tt.after)
		}
	}
}

// FuzzWriterFieldCount verifies that with the default auto-detect field
// count, every record is fully written (the output is the exact concatenation
// of all records) and ErrFieldCount is returned precisely for records whose
// width differs from the first record's.
func FuzzWriterFieldCount(f *testing.F) {
	f.Add(2, 2, 2, 2)
	f.Add(1, 2, 3, 4)
	f.Add(5, 1, 5, 5)
	f.Add(3, 3, 2, 1)
	f.Fuzz(func(t *testing.T, w0, w1, w2, w3 int) {
		widths := []int{w0, w1, w2, w3}
		for i := range widths {
			// uint cast keeps the modulo non-negative for negative inputs.
			widths[i] = 1 + int(uint(widths[i])%5) // width in [1,5]
		}

		var buf bytes.Buffer
		w := NewWriter(&buf)
		var want string
		for i, n := range widths {
			cols := make([]Column, n)
			for j := range cols {
				cols[j] = ColumnString(strconv.Itoa(j))
			}
			err := w.Write(cols...)
			var wantErr error
			if i > 0 && n != widths[0] {
				wantErr = ErrFieldCount
			}
			if !errors.Is(err, wantErr) {
				t.Fatalf("record %d: error = %v, want %v (widths=%v)", i, err, wantErr, widths)
			}
			for j := 0; j < n; j++ {
				if j > 0 {
					want += ","
				}
				want += strconv.Itoa(j)
			}
			want += "\n"
		}
		if err := w.Flush(); err != nil {
			t.Fatalf("Flush: %v", err)
		}
		if buf.String() != want {
			t.Fatalf("output mismatch: got %q, want %q", buf.String(), want)
		}
	})
}

// writeSizes records the size of every call to Write.
type writeSizes []int

func (s *writeSizes) Write(p []byte) (int, error) {
	*s = append(*s, len(p))
	return len(p), nil
}

func TestWriterWithBufferSize(t *testing.T) {
	cases := []struct {
		name string
		opts []Option
		want int // size of the first write to the output
	}{
		{"default", nil, DefaultBufferSize},
		{"custom", []Option{WithBufferSize(64 << 10)}, 64 << 10},
		{"non-positive", []Option{WithBufferSize(-1)}, DefaultBufferSize},
		{"custom above the limit", []Option{WithBufferSize(64 << 10), WithMaxBufferSize(16 << 10)}, 16 << 10},
		{"default above the limit", []Option{WithMaxBufferSize(1024)}, 1024},
	}
	for _, c := range cases {
		// A smaller *bufio.Writer is not used as the buffer.
		for _, small := range []bool{false, true} {
			var sizes writeSizes
			var out io.Writer = &sizes
			if small {
				out = bufio.NewWriterSize(&sizes, 16)
			}
			w := NewWriter(out, c.opts...)
			for n := 0; n < c.want; n += 2 {
				if len(sizes) != 0 {
					t.Fatalf("%s: output after %d bytes, want %d", c.name, n, c.want)
				}
				if err := w.Write(ColumnString("a")); err != nil {
					t.Fatal(err)
				}
			}
			if len(sizes) != 1 || sizes[0] != c.want {
				t.Errorf("%s: got writes of %v bytes, want one of %d", c.name, sizes, c.want)
			}
		}
	}

	// A *bufio.Writer that is large enough holds the records itself.
	bw := bufio.NewWriterSize(io.Discard, 64<<10)
	w := NewWriter(bw, WithBufferSize(64<<10))
	if err := w.Write(ColumnString("a")); err != nil {
		t.Fatal(err)
	}
	if got := bw.Buffered(); got != 2 {
		t.Errorf("the caller's buffer holds %d bytes, want 2", got)
	}
}

// shortWriter accepts one byte less than it is given, without an error.
type shortWriter struct{ calls int }

func (s *shortWriter) Write(p []byte) (int, error) {
	s.calls++
	return len(p) - 1, nil
}

func TestWriteShortWrite(t *testing.T) {
	var out shortWriter
	w := NewWriter(&out)
	if err := w.Write(ColumnString("a")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := w.Flush(); err != io.ErrShortWrite {
			t.Errorf("Flush() = %v, want %v", err, io.ErrShortWrite)
		}
	}
	if err := w.Write(ColumnString("a")); err != io.ErrShortWrite {
		t.Errorf("Write() = %v, want %v", err, io.ErrShortWrite)
	}
	if out.calls != 1 {
		t.Errorf("wrote %d times, want 1: output must not be repeated after an error", out.calls)
	}
}

func TestWriterMaxBufferSizeEnforcement(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, WithMaxBufferSize(50))

	// This record fits into 50 bytes.
	cols1 := []Column{ColumnString(strings.Repeat("a", 38)), ColumnString("b")}
	if err := w.Write(cols1...); err != nil {
		t.Fatalf("Write(cols1): %v", err)
	}

	// This record does not fit into 50 bytes.
	cols2 := []Column{ColumnString(strings.Repeat("x", 58)), ColumnString("y")}
	if err := w.Write(cols2...); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Write(cols2) error = %v, want ErrRecordTooLarge", err)
	}

	// Every later call returns the error.
	if err := w.Error(); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Error() = %v, want ErrRecordTooLarge", err)
	}
	if err := w.Flush(); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Flush() = %v, want ErrRecordTooLarge", err)
	}
	if err := w.Write(cols1...); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Write after error = %v, want ErrRecordTooLarge", err)
	}

	// The output contains only the first record.
	if got, want := buf.String(), strings.Repeat("a", 38)+",b\n"; got != want {
		t.Fatalf("buffered content mismatch: got %q, want %q", got, want)
	}
}

// typedColumns returns columns of every numeric and bool kind, with the text
// that encoding/csv should be given for each.
func typedColumns(rng *rand.Rand) ([]Column, []string) {
	i := int64(rng.Uint64()) >> uint(rng.Intn(64))
	u := rng.Uint64() >> uint(rng.Intn(64))
	f := math.Float64frombits(rng.Uint64()) // includes tiny and huge values
	switch rng.Intn(10) {
	case 0:
		f = math.NaN()
	case 1:
		f = math.Inf(1)
	case 2:
		f = math.Inf(-1)
	}
	f32 := float32(rng.NormFloat64())
	return []Column{
			ColumnInt64(i), ColumnUint64(u), ColumnFloat64(f), ColumnFloat32(f32), ColumnBool(true), ColumnBool(false),
		}, []string{
			strconv.FormatInt(i, 10), strconv.FormatUint(u, 10),
			strconv.FormatFloat(f, 'f', -1, 64), strconv.FormatFloat(float64(f32), 'f', -1, 32),
			"true", "false",
		}
}

func TestWriteTypedColumnsParity(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for d := 0; d < 256; d++ {
		delim := byte(d)
		if !validDelim(delim) {
			continue
		}
		for n := 0; n < 100; n++ {
			cols, text := typedColumns(rng)
			crlf := n%2 == 1
			opts := []Option{WithDelimiter(delim)}
			if crlf {
				opts = append(opts, WithCRLF())
			}

			var got, want bytes.Buffer
			w := NewWriter(&got, append(opts, WithMaxBufferSize(1<<20))...)
			if err := w.Write(cols...); err != nil {
				t.Fatalf("delimiter %q: Write() = %v", delim, err)
			}
			if err := w.Flush(); err != nil {
				t.Fatalf("delimiter %q: Flush() = %v", delim, err)
			}
			std := csv.NewWriter(&want)
			std.Comma = rune(delim)
			std.UseCRLF = crlf
			if err := std.Write(text); err != nil {
				t.Fatal(err)
			}
			std.Flush()
			if got.String() != want.String() {
				t.Fatalf("delimiter %q: got %q, want %q", delim, got.String(), want.String())
			}

			// The limit applies to the exact size of the record.
			size := got.Len()
			if err := NewWriter(io.Discard, append(opts, WithMaxBufferSize(size))...).Write(cols...); err != nil {
				t.Fatalf("delimiter %q, limit %d: Write() = %v for %q", delim, size, err, got.String())
			}
			if err := NewWriter(io.Discard, append(opts, WithMaxBufferSize(size-1))...).Write(cols...); err != ErrRecordTooLarge {
				t.Fatalf("delimiter %q, limit %d: Write() = %v, want %v for %q", delim, size-1, err, ErrRecordTooLarge, got.String())
			}
		}
	}
}

// TestWriteManyRecordsParity compares records of random size, which fill and
// grow the buffer at different positions, with encoding/csv.
func TestWriteManyRecordsParity(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789 ,\"\n\r\\.\u00a0\u00e9"
	for round := 0; round < 60; round++ {
		var got, want bytes.Buffer
		var out io.Writer = &got
		buffered := bufio.NewWriterSize(&got, 512)
		if round%2 == 1 {
			out = buffered
		}
		opts := []Option{WithBufferSize(1 + rng.Intn(3000)/(1+round%7)), WithFieldsPerRecord(-1)}
		if round%3 == 2 {
			opts = append(opts, WithCRLF())
		}
		w := NewWriter(out, opts...)
		std := csv.NewWriter(&want)
		std.UseCRLF = round%3 == 2
		for n := 0; n < 300; n++ {
			fields := make([]string, 1+rng.Intn(12))
			cols := make([]Column, len(fields))
			for i := range fields {
				size := rng.Intn(10)
				if rng.Intn(40) == 0 {
					size = rng.Intn(2000)
				}
				start := rng.Intn(len(alphabet))
				text := strings.Repeat(alphabet, size/len(alphabet)+2)[start : start+size]
				fields[i], cols[i] = text, ColumnString(text)
			}
			if err := w.Write(cols...); err != nil {
				t.Fatal(err)
			}
			if err := std.Write(fields); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		if err := buffered.Flush(); err != nil { // w does not flush a buffer smaller than its own
			t.Fatal(err)
		}
		std.Flush()
		if !bytes.Equal(got.Bytes(), want.Bytes()) {
			t.Fatalf("round %d: the output differs from encoding/csv", round)
		}
	}
}

func TestWriteTypedColumnsSizeLimit(t *testing.T) {
	const want = "\"-5\"-7\n" // 7 bytes
	for _, limit := range []int{6, 7} {
		var buf bytes.Buffer
		w := NewWriter(&buf, WithDelimiter('-'), WithMaxBufferSize(limit))
		err := w.Write(ColumnInt(-5), ColumnInt(7))
		_ = w.Flush()
		if limit < len(want) {
			if err != ErrRecordTooLarge || buf.Len() != 0 {
				t.Errorf("limit %d: got %q, %v, want no output and %v", limit, buf.String(), err, ErrRecordTooLarge)
			}
		} else if err != nil || buf.String() != want {
			t.Errorf("limit %d: got %q, %v, want %q", limit, buf.String(), err, want)
		}
	}
}

// valuerFunc adapts a function to FieldValuer.
type valuerFunc func(dst []byte) ([]byte, error)

func (f valuerFunc) AppendCSV(dst []byte) ([]byte, error) { return f(dst) }

func TestWriteFailedValuerWritesNothing(t *testing.T) {
	errValuer := errors.New("valuer failed")
	ok := valuerFunc(func(dst []byte) ([]byte, error) { return append(dst, "ok"...), nil })
	fail := valuerFunc(func(dst []byte) ([]byte, error) { return append(dst, "partial"...), errValuer })

	// A first field longer than the buffer does not change the result.
	for _, first := range []string{"half", strings.Repeat("x", 10000)} {
		for _, shared := range []bool{false, true} {
			for _, mode := range []struct {
				opts []Option
				want string
			}{{nil, "ok,1\n"}, {[]Option{WithMaxBufferSize(1 << 20)}, "ok,1\n"}, {[]Option{WithCRLF()}, "ok,1\r\n"}} {
				opts := mode.opts
				var buf bytes.Buffer
				var out io.Writer = &buf
				bw := bufio.NewWriter(&buf)
				if shared {
					out = bw
				}
				w := NewWriter(out, opts...)
				if err := w.Write(ColumnString("ok"), ColumnInt(1)); err != nil {
					t.Fatal(err)
				}
				if err := w.Write(ColumnString(first), ColumnValuer(ok), ColumnValuer(fail)); err != errValuer {
					t.Errorf("%d bytes, shared %v, %d options: Write() = %v, want %v", len(first), shared, len(opts), err, errValuer)
				}
				if err := w.Flush(); err != errValuer {
					t.Errorf("%d bytes, shared %v, %d options: Flush() = %v, want %v", len(first), shared, len(opts), err, errValuer)
				}
				if err := bw.Flush(); err != nil {
					t.Fatal(err)
				}
				if got, want := buf.String(), mode.want; got != want {
					t.Errorf("%d bytes, shared %v, %d options: got %.40q, want %q", len(first), shared, len(opts), got, want)
				}
			}
		}
	}
}

func TestWriteValuerOwnSlice(t *testing.T) {
	own := []byte("original")
	cached := valuerFunc(func([]byte) ([]byte, error) { return own, nil })
	appended := valuerFunc(func(dst []byte) ([]byte, error) {
		if len(dst) != 0 {
			t.Errorf("AppendCSV got dst of length %d, want 0", len(dst))
		}
		return append(dst, "a,b"...), nil
	})

	var buf bytes.Buffer
	w := NewWriter(&buf)
	want := ""
	for i := 0; i < 3; i++ {
		if err := w.Write(ColumnValuer(cached), ColumnInt(12345), ColumnValuer(nil), ColumnValuer(appended)); err != nil {
			t.Fatal(err)
		}
		want += "original,12345,,\"a,b\"\n"
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if string(own) != "original" {
		t.Errorf("the valuer's slice was changed to %q", own)
	}
}

func TestWriteValuerCalledOnce(t *testing.T) {
	for _, opts := range [][]Option{nil, {WithMaxBufferSize(4096)}} {
		calls := 0
		v := valuerFunc(func(dst []byte) ([]byte, error) { calls++; return append(dst, 'x'), nil })
		if err := NewWriter(io.Discard, opts...).Write(ColumnValuer(v)); err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Errorf("%d options: AppendCSV called %d times, want 1", len(opts), calls)
		}
	}
}

func TestWriteQuotedAndCustomZeroAllocs(t *testing.T) {
	long := strings.Repeat("v", 200)
	v := valuerFunc(func(dst []byte) ([]byte, error) { return append(dst, long...), nil })
	trimmed := valuerFunc(func(dst []byte) ([]byte, error) {
		return bytes.TrimRight(strconv.AppendFloat(dst, 1.5, 'f', 20, 64), "0"), nil
	})
	rows := map[string][]Column{
		"typed":  {ColumnInt(-512), ColumnUint(111), ColumnFloat64(-3.14), ColumnFloat32(1.5), ColumnBool(true)},
		"custom": {ColumnValuer(v), ColumnInt(-5), ColumnValuer(v)},
		// Uses more memory than its final text needs.
		"trimmed custom": {ColumnValuer(trimmed), ColumnInt(1), ColumnValuer(trimmed)},
	}
	for name, row := range rows {
		for _, delim := range []byte{',', '-', '.', '1', 'e'} {
			for _, limit := range []int{0, 4096} {
				w := NewWriter(io.Discard, WithDelimiter(delim), WithMaxBufferSize(limit))
				if err := w.Write(row...); err != nil { // warm up the buffers
					t.Fatal(err)
				}
				allocs := testing.AllocsPerRun(1000, func() {
					if err := w.Write(row...); err != nil {
						t.Fatal(err)
					}
				})
				if allocs != 0 {
					t.Errorf("%s columns, delimiter %q, limit %d: %v allocs per record, want 0", name, delim, limit, allocs)
				}
			}
		}
	}
}

func TestWriteLongValuerZeroAllocs(t *testing.T) {
	long := strings.Repeat("v", 10*maxValuerRoom)
	v := valuerFunc(func(dst []byte) ([]byte, error) { return append(dst, long...), nil })
	w := NewWriter(io.Discard)
	if got := testing.AllocsPerRun(100, func() {
		if err := w.Write(ColumnValuer(v)); err != nil {
			t.Fatal(err)
		}
	}); got != 0 {
		t.Errorf("got %v allocs per record, want 0", got)
	}
}

// TestWriteValuerLargeCapacity checks that a small slice of a large one does
// not make the Writer allocate a buffer of the large size.
func TestWriteValuerLargeCapacity(t *testing.T) {
	large := make([]byte, 1<<20)
	v := valuerFunc(func([]byte) ([]byte, error) { return large[:4], nil })
	w := NewWriter(io.Discard)
	if err := w.Write(ColumnValuer(v)); err != nil {
		t.Fatal(err)
	}
	if got := cap(w.valuerBuf); got > 2*maxValuerRoom {
		t.Errorf("valuer buffer has capacity %d for 4 bytes of text", got)
	}
}

func TestWriteValuersStopAtSizeLimit(t *testing.T) {
	calls := 0
	v := valuerFunc(func(dst []byte) ([]byte, error) {
		calls++
		return append(dst, make([]byte, 1000)...), nil
	})
	cols := make([]Column, 50)
	for i := range cols {
		cols[i] = ColumnValuer(v)
	}
	var buf bytes.Buffer
	w := NewWriter(&buf, WithMaxBufferSize(1500))
	if err := w.Write(cols...); err != ErrRecordTooLarge {
		t.Errorf("Write() = %v, want %v", err, ErrRecordTooLarge)
	}
	if calls != 2 {
		t.Errorf("formatted %d columns, want to stop at the 2nd, which exceeds the limit", calls)
	}
	if _ = w.Flush(); buf.Len() != 0 {
		t.Errorf("wrote %d bytes for a rejected record", buf.Len())
	}
}

// recordingWriter counts the writes to a bytes.Buffer.
type recordingWriter struct {
	bytes.Buffer
	writes int
}

func (r *recordingWriter) Write(p []byte) (int, error) {
	r.writes++
	return r.Buffer.Write(p)
}

// TestWriteRandomParity writes random records with fields of many sizes,
// through buffers of many sizes, and compares the output with encoding/csv.
// Long fields are written out in parts unless a FieldValuer column follows
// them or a limit is set.
func TestWriteRandomParity(t *testing.T) {
	tokens := []string{
		"", "a", "abc", "with,comma", `quo"te`, "line\nbreak", "\r", " lead", `\.`, "日本",
		strings.Repeat("x", 300), strings.Repeat(`ab"`, 200), strings.Repeat("y", 5000),
		strings.Repeat("z,", 3000), `"` + strings.Repeat(`""`, 700), "a\r\nb", "\n\r\n\r",
		strings.Repeat("ab\ncd\r\"", 700),
	}
	bufSizes := []int{1, 2, 7, 16, 64, 300, 4096}
	rng := rand.New(rand.NewSource(3))
	for i := 0; i < 3000; i++ {
		crlf := rng.Intn(4) == 0
		var rows [][]Column
		var recs [][]string
		for r := rng.Intn(12); r >= 0; r-- {
			var row []Column
			var rec []string
			for f := rng.Intn(6); f >= 0; f-- {
				text := tokens[rng.Intn(len(tokens))]
				switch rng.Intn(8) {
				case 0:
					row = append(row, ColumnValuer(testFieldValuer{text}))
				case 1:
					row = append(row, ColumnInt(len(text)))
					text = strconv.Itoa(len(text))
				default:
					row = append(row, ColumnString(text))
				}
				rec = append(rec, text)
			}
			rows, recs = append(rows, row), append(recs, rec)
		}
		bufSize := bufSizes[rng.Intn(len(bufSizes))]
		opts := []Option{WithBufferSize(bufSize), WithFieldsPerRecord(-1)}
		if crlf {
			opts = append(opts, WithCRLF())
		}
		if rng.Intn(4) == 0 {
			opts = append(opts, WithMaxBufferSize(1<<20))
		}

		var want bytes.Buffer
		std := csv.NewWriter(&want)
		std.UseCRLF = crlf
		if err := std.WriteAll(recs); err != nil {
			t.Fatal(err)
		}

		got := &recordingWriter{}
		var out io.Writer = got
		var shared *bufio.Writer
		switch rng.Intn(3) {
		case 1: // large enough to hold the records itself
			shared = bufio.NewWriterSize(got, bufSize+rng.Intn(5000))
			out = shared
		case 2: // too small to hold them
			if bufSize > 16 {
				out = bufio.NewWriterSize(got, 16)
			}
		}
		w := NewWriter(out, opts...)
		for _, row := range rows {
			if err := w.Write(row...); err != nil {
				t.Fatalf("case %d: Write: %v", i, err)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatalf("case %d: Flush: %v", i, err)
		}
		if bw, ok := out.(*bufio.Writer); ok && bw != shared {
			if err := bw.Flush(); err != nil {
				t.Fatal(err)
			}
		}
		if got.String() != want.String() {
			t.Fatalf("case %d (buffer %d, %d rows): output differs:\n got %.200q\nwant %.200q", i, bufSize, len(rows), got.String(), want.String())
		}
	}
}

// TestWriteAfterFlush writes after each Flush, which returns the buffer to a
// pool, from several goroutines at once.
func TestWriteAfterFlush(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			var buf, want bytes.Buffer
			w := NewWriter(&buf)
			for i := 0; i < 200; i++ {
				text := strings.Repeat(strconv.Itoa(g), i%50)
				if err := w.Write(ColumnString(text), ColumnInt(i)); err != nil {
					t.Error(err)
					return
				}
				fmt.Fprintf(&want, "%s,%d\n", text, i)
				if i%3 == 0 {
					if err := w.Flush(); err != nil {
						t.Error(err)
						return
					}
				}
			}
			if err := w.Flush(); err != nil {
				t.Error(err)
			}
			if buf.String() != want.String() {
				t.Errorf("goroutine %d: output differs", g)
			}
		}(g)
	}
	wg.Wait()
}

// TestFlushKeepsGrownBuffer checks that a buffer grown for a large record is
// reused after Flush.
func TestFlushKeepsGrownBuffer(t *testing.T) {
	w := NewWriter(io.Discard, WithMaxBufferSize(1<<20))
	row := []Column{ColumnString(strings.Repeat("x", 10000))}
	write := func() {
		if err := w.Write(row...); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if got := testing.AllocsPerRun(100, write); got != 0 {
		t.Errorf("Write and Flush allocated %v times per run, want 0", got)
	}
}

// TestWriteCRLFRecordGrows writes records whose line breaks, converted at the
// end of the record, need more room than the buffer has left.
func TestWriteCRLFRecordGrows(t *testing.T) {
	record := []string{"\n\n\n\n", "x\n\n\n", "\n\r\n\n"}
	var want bytes.Buffer
	std := csv.NewWriter(&want)
	std.UseCRLF = true
	if err := std.Write(record); err != nil {
		t.Fatal(err)
	}
	std.Flush()
	cols := make([]Column, len(record))
	for i, f := range record {
		cols[i] = ColumnString(f)
	}
	for size := 1; size <= 48; size++ {
		for limit := 0; limit <= want.Len(); limit++ {
			opts := []Option{WithCRLF(), WithBufferSize(size)}
			if limit > 0 {
				opts = append(opts, WithMaxBufferSize(limit))
			}
			var got bytes.Buffer
			w := NewWriter(&got, opts...)
			err := w.Write(cols...)
			if err == nil {
				err = w.Flush()
			}
			switch {
			case errors.Is(err, ErrRecordTooLarge):
				if limit == 0 || limit >= want.Len() {
					t.Errorf("buffer %d, limit %d: ErrRecordTooLarge for a record of %d bytes", size, limit, want.Len())
				}
			case err != nil:
				t.Errorf("buffer %d, limit %d: %v", size, limit, err)
			case got.String() != want.String():
				t.Errorf("buffer %d, limit %d: got %q, want %q", size, limit, got.String(), want.String())
			}
		}
	}
}
