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
// given size, continuing after errors, and returns the first difference. The
// input offset after a quote error may be behind that of std, which reads to
// the end of the bad line before it returns.
func compareReaders(r *Reader, std *csv.Reader, size int) error {
	// Every call but the last consumes at least one byte of input.
	for i := 0; i <= size; i++ {
		want, wantErr := std.Read()
		rec, err := r.Read()
		if errorCategory(err) != errorCategory(wantErr) {
			return fmt.Errorf("call %d: got err %v, want %v", i, err, wantErr)
		}
		var pe, wantPE *csv.ParseError
		if errors.As(wantErr, &wantPE) {
			if !errors.As(err, &pe) {
				return fmt.Errorf("call %d: got err %v, want a *csv.ParseError", i, err)
			}
			if pe.StartLine != wantPE.StartLine || pe.Line != wantPE.Line || pe.Column != wantPE.Column {
				return fmt.Errorf("call %d: got err %v (start line %d), want %v (start line %d)", i, err, pe.StartLine, wantErr, wantPE.StartLine)
			}
		}
		// csv.Reader has InputOffset from Go 1.19.
		if o, ok := any(std).(interface{ InputOffset() int64 }); ok {
			got, wantOffset := r.InputOffset(), o.InputOffset()
			quoteErr := errors.Is(err, ErrBareQuote) || errors.Is(err, ErrQuote)
			if got != wantOffset && (!quoteErr || got >= wantOffset) {
				return fmt.Errorf("call %d (%v): input offset %d, want %d", i, err, got, wantOffset)
			}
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
		// Field 0 again, after the others, starts FieldPos over.
		for k := 0; k <= len(want); k++ {
			f := k % len(want)
			line, col := r.FieldPos(f)
			if wantLine, wantCol := std.FieldPos(f); line != wantLine || col != wantCol {
				return fmt.Errorf("call %d: field %d of %q at %d:%d, want %d:%d", i, f, want, line, col, wantLine, wantCol)
			}
		}
	}
	return errors.New("no end of input")
}

func TestReadRecords(t *testing.T) {
	varying := []Option{WithFieldsPerRecord(-1)}
	tests := []struct {
		name  string
		input string
		opts  []Option
		want  [][]string
	}{
		{"basic", "a,b,c\n1,2,3\n", nil, [][]string{{"a", "b", "c"}, {"1", "2", "3"}}},
		{"quoting", `"comma,inside",plain` + "\n" + `"quote""inside",x` + "\n" + "\"newline\ninside\",y\n,empty\n", nil,
			[][]string{{"comma,inside", "plain"}, {`quote"inside`, "x"}, {"newline\ninside", "y"}, {"", "empty"}}},
		{"empty fields", "a,,c\n,,\n\"\",x\n", varying, [][]string{{"a", "", "c"}, {"", "", ""}, {"", "x"}}},
		{"no trailing newline", "a,b\nc,d", nil, [][]string{{"a", "b"}, {"c", "d"}}},
		{"CRLF", "a,b\r\nc,d\r\n", nil, [][]string{{"a", "b"}, {"c", "d"}}},
		{"blank lines", "a\n\nb\n\n\nc\n", nil, [][]string{{"a"}, {"b"}, {"c"}}},
		{"CRLF inside quotes", "\"a\r\nb\"\n", varying, [][]string{{"a\nb"}}},
		{"CRLF then LF", "a\r\nb\n", varying, [][]string{{"a"}, {"b"}}},
		{"bare CR kept", "a\rb\n", varying, [][]string{{"a\rb"}}},
		{"trailing CRLF", "a\r\n", varying, [][]string{{"a"}}},
		{"CR at the end dropped", "a\r", varying, [][]string{{"a"}}},
		{"only the last CR dropped", "a\rb\r", varying, [][]string{{"a\rb"}}},
		{"CR before a quote kept", "\"a\r\"\n", varying, [][]string{{"a\r"}}},
		{"empty field before CRLF", "a,\r\nb\n", varying, [][]string{{"a", ""}, {"b"}}},
		{"empty input", "", nil, nil},
		{"tab delimiter", "a\t1\tb,c\n", []Option{WithDelimiter('\t')}, [][]string{{"a", "1", "b,c"}}},
		{"lazy quotes", `a"b,c` + "\n", []Option{WithLazyQuotes()}, [][]string{{`a"b`, "c"}}},
	}
	for _, tt := range tests {
		rows, err := readAllZerocsv(t, tt.input, tt.opts...)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if !reflect.DeepEqual(rows, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, rows, tt.want)
		}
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

// readStep is the expected result of one call to Read.
type readStep struct {
	fields []string
	err    error
}

// TestReadFieldsPerRecord checks the field count in every mode, delivered in
// one read and one byte per read. No case reports an error through Error.
func TestReadFieldsPerRecord(t *testing.T) {
	abc, one23 := []string{"a", "b", "c"}, []string{"1", "2", "3"}
	tests := []struct {
		name  string
		input string
		opts  []Option
		steps []readStep // followed by io.EOF
	}{
		{"exact", "a,b,c\n1,2,3\n", []Option{WithFieldsPerRecord(3)},
			[]readStep{{abc, nil}, {one23, nil}}},
		{"mismatch continues", "a,b,c\n1,2\nx,y,z\n", []Option{WithFieldsPerRecord(3)},
			[]readStep{{abc, nil}, {[]string{"1", "2"}, ErrFieldCount}, {[]string{"x", "y", "z"}, nil}}},
		{"auto by default", "a,b\n1,2,3\n", nil,
			[]readStep{{[]string{"a", "b"}, nil}, {one23, ErrFieldCount}}},
		{"auto with 0", "a,b\n1,2,3\n", []Option{WithFieldsPerRecord(0)},
			[]readStep{{[]string{"a", "b"}, nil}, {one23, ErrFieldCount}}},
		{"disabled", "a,b,c\n1,2\nx\n", []Option{WithFieldsPerRecord(-1)},
			[]readStep{{abc, nil}, {[]string{"1", "2"}, nil}, {[]string{"x"}, nil}}},
		{"first record wrong", "a,b,c\n1,2\n", []Option{WithFieldsPerRecord(2)},
			[]readStep{{abc, ErrFieldCount}, {[]string{"1", "2"}, nil}}},
		{"blank lines are skipped", "\n\n\nx,y\n\n1,2\n\n", nil,
			[]readStep{{[]string{"x", "y"}, nil}, {[]string{"1", "2"}, nil}}},
		{"blank line does not set the count", "\na,b,c\n1,2\n", []Option{WithFieldsPerRecord(0)},
			[]readStep{{abc, nil}, {[]string{"1", "2"}, ErrFieldCount}}},
		{"quoted line break", "\"multi\nline\",x\ny,z\n", []Option{WithFieldsPerRecord(2)},
			[]readStep{{[]string{"multi\nline", "x"}, nil}, {[]string{"y", "z"}, nil}}},
		{"empty input, auto", "", nil, nil},
		{"empty input, exact", "", []Option{WithFieldsPerRecord(1)}, nil},
		{"empty input, disabled", "", []Option{WithFieldsPerRecord(-1)}, nil},
		{"error is not final", "a,b\nc\n", nil,
			[]readStep{{[]string{"a", "b"}, nil}, {[]string{"c"}, ErrFieldCount}}},
		{"lazy quotes", "a\"b,c\n1,2,3\n", []Option{WithLazyQuotes(), WithFieldsPerRecord(2)},
			[]readStep{{[]string{`a"b`, "c"}, nil}, {one23, ErrFieldCount}}},
	}
	for _, tt := range tests {
		for _, oneByte := range []bool{false, true} {
			var src io.Reader = strings.NewReader(tt.input)
			if oneByte {
				src = iotest.OneByteReader(src)
			}
			r := NewReader(src, tt.opts...)
			for i, want := range append(tt.steps, readStep{nil, io.EOF}) {
				rec, err := r.Read()
				if !errors.Is(err, want.err) || (want.err == nil && err != nil) {
					t.Fatalf("%s (one byte %v): Read(%d) error = %v, want %v", tt.name, oneByte, i, err, want.err)
				}
				if got := rec.Strings(); !reflect.DeepEqual(got, want.fields) {
					t.Fatalf("%s (one byte %v): Read(%d) = %q, want %q", tt.name, oneByte, i, got, want.fields)
				}
				if err := r.Error(); err != nil {
					t.Fatalf("%s (one byte %v): Error() = %v after Read(%d), want nil", tt.name, oneByte, err, i)
				}
			}
		}
	}
}

func TestReaderFieldsPerRecordAccessor(t *testing.T) {
	tests := []struct {
		opts          []Option
		before, after int
	}{
		{nil, 0, 2}, // learned from the first record
		{[]Option{WithFieldsPerRecord(5)}, 5, 5},
		{[]Option{WithFieldsPerRecord(-1)}, -1, -1},
	}
	for _, tt := range tests {
		r := NewReader(strings.NewReader("a,b\n"), tt.opts...)
		before := r.FieldsPerRecord()
		_, _ = r.Read()
		if after := r.FieldsPerRecord(); before != tt.before || after != tt.after {
			t.Errorf("%v: FieldsPerRecord() = %d before and %d after the read, want %d and %d", tt.opts, before, after, tt.before, tt.after)
		}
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

// FuzzReaderBuffering compares reading with any buffer size, read size and
// reading options with encoding/csv. The bits of flags turn on lazy quotes,
// trimming of leading space, '#' as the comment character, and '\t' as the
// delimiter.
func FuzzReaderBuffering(f *testing.F) {
	for i, s := range conformanceSeeds {
		f.Add([]byte(s), uint16(i), uint8(i), uint8(i))
	}
	f.Add([]byte("a,b\n"+strings.Repeat("long ", 40)+",\"q\"\"uoted\",c\n"), uint16(64), uint8(50), uint8(0))
	f.Add([]byte("#c\n a,\t\"b\"\n\u3000x\t\ty\r\n  \n"), uint16(3), uint8(2), uint8(14))
	f.Fuzz(func(t *testing.T, data []byte, bufSize uint16, readSize uint8, flags uint8) {
		std := csv.NewReader(bytes.NewReader(data))
		std.FieldsPerRecord = -1
		opts := []Option{WithFieldsPerRecord(-1), WithBufferSize(1 + int(bufSize))}
		if flags&1 != 0 {
			std.LazyQuotes = true
			opts = append(opts, WithLazyQuotes())
		}
		if flags&2 != 0 {
			std.TrimLeadingSpace = true
			opts = append(opts, WithTrimLeadingSpace())
		}
		if flags&4 != 0 {
			std.Comment = '#'
			opts = append(opts, WithComment('#'))
		}
		if flags&8 != 0 {
			std.Comma = '\t'
			opts = append(opts, WithDelimiter('\t'))
		}
		r := NewReader(&chunkedReader{data: data, step: 1 + int(readSize)}, opts...)
		if err := compareReaders(r, std, len(data)); err != nil {
			t.Fatalf("flags %04b, buffer %d, reads of %d, input %q: %v", flags&15, 1+int(bufSize), 1+int(readSize), data, err)
		}
	})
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
		if _, err := NewReader(bytes.NewReader(data)).Read(); errors.Is(err, ErrBareQuote) || errors.Is(err, ErrQuote) {
			t.Skip("only encoding/csv sets the field count from a first row with a bad quote")
		}
		if err := compareReaders(NewReader(bytes.NewReader(data)), csv.NewReader(bytes.NewReader(data)), len(data)); err != nil {
			t.Fatalf("input %q: %v", data, err)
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
					if !errors.Is(err, want.err) {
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
		if err := r.Error(); !errors.Is(err, ErrBareQuote) {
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
		if !errors.Is(err, want.err) {
			t.Fatalf("call %d: got err %v, want %v", i, err, want.err)
		}
		if len(records) != 1 || records[0].String(0) != want.row {
			t.Fatalf("call %d: got %d records, want only %q", i, len(records), want.row)
		}
	}
}

func TestReadBadFirstRow(t *testing.T) {
	r := NewReader(strings.NewReader("a,b\"c\nd,e\nf,g\n"))
	if _, err := r.Read(); !errors.Is(err, ErrBareQuote) {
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

func TestErrorValuesAreThoseOfEncodingCSV(t *testing.T) {
	tests := []struct {
		input     string
		ours, std error
	}{
		{"a\"b\n", ErrBareQuote, csv.ErrBareQuote},
		{"\"a\"b\n", ErrQuote, csv.ErrQuote},
		{"a,b\nc\n", ErrFieldCount, csv.ErrFieldCount},
	}
	for _, tt := range tests {
		r := NewReader(strings.NewReader(tt.input))
		var err error
		for err == nil {
			_, err = r.Read()
		}
		if !errors.Is(err, tt.ours) || !errors.Is(err, tt.std) {
			t.Errorf("%q: got %v, want an error that matches both %v values", tt.input, err, tt.std)
		}
	}
}

func TestInputOffset(t *testing.T) {
	tests := []struct {
		input string
		want  []int64 // after each call, up to and including io.EOF
	}{
		{"a,b\r\nc,d\r\n", []int64{5, 10, 10}},
		{"a,b\nc,x\"y\nd,e\n", []int64{4, 10, 14, 14}},
		{"a,b\n\n\nd\n", []int64{4, 8, 8}},
		{"a,b\nc,\"xy\nd,e\n", []int64{4, 14, 14}},
		{"a,b", []int64{3, 3}},
		{"", []int64{0}},
	}
	for _, tt := range tests {
		for _, oneByte := range []bool{false, true} {
			var src io.Reader = strings.NewReader(tt.input)
			if oneByte {
				src = iotest.OneByteReader(src)
			}
			r := NewReader(src, WithFieldsPerRecord(-1))
			if got := r.InputOffset(); got != 0 {
				t.Fatalf("%q: offset before reading = %d, want 0", tt.input, got)
			}
			for i, want := range tt.want {
				_, err := r.Read()
				if oneByte && (errors.Is(err, ErrBareQuote) || errors.Is(err, ErrQuote)) {
					// The end of the bad line has not been received yet.
					continue
				}
				if got := r.InputOffset(); got != want {
					t.Errorf("%q (one byte %v): offset after call %d (%v) = %d, want %d", tt.input, oneByte, i, err, got, want)
				}
			}
		}
	}
}

func TestReadCommentLines(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  [][]string
		first []bool
	}{
		{"among records", "#x\na,b\n #y\n", [][]string{{"a", "b"}, {" #y"}}, []bool{true, false}},
		{"inside a quoted field", "\"a\n#b\"\n", [][]string{{"a\n#b"}}, []bool{true}},
		{"several and at the end", "#1\n#2\r\na\n#3\n\n#4", [][]string{{"a"}}, []bool{true}},
		{"after a bad row", "x\"y\n#c\nz\n", [][]string{{"z"}}, []bool{false}},
		{"long comment", "#" + strings.Repeat("c", 10000) + "\nq\n", [][]string{{"q"}}, []bool{true}},
	}
	for _, tt := range tests {
		for _, oneByte := range []bool{false, true} {
			var src io.Reader = strings.NewReader(tt.input)
			if oneByte {
				src = iotest.OneByteReader(src)
			}
			r := NewReader(src, WithComment('#'), WithFieldsPerRecord(-1), WithBufferSize(16))
			var got [][]string
			var first []bool
			for {
				rec, err := r.Read()
				if err == io.EOF {
					break
				}
				if errors.Is(err, ErrBareQuote) {
					continue
				}
				if err != nil {
					t.Fatalf("%s: %v", tt.name, err)
				}
				got, first = append(got, rec.Strings()), append(first, rec.IsFirst())
			}
			if !reflect.DeepEqual(got, tt.want) || !reflect.DeepEqual(first, tt.first) {
				t.Errorf("%s (one byte %v): got %q, first %v; want %q, first %v", tt.name, oneByte, got, first, tt.want, tt.first)
			}
		}
	}
	rows, err := readAllZerocsv(t, "#x,y\n")
	if err != nil || !reflect.DeepEqual(rows, [][]string{{"#x", "y"}}) {
		t.Errorf("without a comment character: got %q, %v", rows, err)
	}
	for _, opts := range [][]Option{
		{WithComment(';'), WithDelimiter(';')},
		{WithComment('"')}, {WithComment('\r')}, {WithComment('\n')}, {WithComment(0x80)},
	} {
		r := NewReader(strings.NewReader("a\n"), opts...)
		for i := 0; i < 2; i++ {
			if _, err := r.Read(); err != ErrInvalidDelim {
				t.Errorf("call %d: got %v, want ErrInvalidDelim", i, err)
			}
		}
	}
}

func TestReadTrimLeadingSpace(t *testing.T) {
	tests := []struct {
		name  string
		input string
		opts  []Option
		want  [][]string
	}{
		{"spaces and a quoted field", "a,  b,\t\"c\"\n", nil, [][]string{{"a", "b", "c"}}},
		{"tab delimiter", "a\t\tb\n", []Option{WithDelimiter('\t')}, [][]string{{"a", "b"}}},
		{"empty last field", "a,   \n", nil, [][]string{{"a", ""}}},
		{"line of spaces", "   \nb\n", nil, [][]string{{""}, {"b"}}},
		{"CRLF and bare CR", "a, \r\n\rb,\r c\r\n", nil, [][]string{{"a", ""}, {"b", "c"}}},
		{"Unicode space", "a, 　b\n", nil, [][]string{{"a", "b"}}},
		{"spaces at the end", "a\n  ", nil, [][]string{{"a"}, {""}}},
		{"inner spaces kept", " a b , c \n", nil, [][]string{{"a b ", "c "}}},
	}
	for _, tt := range tests {
		for _, oneByte := range []bool{false, true} {
			var src io.Reader = strings.NewReader(tt.input)
			if oneByte {
				src = iotest.OneByteReader(src)
			}
			r := NewReader(src, append([]Option{WithTrimLeadingSpace(), WithFieldsPerRecord(-1)}, tt.opts...)...)
			var got [][]string
			for {
				rec, err := r.Read()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatalf("%s: %v", tt.name, err)
				}
				got = append(got, rec.Strings())
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s (one byte %v): got %q, want %q", tt.name, oneByte, got, tt.want)
			}
		}
	}
	r := NewReader(strings.NewReader("x, 1500.50\n"), WithTrimLeadingSpace())
	rec, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	var name string
	var amount float64
	if err := rec.Scan(&name, &amount); err != nil || name != "x" || amount != 1500.50 {
		t.Fatalf("Scan = %v, %q, %v", err, name, amount)
	}
}

func TestParseErrorPositions(t *testing.T) {
	tests := []struct {
		name, input         string
		want                error
		start, line, column int
		offset              int64
	}{
		{"bare quote", "a,b\nc,x\"y\nd,e\n", ErrBareQuote, 2, 2, 4, 10},
		{"quote in a field over two lines", "\"x\ny\"z\nd\n", ErrQuote, 1, 2, 2, 7},
		{"quote left open", "a,b\nc,\"xy\nd,e\n", ErrQuote, 2, 3, 5, 14},
		{"field count", "a,b\nc\n", ErrFieldCount, 2, 2, 1, 6},
	}
	for _, tt := range tests {
		r := NewReader(strings.NewReader(tt.input))
		var err error
		for err == nil {
			_, err = r.Read()
		}
		var pe *csv.ParseError
		if !errors.As(err, &pe) || !errors.Is(err, tt.want) {
			t.Fatalf("%s: got %v, want a *csv.ParseError with %v", tt.name, err, tt.want)
		}
		if pe.StartLine != tt.start || pe.Line != tt.line || pe.Column != tt.column {
			t.Errorf("%s: got %d, %d:%d, want %d, %d:%d", tt.name, pe.StartLine, pe.Line, pe.Column, tt.start, tt.line, tt.column)
		}
		if got := r.InputOffset(); got != tt.offset {
			t.Errorf("%s: input offset %d, want %d", tt.name, got, tt.offset)
		}
	}
}

func TestParseErrorIsReused(t *testing.T) {
	r := NewReader(strings.NewReader("a\nx\"y\nb\nz\"w\n"))
	var first *csv.ParseError
	for i := 0; i < 2; i++ {
		if _, err := r.Read(); err != nil && !errors.As(err, &first) {
			t.Fatal(err)
		}
	}
	if first == nil || first.Line != 2 {
		t.Fatalf("first error = %v, want one on line 2", first)
	}
	if _, err := r.Read(); err != nil {
		t.Fatal(err)
	}
	_, err := r.Read()
	var second *csv.ParseError
	if !errors.As(err, &second) || second != first || first.Line != 4 {
		t.Fatalf("second error %v: want the same *csv.ParseError, now on line 4", err)
	}
	var kept *csv.ParseError
	if !errors.As(r.Error(), &kept) || kept.Line != 2 || kept == first {
		t.Fatalf("Error() = %v, want a separate error on line 2", r.Error())
	}

	recs, err := NewReader(strings.NewReader("a,b\nc\nd,e\nf\n")).ReadAll()
	var pe *csv.ParseError
	if len(recs) != 2 || !errors.As(err, &pe) || pe.Line != 2 || recs[1].Error() != err {
		t.Fatalf("ReadAll = %d records, %v", len(recs), err)
	}
}

// TestRowLine checks the line on which each row starts against FieldPos of
// encoding/csv, for every read size from 1 to 64 bytes, with and without a
// comment character.
func TestRowLine(t *testing.T) {
	inputs := []string{
		"a,b\r\nc,d\r\n",
		"\"x\ny\",z\n\"p\r\nq\nr\",s\nt,u\n",
		"a\n\n\r\n\nb\n\n",
		"\"" + strings.Repeat("long\n", 30) + "\",\"q\"\"\n\",x\n" + strings.Repeat("k", 100) + "\nend\n",
		"#c\na\n#\"x\ny\"\n\"m\nn\"\n",
		"x\"y\nz\n\"bad\nq\"w\nok\n",
		"\"e\"\"\n\"\"\nf\",g\n" + strings.Repeat("\"a\nb\",", 20) + "c\nd\n",
	}
	for _, input := range inputs {
		for step := 1; step <= 128; step++ {
			comment := rune(0)
			if step > 64 {
				comment = '#'
			}
			std := csv.NewReader(strings.NewReader(input))
			std.FieldsPerRecord, std.Comment = -1, comment
			r := NewReader(&chunkedReader{data: []byte(input), step: (step-1)%64 + 1}, WithFieldsPerRecord(-1), WithComment(byte(comment)))
			for call := 0; ; call++ {
				_, wantErr := std.Read()
				_, err := r.Read()
				if errorCategory(err) != errorCategory(wantErr) {
					t.Fatalf("%q, reads of %d, call %d: got %v, want %v", input, step, call, err, wantErr)
				}
				if err != nil {
					if err == io.EOF {
						break
					}
					continue
				}
				want, _ := std.FieldPos(0)
				if got, _ := r.FieldPos(0); got != want {
					t.Fatalf("%q, reads of %d, comment %q, call %d: row starts on line %d, want %d", input, (step-1)%64+1, comment, call, got, want)
				}
			}
		}
	}
}
