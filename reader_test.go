package zerocsv

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func readAllZerocsv(t *testing.T, input string, opts ...Option) ([][]string, error) {
	t.Helper()
	return readRecords(NewReader(strings.NewReader(input), opts...))
}

// readRecords reads until the first error, which it returns unless it is
// io.EOF. The record that comes with ErrFieldCount is included.
func readRecords(r *Reader) ([][]string, error) {
	var rows [][]string
	for {
		rec, err := r.Read()
		if err == nil || errors.Is(err, ErrFieldCount) {
			rows = append(rows, rec.Strings())
		}
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return rows, err
		}
	}
}

func readAllStdlib(input string) ([][]string, error) {
	r := csv.NewReader(strings.NewReader(input))
	r.FieldsPerRecord = -1
	var rows [][]string
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return rows, err
		}
		rows = append(rows, rec)
	}
}

// compareReaders reads r and std side by side to the end of an input of the
// given size, continuing after errors, and returns the first difference.
func compareReaders(r *Reader, std *csv.Reader, size int) error {
	// Every call but the last consumes at least one byte of input.
	for i := 0; i <= size; i++ {
		want, wantErr := std.Read()
		rec, err := r.Read()
		if errorCategory(err) != errorCategory(wantErr) {
			return fmt.Errorf("call %d: got err %v, want %v", i, err, wantErr)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil && !errors.Is(err, ErrFieldCount) {
			continue
		}
		if got := rec.Strings(); !reflect.DeepEqual(got, want) {
			return fmt.Errorf("call %d: got %q, want %q", i, got, want)
		}
	}
	return errors.New("no end of input")
}

func TestReadBasic(t *testing.T) {
	rows, err := readAllZerocsv(t, "a,b,c\n1,2,3\n")
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{{"a", "b", "c"}, {"1", "2", "3"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadQuoting(t *testing.T) {
	input := "" +
		`"comma,inside",plain` + "\n" +
		`"quote""inside",x` + "\n" +
		"\"newline\ninside\",y\n" +
		",empty\n"
	rows, err := readAllZerocsv(t, input)
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{
		{"comma,inside", "plain"},
		{`quote"inside`, "x"},
		{"newline\ninside", "y"},
		{"", "empty"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadEmptyFields(t *testing.T) {
	rows, err := readAllZerocsv(t, "a,,c\n,,\n\"\",x\n", WithFieldsPerRecord(-1))
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{{"a", "", "c"}, {"", "", ""}, {"", "x"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadNoTrailingNewline(t *testing.T) {
	rows, err := readAllZerocsv(t, "a,b\nc,d")
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{{"a", "b"}, {"c", "d"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadCRLF(t *testing.T) {
	rows, err := readAllZerocsv(t, "a,b\r\nc,d\r\n")
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{{"a", "b"}, {"c", "d"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadSkipsBlankLines(t *testing.T) {
	rows, err := readAllZerocsv(t, "a\n\nb\n\n\nc\n")
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{{"a"}, {"b"}, {"c"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadCRLFNormalization(t *testing.T) {
	cases := []struct {
		input string
		want  [][]string
	}{
		{"\"a\r\nb\"\n", [][]string{{"a\nb"}}}, // \r\n inside quotes -> \n
		{"a\r\nb\n", [][]string{{"a"}, {"b"}}},
		{"a\rb\n", [][]string{{"a\rb"}}},   // bare \r kept
		{"a\r\n", [][]string{{"a"}}},       // trailing CRLF
		{"a\r", [][]string{{"a"}}},         // trailing \r at EOF dropped
		{"a\rb\r", [][]string{{"a\rb"}}},   // only trailing \r dropped
		{"\"a\r\"\n", [][]string{{"a\r"}}}, // \r not before \n kept
		{"a,\r\nb\n", [][]string{{"a", ""}, {"b"}}},
	}
	for _, c := range cases {
		rows, err := readAllZerocsv(t, c.input, WithFieldsPerRecord(-1))
		if err != nil {
			t.Fatalf("readAll(%q): %v", c.input, err)
		}
		if !reflect.DeepEqual(rows, c.want) {
			t.Fatalf("readAll(%q) = %q, want %q", c.input, rows, c.want)
		}
	}
}

func TestReadEmptyInput(t *testing.T) {
	rows, err := readAllZerocsv(t, "")
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("got %q, want no rows", rows)
	}
}

func TestReadCustomDelimiter(t *testing.T) {
	rows, err := readAllZerocsv(t, "a\t1\tb,c\n", WithDelimiter('\t'))
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{{"a", "1", "b,c"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadErrors(t *testing.T) {
	cases := []struct {
		name  string
		input string
		err   error
	}{
		{"bare quote", `a"b,c` + "\n", ErrBareQuote},
		{"bad quote", `"a"b,c` + "\n", ErrQuote},
		{"unterminated", `"a,b` + "\n", ErrQuote},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := readAllZerocsv(t, c.input)
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !strings.Contains(err.Error(), c.err.Error()) {
				t.Fatalf("got error %q, want one containing %q", err, c.err)
			}
		})
	}
}

func TestReadLazyQuotes(t *testing.T) {
	rows, err := readAllZerocsv(t, `a"b,c`+"\n", WithLazyQuotes())
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{{`a"b`, "c"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadChunked(t *testing.T) {
	input := "\"multi,line\nrecord\",x,y\nplain,2,3\n\"a\"\"b\",,last\n"
	got, err := readRecords(NewReader(iotest.OneByteReader(strings.NewReader(input))))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	want := [][]string{
		{"multi,line\nrecord", "x", "y"},
		{"plain", "2", "3"},
		{`a"b`, "", "last"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRecord(t *testing.T) {
	r := NewReader(strings.NewReader("a,b,c\n1,2\n"))
	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if rec.Len() != 3 {
		t.Fatalf("Len() = %d, want 3", rec.Len())
	}
	if got := rec.String(0); got != "a" {
		t.Fatalf("String(0) = %q, want %q", got, "a")
	}
	if got := rec.String(2); got != "c" {
		t.Fatalf("String(2) = %q, want %q", got, "c")
	}
}

func TestRecordStringsOwnsData(t *testing.T) {
	r := NewReader(strings.NewReader("a,b,c\n1,2,3\n"))
	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	got := rec.Strings()
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Strings() = %q, want %q", got, want)
	}
	// Advancing the reader must not disturb the copied strings.
	if _, err := r.Read(); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Strings() after advancing reader = %q, want %q", got, want)
	}
}

func TestReaderInvalidDelimiter(t *testing.T) {
	for _, d := range []byte{0, '"', '\r', '\n', 0x80, 0xff, 'é'} {
		r := NewReader(strings.NewReader("a,b\n"), WithDelimiter(d))
		if err := r.Error(); err == nil {
			t.Fatalf("Error() = nil for delimiter %d, want ErrInvalidDelim", d)
		}
		if _, err := r.Read(); err == nil {
			t.Fatalf("Read() = nil error for delimiter %d, want ErrInvalidDelim", d)
		}
	}
}

func TestWriteReadRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	rows := [][]Column{
		{ColumnString("a,b"), ColumnString(`quote"inside`), ColumnString("line\nbreak")},
		{ColumnString(""), ColumnInt(42), ColumnBool(true)},
		{ColumnFloat64(1.5), ColumnUint(7), ColumnString("semi;colon")},
	}
	if err := w.WriteAll(rows); err != nil {
		t.Fatalf("WriteAll: %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	r := NewReader(&buf)
	var got [][]string
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		got = append(got, rec.Strings())
	}
	want := [][]string{
		{"a,b", `quote"inside`, "line\nbreak"},
		{"", "42", "true"},
		{"1.5", "7", "semi;colon"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip = %q, want %q", got, want)
	}
}

func TestReaderZeroAllocs(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 200; i++ {
		sb.WriteString("alpha,beta,42,3.14,true\n")
	}
	r := NewReader(strings.NewReader(sb.String()))

	// Warm up (fills the buffer).
	if _, err := r.Read(); err != nil {
		t.Fatalf("warmup Read: %v", err)
	}
	if got := testing.AllocsPerRun(50, func() {
		rec, err := r.Read()
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		_ = rec.Len()
	}); got != 0 {
		t.Fatalf("Read allocated %v times per run, want 0", got)
	}
}

// TestReadEscapedFields reads records with several escaped quoted fields,
// whose values are decoded into a buffer that grows within a record.
func TestReadEscapedFields(t *testing.T) {
	field := `"` + strings.Repeat(`ab""`, 50) + `"`
	row := strings.Repeat(field+",", 4) + field + "\n"
	in := strings.Repeat(row, 50)
	std := csv.NewReader(strings.NewReader(in))
	if err := compareReaders(NewReader(strings.NewReader(in)), std, len(in)); err != nil {
		t.Fatal(err)
	}

	r := NewReader(strings.NewReader(in))
	if _, err := r.Read(); err != nil {
		t.Fatalf("warmup Read: %v", err)
	}
	if got := testing.AllocsPerRun(40, func() {
		if _, err := r.Read(); err != nil {
			t.Fatalf("Read: %v", err)
		}
	}); got != 0 {
		t.Fatalf("Read allocated %v times per run, want 0", got)
	}
}

func TestReaderErrorNilAfterCleanEOF(t *testing.T) {
	r := NewReader(strings.NewReader("a,b\n"))
	for {
		_, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
	}
	if err := r.Error(); err != nil {
		t.Fatalf("Error() after clean EOF = %v, want nil", err)
	}
}

func TestReadFieldsPerRecordExact(t *testing.T) {
	rows, err := readAllZerocsv(t, "a,b,c\n1,2,3\n", WithFieldsPerRecord(3))
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{{"a", "b", "c"}, {"1", "2", "3"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadFieldsPerRecordMismatch(t *testing.T) {
	r := NewReader(strings.NewReader("a,b,c\n1,2\nx,y,z\n"), WithFieldsPerRecord(3))

	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read(0): %v", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("Read(0) = %q, want %q", got, []string{"a", "b", "c"})
	}

	// The mismatched record is returned alongside ErrFieldCount, and reading
	// continues with the next record, like encoding/csv.
	rec, err = r.Read()
	if !errors.Is(err, ErrFieldCount) {
		t.Fatalf("Read(1) error = %v, want ErrFieldCount", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("Read(1) = %q, want %q", got, []string{"1", "2"})
	}

	rec, err = r.Read()
	if err != nil {
		t.Fatalf("Read(2): %v", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"x", "y", "z"}) {
		t.Fatalf("Read(2) = %q, want %q", got, []string{"x", "y", "z"})
	}

	if _, err := r.Read(); err != io.EOF {
		t.Fatalf("Read(3) = %v, want io.EOF", err)
	}
}

func TestReadFieldsPerRecordAutoDetect(t *testing.T) {
	// The default (0) and an explicit WithFieldsPerRecord(0) both learn the
	// field count from the first record and enforce it from then on.
	for _, opts := range [][]Option{nil, {WithFieldsPerRecord(0)}} {
		r := NewReader(strings.NewReader("a,b\n1,2,3\n"), opts...)

		rec, err := r.Read()
		if err != nil {
			t.Fatalf("Read(0): %v", err)
		}
		if got := rec.Strings(); !reflect.DeepEqual(got, []string{"a", "b"}) {
			t.Fatalf("Read(0) = %q, want %q", got, []string{"a", "b"})
		}

		rec, err = r.Read()
		if !errors.Is(err, ErrFieldCount) {
			t.Fatalf("Read(1) error = %v, want ErrFieldCount", err)
		}
		if got := rec.Strings(); !reflect.DeepEqual(got, []string{"1", "2", "3"}) {
			t.Fatalf("Read(1) = %q, want %q", got, []string{"1", "2", "3"})
		}
	}
}

func TestReadFieldsPerRecordDisabled(t *testing.T) {
	rows, err := readAllZerocsv(t, "a,b,c\n1,2\nx\n", WithFieldsPerRecord(-1))
	if err != nil {
		t.Fatalf("readAll: %v", err)
	}
	want := [][]string{{"a", "b", "c"}, {"1", "2"}, {"x"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %q, want %q", rows, want)
	}
}

func TestReadFieldsPerRecordFirstRecordWrong(t *testing.T) {
	r := NewReader(strings.NewReader("a,b,c\n1,2\n"), WithFieldsPerRecord(2))

	rec, err := r.Read()
	if !errors.Is(err, ErrFieldCount) {
		t.Fatalf("Read(0) error = %v, want ErrFieldCount", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("Read(0) = %q, want %q", got, []string{"a", "b", "c"})
	}

	rec, err = r.Read()
	if err != nil {
		t.Fatalf("Read(1): %v", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("Read(1) = %q, want %q", got, []string{"1", "2"})
	}
}

func TestReadFieldsPerRecordBlankLines(t *testing.T) {
	// Blank lines are skipped and never set or violate the count.
	r := NewReader(strings.NewReader("\n\n\nx,y\n\n1,2\n\n"))

	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read(0): %v", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"x", "y"}) {
		t.Fatalf("Read(0) = %q, want %q", got, []string{"x", "y"})
	}

	rec, err = r.Read()
	if err != nil {
		t.Fatalf("Read(1): %v", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("Read(1) = %q, want %q", got, []string{"1", "2"})
	}

	if _, err := r.Read(); err != io.EOF {
		t.Fatalf("Read(2) = %v, want io.EOF", err)
	}
}

func TestReadFieldsPerRecordBlankLineDoesNotLearnCount(t *testing.T) {
	// The count is learned from the first non-blank row.
	r := NewReader(strings.NewReader("\na,b,c\n1,2\n"), WithFieldsPerRecord(0))

	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read(0): %v", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("Read(0) = %q, want %q", got, []string{"a", "b", "c"})
	}

	rec, err = r.Read()
	if !errors.Is(err, ErrFieldCount) {
		t.Fatalf("Read(1) error = %v, want ErrFieldCount", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("Read(1) = %q, want %q", got, []string{"1", "2"})
	}
}

func TestReadFieldsPerRecordChunked(t *testing.T) {
	// A quoted field with a line break is split across reads.
	input := "\"multi\nline\",x\ny,z\n"
	r := NewReader(iotest.OneByteReader(strings.NewReader(input)), WithFieldsPerRecord(2))

	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read(0): %v", err)
	}
	want0 := []string{"multi\nline", "x"}
	if got := rec.Strings(); !reflect.DeepEqual(got, want0) {
		t.Fatalf("Read(0) = %q, want %q", got, want0)
	}

	rec, err = r.Read()
	if err != nil {
		t.Fatalf("Read(1): %v", err)
	}
	want1 := []string{"y", "z"}
	if got := rec.Strings(); !reflect.DeepEqual(got, want1) {
		t.Fatalf("Read(1) = %q, want %q", got, want1)
	}
}

func TestReadFieldsPerRecordEmptyInput(t *testing.T) {
	for _, opts := range [][]Option{nil, {WithFieldsPerRecord(1)}, {WithFieldsPerRecord(-1)}} {
		rows, err := readAllZerocsv(t, "", opts...)
		if err != nil {
			t.Fatalf("readAll: %v", err)
		}
		if len(rows) != 0 {
			t.Fatalf("got %q, want no rows", rows)
		}
	}
}

func TestReadFieldsPerRecordNonFatal(t *testing.T) {
	// Error() stays nil after ErrFieldCount, and reading continues.
	r := NewReader(strings.NewReader("a,b\nc\n"))

	if _, err := r.Read(); err != nil {
		t.Fatalf("Read(0): %v", err)
	}
	if _, err := r.Read(); !errors.Is(err, ErrFieldCount) {
		t.Fatalf("Read(1) error = %v, want ErrFieldCount", err)
	}
	if err := r.Error(); err != nil {
		t.Fatalf("Error() = %v after ErrFieldCount, want nil", err)
	}
	if _, err := r.Read(); err != io.EOF {
		t.Fatalf("Read(2) = %v, want io.EOF", err)
	}
	if err := r.Error(); err != nil {
		t.Fatalf("Error() = %v after EOF, want nil", err)
	}
}

func TestReaderFieldsPerRecordAccessor(t *testing.T) {
	// Auto-detect: 0 before any record is read, then the learned count.
	r := NewReader(strings.NewReader("a,b\n"))
	if got := r.FieldsPerRecord(); got != 0 {
		t.Fatalf("FieldsPerRecord() before read = %d, want 0", got)
	}
	if _, err := r.Read(); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got := r.FieldsPerRecord(); got != 2 {
		t.Fatalf("FieldsPerRecord() after read = %d, want 2", got)
	}

	// Explicit positive count is reported as configured.
	r = NewReader(strings.NewReader("a,b\n"), WithFieldsPerRecord(5))
	if got := r.FieldsPerRecord(); got != 5 {
		t.Fatalf("FieldsPerRecord() = %d, want 5", got)
	}

	// Disabled mode stays negative.
	r = NewReader(strings.NewReader("a,b\n"), WithFieldsPerRecord(-1))
	if got := r.FieldsPerRecord(); got != -1 {
		t.Fatalf("FieldsPerRecord() = %d, want -1", got)
	}
}

func TestReadFieldsPerRecordLazyQuotes(t *testing.T) {
	r := NewReader(strings.NewReader("a\"b,c\n1,2,3\n"), WithLazyQuotes(), WithFieldsPerRecord(2))

	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read(0): %v", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{`a"b`, "c"}) {
		t.Fatalf("Read(0) = %q, want %q", got, []string{`a"b`, "c"})
	}

	rec, err = r.Read()
	if !errors.Is(err, ErrFieldCount) {
		t.Fatalf("Read(1) error = %v, want ErrFieldCount", err)
	}
	if got := rec.Strings(); !reflect.DeepEqual(got, []string{"1", "2", "3"}) {
		t.Fatalf("Read(1) = %q, want %q", got, []string{"1", "2", "3"})
	}

	if _, err := r.Read(); err != io.EOF {
		t.Fatalf("Read(2) = %v, want io.EOF", err)
	}
}

// chunkedReader returns data in fixed-size chunks.
type chunkedReader struct {
	data []byte
	off  int
	step int
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	n := len(p)
	if n > r.step {
		n = r.step
	}
	if n > len(r.data)-r.off {
		n = len(r.data) - r.off
	}
	copy(p, r.data[r.off:r.off+n])
	r.off += n
	return n, nil
}

func TestReaderGrowsBufferForOversizedRecord(t *testing.T) {
	// The buffer grows for the first record and is reused for the small ones.
	huge := strings.Repeat("x", 256<<10)
	var input bytes.Buffer
	input.WriteString(`"`)
	input.WriteString(huge)
	input.WriteString(`"` + "\n")
	for i := 0; i < 10_000; i++ {
		input.WriteString("a,b\n")
	}
	r := NewReader(&chunkedReader{data: input.Bytes(), step: 4096}, WithFieldsPerRecord(-1))

	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read(huge): %v", err)
	}
	if rec.Len() != 1 || len(rec.String(0)) != len(huge) {
		t.Fatalf("huge record = Len %d, field %d bytes; want 1/%d", rec.Len(), len(rec.String(0)), len(huge))
	}
	if cap(r.buf) < len(huge) {
		t.Fatalf("buffer did not grow to fit record: cap=%d, want >= %d", cap(r.buf), len(huge))
	}

	n := 0
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Read(small %d): %v", n, err)
		}
		if got := rec.Strings(); !reflect.DeepEqual(got, []string{"a", "b"}) {
			t.Fatalf("row %d = %q, want [a b]", n, got)
		}
		n++
	}
	if n != 10_000 {
		t.Fatalf("read %d small rows, want 10000", n)
	}
}

func TestReaderMaxBufferSize(t *testing.T) {
	// The first record fits into 64 bytes, the second does not.
	input := strings.Repeat("a", 40) + "\n" + strings.Repeat("b", 70) + "\n" + strings.Repeat("c", 30) + "\n"
	r := NewReader(&chunkedReader{data: []byte(input), step: 8}, WithMaxBufferSize(64), WithFieldsPerRecord(-1))

	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read(0): %v", err)
	}
	if got := rec.Strings(); len(got[0]) != 40 {
		t.Fatalf("Read(0) field length = %d, want 40", len(got[0]))
	}
	if _, err := r.Read(); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Read(1) error = %v, want ErrRecordTooLarge", err)
	}
	if err := r.Error(); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Error() = %v, want ErrRecordTooLarge", err)
	}
	if _, err := r.Read(); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Read(2) error = %v, want sticky ErrRecordTooLarge", err)
	}
}

func TestReaderWithBufferSize(t *testing.T) {
	// Custom initial buffer size is respected.
	r := NewReader(strings.NewReader("a,b,c\n"), WithBufferSize(64<<10))
	if _, err := r.Read(); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if cap(r.buf) != 64<<10 {
		t.Fatalf("cap(r.buf) = %d, want %d", cap(r.buf), 64<<10)
	}

	// BufferSize capped at maxBuf if maxBuf is smaller.
	r2 := NewReader(strings.NewReader("a,b,c\n"), WithBufferSize(64<<10), WithMaxBufferSize(16<<10))
	if _, err := r2.Read(); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if cap(r2.buf) != 16<<10 {
		t.Fatalf("cap(r2.buf) = %d, want %d", cap(r2.buf), 16<<10)
	}

	// Non-positive buffer size defaults to DefaultBufferSize (4096).
	r3 := NewReader(strings.NewReader("a,b,c\n"), WithBufferSize(-1))
	if _, err := r3.Read(); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if cap(r3.buf) != DefaultBufferSize {
		t.Fatalf("cap(r3.buf) = %d, want %d", cap(r3.buf), DefaultBufferSize)
	}
}

func FuzzReaderConformanceLazy(f *testing.F) {
	seeds := []string{
		"",
		"a,b,c\n",
		"\"a,b\",c\n",
		"a,\"b\nc\",d\n",
		"a\"b,c\n",
		"\"a\"b,c\n",
		"\"a\"b\"c\"\n",
		"a,\"b\n",
		"\"a\n",
		"\"a\"\r\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		std := csv.NewReader(bytes.NewReader(data))
		std.FieldsPerRecord = -1
		std.LazyQuotes = true
		r := NewReader(bytes.NewReader(data), WithLazyQuotes(), WithFieldsPerRecord(-1))
		if err := compareReaders(r, std, len(data)); err != nil {
			t.Fatalf("input %q: %v", data, err)
		}
	})
}

// conformanceSeeds are the seeds of the fuzz targets that compare Read and
// ReadAll with encoding/csv.
var conformanceSeeds = []string{
	"a,b\nc,x\"y\nd,e\n",
	"\"x\ny\"z\nd\n",
	"",
	"a,b,c\n",
	"a,b,c",
	"\"a,b\",c\n",
	"a,\"b\nc\",d\n",
	"\"a\"\"b\",c\n",
	"a,b\nc,d\n",
	"a,b\r\nc,d\r\n",
	",,\n",
	"\"\"\n",
	"\"a,b\"\n\"c\"\n",
	"x",
	"\n",
	"\r\n",
}

func FuzzReaderConformance(f *testing.F) {
	for _, s := range conformanceSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		// A small buffer splits rows, including bad ones, across reads.
		for _, bufSize := range []int{1, DefaultBufferSize} {
			std := csv.NewReader(bytes.NewReader(data))
			std.FieldsPerRecord = -1
			putMarkedBuffer() // bytes left in reused memory must not show
			r := NewReader(bytes.NewReader(data), WithFieldsPerRecord(-1), WithBufferSize(bufSize))
			if err := compareReaders(r, std, len(data)); err != nil {
				t.Fatalf("buffer %d, input %q: %v", bufSize, data, err)
			}
		}
	})
}

// FuzzReaderBuffering compares reading with any buffer size and read size with
// encoding/csv.
func FuzzReaderBuffering(f *testing.F) {
	for i, s := range conformanceSeeds {
		f.Add([]byte(s), uint16(i), uint8(i), i%2 == 0)
	}
	f.Add([]byte("a,b\n"+strings.Repeat("long ", 40)+",\"q\"\"uoted\",c\n"), uint16(64), uint8(50), false)
	f.Fuzz(func(t *testing.T, data []byte, bufSize uint16, readSize uint8, lazy bool) {
		std := csv.NewReader(bytes.NewReader(data))
		std.FieldsPerRecord = -1
		std.LazyQuotes = lazy
		opts := []Option{WithFieldsPerRecord(-1), WithBufferSize(1 + int(bufSize))}
		if lazy {
			opts = append(opts, WithLazyQuotes())
		}
		r := NewReader(&chunkedReader{data: data, step: 1 + int(readSize)}, opts...)
		if err := compareReaders(r, std, len(data)); err != nil {
			t.Fatalf("lazy=%v, buffer %d, reads of %d, input %q: %v", lazy, 1+int(bufSize), 1+int(readSize), data, err)
		}
	})
}

// fprResult is the outcome of reading with field-count checking enabled: one
// row (and its nil-or-ErrFieldCount error) per record, plus the first fatal
// error, if any.
type fprResult struct {
	rows [][]string
	errs []error
	err  error
}

func readAllStdlibFPR(input string) fprResult {
	r := csv.NewReader(strings.NewReader(input))
	var res fprResult
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return res
		}
		if err != nil {
			if !errors.Is(err, csv.ErrFieldCount) {
				res.err = err
				return res
			}
			res.errs = append(res.errs, ErrFieldCount)
		} else {
			res.errs = append(res.errs, nil)
		}
		res.rows = append(res.rows, rec)
	}
}

func readAllZerocsvFPR(input string) fprResult {
	r := NewReader(strings.NewReader(input))
	var res fprResult
	for {
		rec, err := r.Read()
		if err == io.EOF {
			return res
		}
		if err != nil {
			if !errors.Is(err, ErrFieldCount) {
				res.err = err
				return res
			}
			res.errs = append(res.errs, ErrFieldCount)
		} else {
			res.errs = append(res.errs, nil)
		}
		res.rows = append(res.rows, rec.Strings())
	}
}

// FuzzReaderConformanceFieldCount verifies that the auto-detect field-count
// behavior (default 0) matches encoding/csv record for record, including
// which records report ErrFieldCount.
func FuzzReaderConformanceFieldCount(f *testing.F) {
	seeds := []string{
		"",
		"a,b,c\n",
		"a,b,c\n1,2\n",
		"a,b,c\n1,2\nx,y,z\n",
		"a,b\nc\n",
		"\n\nx,y\n\n1,2\n\n",
		"a,b,c\nd,e\nf,g,h\n",
		"\"a,b\",c\n1,2\n",
		"a,b,c\r\n1,2\r\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		want := readAllStdlibFPR(string(data))
		got := readAllZerocsvFPR(string(data))

		if want.err != nil {
			if got.err == nil {
				t.Fatalf("stdlib errored (%v) but zerocsv succeeded: input=%q rows=%q", want.err, data, got.rows)
			}
			return
		}
		if got.err != nil {
			t.Fatalf("stdlib succeeded but zerocsv errored (%v): input=%q rows=%q", got.err, data, want.rows)
		}
		if !reflect.DeepEqual(want.rows, got.rows) {
			t.Fatalf("row mismatch: input=%q\n std=%q\n got=%q", data, want.rows, got.rows)
		}
		if !reflect.DeepEqual(want.errs, got.errs) {
			t.Fatalf("error mismatch: input=%q\n std=%v\n got=%v", data, want.errs, got.errs)
		}
	})
}

func TestReaderUTF8AndEmojiContent(t *testing.T) {
	input := "id,name,text,emoji\n" +
		"1,Alice,Café & résumé,🚀🔥\n" +
		"2,Bob,\"Tokyo, 東京\",🇯🇵\n" +
		"3,Charlie,مرحبا بالعالم,🎉\n" +
		"4,David,\"Multi-line\n🌟 Sparkle\",✨\n"
	want := [][]string{
		{"id", "name", "text", "emoji"},
		{"1", "Alice", "Café & résumé", "🚀🔥"},
		{"2", "Bob", "Tokyo, 東京", "🇯🇵"},
		{"3", "Charlie", "مرحبا بالعالم", "🎉"},
		{"4", "David", "Multi-line\n🌟 Sparkle", "✨"},
	}

	r := NewReader(strings.NewReader(input))
	for i, row := range want {
		rec, err := r.Read()
		if err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
		got := make([]string, 4)
		if err := rec.Scan(&got[0], &got[1], &got[2], &got[3]); err != nil {
			t.Fatalf("row %d: Scan: %v", i, err)
		}
		if !reflect.DeepEqual(got, row) {
			t.Errorf("row %d: got %q, want %q", i, got, row)
		}
	}
}

// TestReadLargeRecordInSmallChunks checks that parse time is linear for records
// that need many reads.
func TestReadLargeRecordInSmallChunks(t *testing.T) {
	tests := []struct {
		name  string
		input func(n int) string
		// number of fields and their total size for input(n)
		fields, total func(n int) int
	}{
		{
			"one long field",
			func(n int) string { return `"` + strings.Repeat("x", 4*n) + "\",b\n" },
			func(int) int { return 2 },
			func(n int) int { return 4*n + 1 },
		},
		{
			"short fields",
			func(n int) string { return strings.Repeat("ab,", n) + "\n" },
			func(n int) int { return n + 1 },
			func(n int) int { return 2 * n },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkLinear(t, 1<<18, func(n int) func() {
				in := []byte(tt.input(n))
				return func() {
					rec, err := NewReader(&chunkedReader{data: in, step: 1400}).Read()
					if err != nil {
						t.Fatalf("Read() err = %v", err)
					}
					total := 0
					for i := 0; i < rec.Len(); i++ {
						total += len(rec.field(i))
					}
					if rec.Len() != tt.fields(n) || total != tt.total(n) {
						t.Fatalf("got %d fields of %d bytes, want %d of %d", rec.Len(), total, tt.fields(n), tt.total(n))
					}
				}
			})
		})
	}
}

// TestReadLargeBufferedRecord checks that parse time is linear for a large
// record that is completely buffered.
func TestReadLargeBufferedRecord(t *testing.T) {
	long := strings.Repeat("x", 100)
	checkLinear(t, 10000, func(fields int) func() {
		in := "first\n" + strings.Repeat(long+`,"q",`, fields) + "last\n"
		return func() {
			r := NewReader(strings.NewReader(in), WithBufferSize(len(in)+1), WithFieldsPerRecord(-1))
			if _, err := r.Read(); err != nil {
				t.Fatal(err)
			}
			rec, err := r.Read()
			if err != nil {
				t.Fatal(err)
			}
			if rec.Len() != 2*fields+1 || rec.String(2*fields-2) != long || rec.String(2*fields-1) != "q" || rec.String(2*fields) != "last" {
				t.Fatalf("got %d fields, want %d", rec.Len(), 2*fields+1)
			}
		}
	})
}

// checkLinear fails t if the function prepared for size 8n takes 20 or more
// times as long as the one for size n. Linear code takes about 8 times as
// long, quadratic code about 64 times. Each function is timed 3 times, and
// the fastest run counts.
func checkLinear(t *testing.T, n int, prepare func(n int) func()) {
	t.Helper()
	fastest := func(size int) time.Duration {
		run := prepare(size)
		best := time.Duration(math.MaxInt64)
		for i := 0; i < 3; i++ {
			start := time.Now()
			run()
			if d := time.Since(start); d < best {
				best = d
			}
		}
		return best
	}
	small, large := fastest(n), fastest(8*n)
	if ratio := float64(large) / float64(small); ratio >= 20 {
		t.Errorf("size %d took %v, size %d took %v (%.1fx): parse time is not linear", n, small, 8*n, large, ratio)
	}
}

// errorCategory maps the errors of both libraries to comparable values.
func errorCategory(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, io.EOF):
		return "EOF"
	case errors.Is(err, ErrBareQuote), errors.Is(err, csv.ErrBareQuote):
		return "bare quote"
	case errors.Is(err, ErrQuote), errors.Is(err, csv.ErrQuote):
		return "quote"
	case errors.Is(err, ErrFieldCount), errors.Is(err, csv.ErrFieldCount):
		return "field count"
	}
	return err.Error()
}

// TestReadChunkingParity compares random input with encoding/csv for different
// read and buffer sizes.
func TestReadChunkingParity(t *testing.T) {
	sources := []struct {
		name string
		wrap func(io.Reader) io.Reader
	}{
		{"whole", func(r io.Reader) io.Reader { return r }},
		{"one byte, separate EOF", iotest.OneByteReader},
		{"one byte, EOF with data", func(r io.Reader) io.Reader { return iotest.DataErrReader(iotest.OneByteReader(r)) }},
		{"half reads", iotest.HalfReader},
	}
	tokens := []string{",", ",", "x", "yy", `"`, `"`, "\n", "\r", "\r\n"}
	rng := rand.New(rand.NewSource(1))

	for i := 0; i < 20000; i++ {
		var sb strings.Builder
		for n := rng.Intn(14); n >= 0; n-- {
			sb.WriteString(tokens[rng.Intn(len(tokens))])
		}
		in, bufSize := sb.String(), 1+rng.Intn(8)
		for _, lazy := range []bool{false, true} {
			for _, src := range sources {
				std := csv.NewReader(strings.NewReader(in))
				std.FieldsPerRecord = -1
				std.LazyQuotes = lazy
				opts := []Option{WithFieldsPerRecord(-1), WithBufferSize(bufSize)}
				if lazy {
					opts = append(opts, WithLazyQuotes())
				}
				r := NewReader(src.wrap(strings.NewReader(in)), opts...)
				if err := compareReaders(r, std, len(in)); err != nil {
					t.Fatalf("%s, lazy=%v, buffer %d, input %q: %v", src.name, lazy, bufSize, in, err)
				}
			}
		}
	}
}

func TestSearchHelpers(t *testing.T) {
	// 0x2d, 0x0b and 0x23 differ from ',', '\n' and '"' in the lowest bit; the
	// bytes above 0x7f differ in the highest bit.
	others := []byte{'a', 0, '-', 0x0b, '#', '\r', 0x7f, 0x80, 0xff, ',' | 0x80, '"' | 0x80, '\n' | 0x80}
	index := func(b []byte, i int, chars string) int {
		if n := bytes.IndexAny(b[i:], chars); n >= 0 {
			return i + n
		}
		return len(b)
	}
	for _, other := range others {
		for length := 0; length <= 40; length++ {
			for pos := 0; pos <= length; pos++ {
				for _, c := range []byte(",\"\n") {
					b := bytes.Repeat([]byte{other}, length)
					if pos < length {
						b[pos] = c
					}
					for i := 0; i <= length; i += 1 + length/8 {
						if got, want := indexQuote(b, i), index(b, i, `"`); got != want {
							t.Fatalf("indexQuote(%q, %d) = %d, want %d", b, i, got, want)
						}
						if got, want := indexSpecial(b, i, ','), index(b, i, ",\"\n"); got != want {
							t.Fatalf("indexSpecial(%q, %d) = %d, want %d", b, i, got, want)
						}
					}
				}
			}
		}
	}
	for _, length := range []int{100, 5000, 70000} {
		for _, pos := range []int{0, 33, 64, 65, 99, 4096, 40000, length - 1, length} {
			if pos > length {
				continue
			}
			for _, c := range []byte(",\"\n") {
				b := bytes.Repeat([]byte{'a'}, length)
				if pos < length {
					b[pos] = c
				}
				if got, want := indexSpecial(b, 0, ','), index(b, 0, ",\"\n"); got != want {
					t.Fatalf("indexSpecial(%d bytes with %q at %d) = %d, want %d", length, c, pos, got, want)
				}
			}
		}
	}
}

// TestUnescape compares unescape and closingQuote with the decoding rules for
// every text of up to 10 bytes, at different positions in a word.
func TestUnescape(t *testing.T) {
	const alphabet = "\"\r\na"
	for length := 0; length <= 10; length++ {
		total := 1
		for i := 0; i < length; i++ {
			total *= len(alphabet)
		}
		for n := 0; n < total; n++ {
			text := make([]byte, length)
			for i, k := 0, n; i < length; i, k = i+1, k/len(alphabet) {
				text[i] = alphabet[k%len(alphabet)]
			}
			prefix := strings.Repeat("p", n%9)
			in := prefix + string(text)

			var want []byte
			end, pair := len(in), -1
			for i := 0; i < len(in); i++ {
				if i+1 < len(in) && (in[i:i+2] == `""` || in[i:i+2] == "\r\n") {
					i++
				}
				want = append(want, in[i])
			}
			for i := 0; i < len(in); i++ {
				if in[i] != '"' {
					continue
				}
				if i+1 == len(in) || in[i+1] != '"' {
					end = i
					break
				}
				if pair < 0 {
					pair = i
				}
				i++
			}
			if pair < 0 {
				pair = end
			}

			if gotEnd, gotPair := closingQuote([]byte(in), 0); gotEnd != end || gotPair != pair {
				t.Fatalf("closingQuote(%q) = %d, %d, want %d, %d", in, gotEnd, gotPair, end, pair)
			}
			if got := unescape([]byte(in), len(prefix)); string(got) != string(want) {
				t.Fatalf("unescape(%q) = %q, want %q", in, got, want)
			}
		}
	}
}

// randomReader returns data in chunks of random size, up to max bytes.
type randomReader struct {
	data string
	rng  *rand.Rand
	max  int
}

func (r *randomReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := 1 + r.rng.Intn(r.max)
	if n < len(p) {
		p = p[:n]
	}
	n = copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

// TestReadRandomParity compares random input, including bad rows and long
// fields, with encoding/csv for random read and buffer sizes.
func TestReadRandomParity(t *testing.T) {
	tokens := []string{
		"a", "bc", "0123456789", " ", "\x00", "\u00e9", ",", ",", ",", `"`, `"`, `""`, "\n", "\r\n", "\r",
		"\"x,y\"", "\"q\"\"r\",", "\"ab\r\ncd\"\n", "\"\r\",", "\"\"\"\"\n",
		strings.Repeat("plain text ", 9), strings.Repeat("z", 300),
		`"` + strings.Repeat("long, quoted\r\n", 12) + `"`,
		`"` + strings.Repeat(`esc ""aped"" `, 14) + strings.Repeat("w", 90) + `",`,
		`"` + strings.Repeat(`ab""`, 50) + `",`,
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 60000; i++ {
		var sb strings.Builder
		for n := rng.Intn(14); n >= 0; n-- {
			sb.WriteString(tokens[rng.Intn(len(tokens))])
		}
		in, lazy := sb.String(), i%3 == 0
		bufSize, readSize := 1+rng.Intn(64), 1+rng.Intn(40)
		if i%2 == 0 {
			bufSize *= 20
		}
		if i%5 == 0 {
			readSize *= 50
		}

		std := csv.NewReader(strings.NewReader(in))
		std.FieldsPerRecord = -1
		std.LazyQuotes = lazy
		opts := []Option{WithFieldsPerRecord(-1), WithBufferSize(bufSize)}
		if lazy {
			opts = append(opts, WithLazyQuotes())
		}
		r := NewReader(&randomReader{data: in, rng: rng, max: readSize}, opts...)
		if err := compareReaders(r, std, len(in)); err != nil {
			t.Fatalf("lazy=%v, buffer %d, reads up to %d, input %q: %v", lazy, bufSize, readSize, in, err)
		}
	}
}

func TestReadErrorWithData(t *testing.T) {
	errRead := errors.New("read failed")
	tests := []struct {
		name, input string
		want        [][]string
	}{
		{"complete records", "a,b\nc,d\n", [][]string{{"a", "b"}, {"c", "d"}}},
		{"incomplete final record", "a,b\nc,", [][]string{{"a", "b"}}},
		{"incomplete quoted field", "a,b\n\"c\nd", [][]string{{"a", "b"}}},
		{"no complete record", "a,b", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// DataErrReader delivers the error together with the last data.
			src := iotest.DataErrReader(io.MultiReader(strings.NewReader(tt.input), iotest.ErrReader(errRead)))
			r := NewReader(src)
			for i, want := range tt.want {
				rec, err := r.Read()
				if err != nil {
					t.Fatalf("record %d: err = %v", i, err)
				}
				if got := rec.Strings(); !reflect.DeepEqual(got, want) {
					t.Errorf("record %d: got %q, want %q", i, got, want)
				}
				if err := r.Error(); err != nil {
					t.Errorf("Error() after record %d = %v, want nil", i, err)
				}
			}
			for i := 0; i < 2; i++ {
				if rec, err := r.Read(); err != errRead || rec.Len() != 0 {
					t.Errorf("Read() after the data = %q, %v, want no record and %v", rec.Strings(), err, errRead)
				}
			}
			if err := r.Error(); err != errRead {
				t.Errorf("Error() = %v, want %v", err, errRead)
			}
		})
	}
}

// TestReadReportsBufferedDataFirst checks that a complete record or a bad quote
// in the first read is reported before the source is read again.
func TestReadReportsBufferedDataFirst(t *testing.T) {
	errRead := errors.New("read failed")
	tests := []struct {
		name, input string
		opts        []Option
		want        []string // one entry per call to Read: a record or an error
	}{
		{"one record", "a,b\n", nil, []string{"a|b"}},
		{"two records", "a,b\nc,d\n", nil, []string{"a|b", "c|d"}},
		{"record before an incomplete one", "a,b\nc,d\ne,", nil, []string{"a|b", "c|d"}},
		{"quoted record", "a\n\"b\nc\"\r\n", nil, []string{"a", "b\nc"}},
		{"short bare quote", "x\"y", nil, []string{"bare quote"}},
		{"bare quote after a record", "a,b\nx\"y", nil, []string{"a|b", "bare quote"}},
		{"bare quote in a long field", "a\n" + strings.Repeat("x", 100) + "\"y", nil, []string{"a", "bare quote"}},
		{"text after a closing quote", "a\n\"b\"c", nil, []string{"a", "quote"}},
		{"lazy quotes", "a\nx\"y\n", []Option{WithLazyQuotes()}, []string{"a", "x\"y"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			src := readerFunc(func(p []byte) (int, error) {
				if reads++; reads > 1 {
					return 0, errRead
				}
				return copy(p, tt.input), nil
			})
			r := NewReader(src, append(tt.opts, WithFieldsPerRecord(-1))...)
			for i, want := range tt.want {
				rec, err := r.Read()
				got := strings.Join(rec.Strings(), "|")
				if err != nil {
					got = errorCategory(err)
				}
				if got != want {
					t.Errorf("call %d: got %q, want %q", i, got, want)
				}
			}
			if reads != 1 {
				t.Errorf("the source was read %d times, want 1", reads)
			}
			if _, err := r.Read(); err != errRead {
				t.Errorf("last call: got %v, want %v", err, errRead)
			}
		})
	}
}

// readerFunc adapts a function to io.Reader.
type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// emptyReadsReader returns n empty reads before each byte of data.
type emptyReadsReader struct {
	r    io.Reader
	n, i int
}

func (e *emptyReadsReader) Read(p []byte) (int, error) {
	if e.i < e.n {
		e.i++
		return 0, nil
	}
	e.i = 0
	return e.r.Read(p[:1])
}

func TestReadToleratesEmptyReads(t *testing.T) {
	want := [][]string{{"a", "b"}, {"c", "d"}}
	for _, n := range []int{1, 99} {
		got, err := readRecords(NewReader(&emptyReadsReader{r: strings.NewReader("a,b\nc,d\n"), n: n}))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%d empty reads: got %q, %v, want %q", n, got, err, want)
		}
	}
	if _, err := NewReader(&emptyReadsReader{r: strings.NewReader("a\n"), n: 100}).Read(); err != io.ErrNoProgress {
		t.Errorf("100 empty reads: err = %v, want %v", err, io.ErrNoProgress)
	}
}

func TestReadSplitRecordsZeroAllocs(t *testing.T) {
	in := strings.Repeat(`"`+strings.Repeat("k", 900)+"\",2,3\n", 3000)
	r := NewReader(&chunkedReader{data: []byte(in), step: 100})
	if _, err := r.Read(); err != nil { // warm up the buffers
		t.Fatal(err)
	}
	allocs := testing.AllocsPerRun(2000, func() {
		if _, err := r.Read(); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Errorf("got %v allocs per record, want 0", allocs)
	}
}

func TestReadContinuesAfterBadQuote(t *testing.T) {
	errRead := errors.New("read failed")
	row := func(fields ...string) []string { return fields }
	type result struct {
		row []string
		err error
	}
	tests := []struct {
		name  string
		input string
		tail  error // returned by the source after input; nil means io.EOF
		opts  []Option
		want  []result
	}{
		{
			name:  "bare quote",
			input: "a,b\nc,x\"y\nd,e\n",
			want:  []result{{row("a", "b"), nil}, {nil, ErrBareQuote}, {row("d", "e"), nil}, {nil, io.EOF}, {nil, io.EOF}},
		},
		{
			name:  "text after closing quote",
			input: "a,b\nc,\"x\"y\nd,e\n",
			want:  []result{{row("a", "b"), nil}, {nil, ErrQuote}, {row("d", "e"), nil}, {nil, io.EOF}},
		},
		{
			name:  "field spanning lines",
			input: "\"x\ny\"z\nd\n",
			want:  []result{{nil, ErrQuote}, {row("d"), nil}, {nil, io.EOF}},
		},
		{
			name:  "several bad rows",
			input: "x\"\nx\"\na\n\"x\"y\nb\n",
			want:  []result{{nil, ErrBareQuote}, {nil, ErrBareQuote}, {row("a"), nil}, {nil, ErrQuote}, {row("b"), nil}, {nil, io.EOF}},
		},
		{
			name:  "unclosed quote",
			input: "a,b\nc,\"xy\nd,e\n",
			want:  []result{{row("a", "b"), nil}, {nil, ErrQuote}, {nil, io.EOF}, {nil, io.EOF}},
		},
		{
			name:  "long remainder",
			input: "a\nx\"" + strings.Repeat("y", 1000) + "\nb\n",
			opts:  []Option{WithMaxBufferSize(16)},
			want:  []result{{row("a"), nil}, {nil, ErrBareQuote}, {row("b"), nil}, {nil, io.EOF}},
		},
		{
			name:  "read error after a bad row",
			input: "a\nx\"y\nb\n",
			tail:  errRead,
			want:  []result{{row("a"), nil}, {nil, ErrBareQuote}, {row("b"), nil}, {nil, errRead}, {nil, errRead}},
		},
		{
			name:  "read error while skipping",
			input: "a\nx\"y",
			tail:  errRead,
			want:  []result{{row("a"), nil}, {nil, ErrBareQuote}, {nil, errRead}, {nil, errRead}},
		},
	}
	for _, tt := range tests {
		for _, oneByte := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/one byte=%v", tt.name, oneByte), func(t *testing.T) {
				var src io.Reader = strings.NewReader(tt.input)
				if tt.tail != nil {
					src = io.MultiReader(src, iotest.ErrReader(tt.tail))
				}
				if oneByte {
					src = iotest.OneByteReader(src)
				}
				r := NewReader(src, tt.opts...)
				for i, want := range tt.want {
					rec, err := r.Read()
					if err != want.err {
						t.Fatalf("call %d: got err %v, want %v", i, err, want.err)
					}
					if got := rec.Strings(); len(got) != len(want.row) || len(got) > 0 && !reflect.DeepEqual(got, want.row) {
						t.Fatalf("call %d: got %q, want %q", i, got, want.row)
					}
				}
			})
		}
	}
}

func TestReadBadRowsZeroAllocs(t *testing.T) {
	for name, row := range map[string]string{
		"narrow":           "a,x\"y,b\n",
		"wide":             strings.Repeat("field,", 30) + "x\"y\n",
		"wide, text after": strings.Repeat("field,", 30) + "\"x\"y\n",
	} {
		r := NewReader(strings.NewReader(strings.Repeat(row, 5000)))
		read := func() {
			if _, err := r.Read(); errorCategory(err) != "bare quote" && errorCategory(err) != "quote" {
				t.Fatalf("%s: err = %v, want a bad quote", name, err)
			}
		}
		for i := 0; i < 100; i++ { // warm up the buffers
			read()
		}
		if allocs := testing.AllocsPerRun(2000, read); allocs != 0 {
			t.Errorf("%s: got %v allocs per row, want 0", name, allocs)
		}
	}
}

func TestErrorKeepsFirstBadQuote(t *testing.T) {
	src := io.MultiReader(strings.NewReader("a\nx\"y\n\"x\"y\nb\n"), iotest.ErrReader(errors.New("read failed")))
	r := NewReader(src)
	if _, err := r.Read(); err != nil || r.Error() != nil {
		t.Fatalf("first record: err %v, Error() = %v, want nil", err, r.Error())
	}
	for i := 0; i < 4; i++ {
		_, _ = r.Read()
		if err := r.Error(); err != ErrBareQuote {
			t.Fatalf("call %d: Error() = %v, want %v", i, err, ErrBareQuote)
		}
	}
}

func TestReadAllContinuesAfterBadQuote(t *testing.T) {
	r := NewReader(strings.NewReader("a\nx\"y\nb\n"))
	for i, want := range []struct {
		row string
		err error
	}{{"a", ErrBareQuote}, {"b", nil}} {
		records, err := r.ReadAll()
		if err != want.err {
			t.Fatalf("call %d: got err %v, want %v", i, err, want.err)
		}
		if len(records) != 1 || records[0].String(0) != want.row {
			t.Fatalf("call %d: got %d records, want only %q", i, len(records), want.row)
		}
	}
}

func TestReadBadFirstRow(t *testing.T) {
	r := NewReader(strings.NewReader("a,b\"c\nd,e\nf,g\n"))
	if _, err := r.Read(); err != ErrBareQuote {
		t.Fatalf("got err %v, want %v", err, ErrBareQuote)
	}
	if got := r.FieldsPerRecord(); got != 0 {
		t.Errorf("FieldsPerRecord() after the bad row = %d, want 0", got)
	}
	for _, want := range [][]string{{"d", "e"}, {"f", "g"}} {
		rec, err := r.Read()
		if err != nil {
			t.Fatal(err)
		}
		if got := rec.Strings(); !reflect.DeepEqual(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
		if rec.IsFirst() {
			t.Errorf("record %q is marked as first, but the bad row was", want)
		}
	}
}
