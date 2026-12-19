package zerocsv

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"testing"
)

// raceEnabled is set by race_test.go.
var raceEnabled bool

// skipUnderRace skips a test of allocation counts under the race detector.
func skipUnderRace(t *testing.T) {
	t.Helper()
	if raceEnabled {
		t.Skip("allocation counts vary under the race detector")
	}
}

// marker is a byte that the inputs of the tests below do not contain.
const marker = 0xFE

// putMarkedBuffer fills a buffer of bufferPool with marker and puts it back,
// so that the next Reader or Writer on this goroutine is likely to get it.
func putMarkedBuffer() {
	b := bufferPool.Get().(*[DefaultBufferSize]byte)
	for i := range b {
		b[i] = marker
	}
	bufferPool.Put(b)
}

// readToEnd reads records from r until a final error or the end of the input,
// and returns that error or io.EOF.
func readToEnd(r *Reader) error {
	for {
		_, err := r.Read()
		switch {
		case err == nil, errors.Is(err, ErrFieldCount), errors.Is(err, ErrBareQuote), errors.Is(err, ErrQuote):
		default:
			return err
		}
	}
}

// failingSource returns its data, then err.
type failingSource struct {
	data []byte
	off  int
	err  error
}

func (s *failingSource) Read(p []byte) (int, error) {
	if s.off == len(s.data) {
		return 0, s.err
	}
	n := copy(p, s.data[s.off:])
	s.off += n
	return n, nil
}

var errSource = errors.New("source failed")

func TestReadToEndDoesNotAllocate(t *testing.T) {
	skipUnderRace(t)
	tests := []struct {
		name  string
		input string
	}{
		{"two lines", "id,name\n1,a\n"},
		{"eight fields with escaped quotes", strings.Repeat(`1,"he said ""hi""",x,"a,b",,5.5,true,"""q"""`+"\n", 50)},
		{"no final line break", "a,b\nc,d"},
		{"bad rows", "a,b\"c\nd,e\n\"x\ny\n"},
	}
	for _, tt := range tests {
		src := strings.NewReader(tt.input)
		if _, err := NewReader(src).ReadAll(); err != nil && !errors.Is(err, ErrBareQuote) {
			t.Fatal(err) // ReadAll also warms up the pools
		}
		got := testing.AllocsPerRun(1000, func() {
			src.Reset(tt.input)
			if err := readToEnd(NewReader(src)); err != io.EOF {
				t.Fatalf("%s: got %v, want io.EOF", tt.name, err)
			}
		})
		if got != 0 {
			t.Errorf("%s: %v allocations per Reader, want 0", tt.name, got)
		}
	}
}

func TestReadToFailedSourceDoesNotAllocate(t *testing.T) {
	skipUnderRace(t)
	src := &failingSource{data: []byte("a,b\nc,d\n"), err: errSource}
	if err := readToEnd(NewReader(src)); err != errSource {
		t.Fatal(err)
	}
	got := testing.AllocsPerRun(1000, func() {
		src.off = 0
		if err := readToEnd(NewReader(src)); err != errSource {
			t.Fatalf("got %v, want %v", err, errSource)
		}
	})
	if got != 0 {
		t.Errorf("%v allocations per Reader, want 0", got)
	}
}

func TestReadAllAllocatesOnlyItsResult(t *testing.T) {
	skipUnderRace(t)
	const input = "id,name\n1,a\n"
	src := strings.NewReader(input)
	if _, err := NewReader(src).ReadAll(); err != nil {
		t.Fatal(err)
	}
	got := testing.AllocsPerRun(1000, func() {
		src.Reset(input)
		if records, err := NewReader(src).ReadAll(); err != nil || len(records) != 2 {
			t.Fatalf("got %d records and %v", len(records), err)
		}
	})
	// The block that holds the text of the records and the []Record result.
	if got != 2 {
		t.Errorf("%v allocations, want 2", got)
	}
}

func TestReadAfterEndOrFinalError(t *testing.T) {
	for _, tt := range []struct {
		name string
		src  io.Reader
		want error
	}{
		{"end of input", strings.NewReader("a,b\n"), io.EOF},
		{"read error", &failingSource{data: []byte("a,b\n"), err: errSource}, errSource},
	} {
		r := NewReader(tt.src)
		if err := readToEnd(r); err != tt.want {
			t.Fatalf("%s: got %v, want %v", tt.name, err, tt.want)
		}
		allocs := testing.AllocsPerRun(3, func() {
			if rec, err := r.Read(); err != tt.want || rec.Len() != 0 {
				t.Fatalf("%s: later Read returned %d fields and %v, want %v", tt.name, rec.Len(), err, tt.want)
			}
			if _, err := r.ReadAll(); err != nil && err != tt.want {
				t.Fatalf("%s: later ReadAll returned %v", tt.name, err)
			}
		})
		if allocs != 0 && !raceEnabled {
			t.Errorf("%s: later calls allocated %v times, want 0", tt.name, allocs)
		}
	}
}

// TestReusedMemoryHoldsNoEarlierInput reads inputs into buffers that are full
// of marker bytes, so a read past the end of the data would show them.
func TestReusedMemoryHoldsNoEarlierInput(t *testing.T) {
	inputs := []string{"a,b\nc,d", "a,b\"c\nd,e\n\"x\ny\n", "\"abc", "a,\"b\"\"c\"\r\n", "x"}
	for i := range parityReadTests {
		tt := &parityReadTests[i]
		if tt.skipReason() == "" && tt.Comma == 0 && !tt.LazyQuotes {
			_, _, input := parityPositions(tt.Input)
			inputs = append(inputs, input)
		}
	}
	marked := 0
	for _, input := range inputs {
		if strings.IndexByte(input, marker) >= 0 {
			continue
		}
		for _, wrap := range []func(io.Reader) io.Reader{
			func(r io.Reader) io.Reader { return r },
			func(r io.Reader) io.Reader { return &chunkedReader{data: []byte(input), step: 3} },
		} {
			putMarkedBuffer()
			r := NewReader(wrap(strings.NewReader(input)), WithFieldsPerRecord(-1))
			if err := r.fill(); err != nil {
				t.Fatal(err)
			}
			if r.end < len(r.buf) && r.buf[len(r.buf)-1] == marker {
				marked++
			}
			std := csv.NewReader(strings.NewReader(input))
			std.FieldsPerRecord = -1
			if err := compareReaders(r, std, len(input)); err != nil {
				t.Errorf("input %q: %v", input, err)
			}
		}
	}
	if marked == 0 && !raceEnabled {
		t.Fatal("no Reader got a marked buffer")
	}
}

func TestReadAllRecordsSurviveReuse(t *testing.T) {
	const input = "id,name,note\n1,Jane,\"a \"\"b\"\"\"\n2,Bob,\n"
	records, err := NewReader(strings.NewReader(input)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var want [][]string
	for _, rec := range records {
		want = append(want, rec.Strings())
	}
	other := strings.Repeat("xxxxxxxxxx,yyyyyyyyyy,zzzzzzzzzz\n", 50)
	for i := 0; i < 100; i++ {
		putMarkedBuffer()
		if err := readToEnd(NewReader(strings.NewReader(other))); err != io.EOF {
			t.Fatal(err)
		}
		w := NewWriter(io.Discard)
		if err := w.Write(ColumnString(other[:40]), ColumnInt(i)); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	for i, rec := range records {
		if got := rec.Strings(); strings.Join(got, "|") != strings.Join(want[i], "|") {
			t.Fatalf("record %d is %q after reuse, want %q", i, got, want[i])
		}
	}
}

func TestStoppedReaderKeepsLastRecord(t *testing.T) {
	r := NewReader(strings.NewReader("a,b\nc,d\ne,f\n"))
	if _, err := r.Read(); err != nil {
		t.Fatal(err)
	}
	rec, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	other := strings.Repeat("xxxxxxxxxx,yyyyyyyyyy\n", 50)
	for i := 0; i < 100; i++ {
		if err := readToEnd(NewReader(strings.NewReader(other))); err != io.EOF {
			t.Fatal(err)
		}
	}
	if got := rec.Strings(); len(got) != 2 || got[0] != "c" || got[1] != "d" {
		t.Fatalf("last record is %q, want [c d]", got)
	}
}

// TestFieldScannerCopiesToKeep shows how a FieldScanner keeps a field: by
// copying it.
func TestFieldScannerCopiesToKeep(t *testing.T) {
	var kept keptField
	r := NewReader(strings.NewReader("hello\n"))
	rec, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if err := readToEnd(r); err != io.EOF {
		t.Fatal(err)
	}
	if err := readToEnd(NewReader(strings.NewReader("xxxxx\n"))); err != io.EOF {
		t.Fatal(err)
	}
	if !bytes.Equal(kept, []byte("hello")) {
		t.Fatalf("kept %q, want hello", kept)
	}
}

type keptField []byte

func (k *keptField) ScanCSV(field []byte) error {
	*k = append((*k)[:0], field...)
	return nil
}
