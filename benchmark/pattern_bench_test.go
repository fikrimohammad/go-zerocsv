package benchmark_test

import (
	"bytes"
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"testing"

	zerocsv "github.com/fikrimohammad/go-zerocsv"
)

// rowPatterns are sequences of row sizes, repeated for as many rows as needed.
var rowPatterns = []struct {
	name    string
	sizesKB []int
}{
	{"Case1_Growing_512KB_to_524KB", []int{512, 513, 514, 515, 516, 517, 518, 519, 520, 521, 522, 523, 524}},
	{"Case2_Constant_640KB", []int{640}},
	{"Case3_Spike_3KB_3KB_640KB", []int{3, 3, 640}},
}

// patternRows returns one CSV row of each size, including its newline.
func patternRows(sizesKB []int) [][]byte {
	const prefix = "col1_val,col2_val,"
	rows := make([][]byte, len(sizesKB))
	for i, kb := range sizesKB {
		rows[i] = []byte(prefix + strings.Repeat("x", kb*1024-len(prefix)-1) + "\n")
	}
	return rows
}

// patternFields returns one field of each size.
func patternFields(sizesKB []int) []string {
	fields := make([]string, len(sizesKB))
	for i, kb := range sizesKB {
		fields[i] = strings.Repeat("x", kb*1024)
	}
	return fields
}

// rowReader reads total rows, cycling through rows.
type rowReader struct {
	rows  [][]byte
	total int
	next  int    // number of rows started
	rest  []byte // unread part of the current row
}

func (r *rowReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		if len(r.rest) == 0 {
			if r.next == r.total {
				break
			}
			r.rest = r.rows[r.next%len(r.rows)]
			r.next++
		}
		c := copy(p[n:], r.rest)
		r.rest = r.rest[c:]
		n += c
	}
	if n == 0 && len(p) > 0 {
		return 0, io.EOF
	}
	return n, nil
}

// BenchmarkReaderPattern1000 reads 1,000 rows of each pattern.
func BenchmarkReaderPattern1000(b *testing.B) {
	for _, p := range rowPatterns {
		rows := patternRows(p.sizesKB)
		b.Run(p.name+"/zerocsv_1000", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				readZerocsv(&rowReader{rows: rows, total: 1000})
			}
		})
		b.Run(p.name+"/stdlib_1000", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				readStdlib(&rowReader{rows: rows, total: 1000}, false)
			}
		})
	}
}

// BenchmarkWriterPattern1000 writes 1,000 rows of each pattern.
func BenchmarkWriterPattern1000(b *testing.B) {
	for _, p := range rowPatterns {
		fields := patternFields(p.sizesKB)
		b.Run(p.name+"/zerocsv_1000", func(b *testing.B) {
			cols := make([]zerocsv.Column, 2)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				w := zerocsv.NewWriter(io.Discard)
				for row := 0; row < 1000; row++ {
					cols[0] = zerocsv.ColumnInt(row)
					cols[1] = zerocsv.ColumnString(fields[row%len(fields)])
					if err := w.Write(cols...); err != nil {
						b.Fatal(err)
					}
				}
				if err := w.Flush(); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(p.name+"/stdlib_1000", func(b *testing.B) {
			record := make([]string, 2)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				w := csv.NewWriter(io.Discard)
				for row := 0; row < 1000; row++ {
					record[0] = strconv.Itoa(row)
					record[1] = fields[row%len(fields)]
					if err := w.Write(record); err != nil {
						b.Fatal(err)
					}
				}
				w.Flush()
				if err := w.Error(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// The tests below measure one whole pattern per run: AllocsPerRun rounds its
// average down, which would hide an allocation made only for the largest row.

func TestZeroAllocsPerRecordDuringStreaming(t *testing.T) {
	for _, p := range rowPatterns {
		t.Run(p.name, func(t *testing.T) {
			r := zerocsv.NewReader(&rowReader{rows: patternRows(p.sizesKB), total: 1000})
			readPattern := func() {
				for range p.sizesKB {
					rec, err := r.Read()
					if err != nil {
						t.Fatal(err)
					}
					if rec.Len() != 3 {
						t.Fatalf("got %d fields, want 3", rec.Len())
					}
				}
			}
			for i := 0; i < 10; i++ { // let the buffer grow
				readPattern()
			}
			if got := testing.AllocsPerRun(20, readPattern); got != 0 {
				t.Fatalf("got %v allocations per pattern, want 0", got)
			}
		})
	}
}

func TestZeroAllocsPerRecordDuringWriting(t *testing.T) {
	for _, p := range rowPatterns {
		t.Run(p.name, func(t *testing.T) {
			fields := patternFields(p.sizesKB)
			w := zerocsv.NewWriter(io.Discard)
			cols := make([]zerocsv.Column, 2)
			if got := testing.AllocsPerRun(100, func() {
				for i, f := range fields {
					cols[0] = zerocsv.ColumnInt(i)
					cols[1] = zerocsv.ColumnString(f)
					if err := w.Write(cols...); err != nil {
						t.Fatal(err)
					}
				}
			}); got != 0 {
				t.Fatalf("got %v allocations per pattern, want 0", got)
			}
		})
	}
}

func TestRowReader(t *testing.T) {
	r := &rowReader{rows: [][]byte{[]byte("a\n"), []byte("bcd\n")}, total: 3}
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, []byte("a\nbcd\na\n")) {
		t.Fatalf("got %q, %v", got, err)
	}
}
