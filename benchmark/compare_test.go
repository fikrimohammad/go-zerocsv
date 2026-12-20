package benchmark_test

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"text/tabwriter"

	zerocsv "github.com/fikrimohammad/go-zerocsv"
)

var compareRounds = flag.Int("compare", 0, "number of rounds for TestCompare; 0 skips it")

// compareCase is a named comparison. build creates its data.
type compareCase struct {
	name  string
	build func() work
}

// work is the same work done by both libraries. Each function processes size
// bytes of CSV and returns the number of records without an error.
type work struct {
	size    int
	stdlib  func() int
	zerocsv func() int
}

// input is CSV text made of repeated rows.
type input struct {
	name string
	rows string // one or more rows
	crlf bool   // write "\r\n" line endings
	lazy bool   // read with lazy quotes; not written
	bad  bool   // has malformed or blank rows; not written
	once bool   // not repeated

	comment byte // read with this comment character; not written
	trim    bool // read with leading space trimmed; not written
}

// realisticRow has text, numbers, a quoted field, a date, a bool and an empty
// field.
const realisticRow = "10293,Jane Doe,jane.doe@example.com,\"Jl. Sudirman 12, Jakarta\",2026-12-17T10:11:12Z,199.50,true,\n"

// repeatField returns one row with n equal fields.
func repeatField(field string, n int) string {
	return strings.Repeat(field+",", n-1) + field + "\n"
}

var inputs = []input{
	{name: "realistic", rows: realisticRow},
	{name: "empty_fields", rows: repeatField("", 10)},
	{name: "1B_fields", rows: repeatField("7", 10)},
	{name: "4B_fields", rows: repeatField("1234", 10)},
	{name: "8B_fields", rows: repeatField("12345678", 10)},
	{name: "20B_fields", rows: repeatField(strings.Repeat("k", 20), 10)},
	{name: "40B_fields", rows: repeatField(strings.Repeat("k", 40), 10)},
	{name: "100B_fields", rows: repeatField(strings.Repeat("k", 100), 10)},
	{name: "300B_fields", rows: repeatField(strings.Repeat("k", 300), 10)},
	{name: "1KB_fields", rows: repeatField(strings.Repeat("k", 1<<10), 10)},
	{name: "10KB_fields", rows: repeatField(strings.Repeat("k", 10<<10), 4)},
	{name: "64KB_fields", rows: repeatField(strings.Repeat("k", 64<<10), 4)},
	{name: "1MB_fields", rows: repeatField(strings.Repeat("k", 1<<20), 2)},
	{name: "quoted_1B", rows: repeatField(`","`, 10)},
	{name: "quoted_3B", rows: repeatField(`"a,c"`, 10)},
	{name: "quoted_20B", rows: repeatField(`"hello, quoted field"`, 10)},
	{name: "quoted_300B", rows: repeatField(`"`+strings.Repeat("hi, ", 75)+`"`, 10)},
	{name: "quoted_64KB", rows: repeatField(`"`+strings.Repeat("hi, ", 16<<10)+`"`, 4)},
	{name: "one_column_3B", rows: "abc\n"},
	{name: "one_column_40B", rows: strings.Repeat("k", 40) + "\n"},
	{name: "500_columns", rows: repeatField("12345", 500)},
	{name: "crlf", rows: strings.Repeat("12345678,", 9) + "12345678\r\n", crlf: true},
	{name: "line_breaks", rows: repeatField("\"line one\nline two\nline three\"", 5)},
	{name: "escaped_quotes", rows: repeatField(`"he said ""hi"" to me"`, 10)},
	{name: "only_quotes", rows: repeatField(`"`+strings.Repeat(`""`, 20)+`"`, 5)},
	{name: "json", rows: `12345,"{""id"":12345,""name"":""some user"",""tags"":[""a"",""b""],""note"":""hello world""}",true` + "\n"},
	{name: "two_line_file", rows: "id,name\n1,a\n", once: true},
	{name: "lazy_quotes", rows: repeatField(`5" pipe`, 10), lazy: true},
	{name: "bad_rows", rows: "a,b\"c,d\ngood,row,x\n", bad: true},
	{name: "blank_lines", rows: "a,b,c\n\n\n", bad: true},
	{name: "comments", rows: "# exported 2026-12-17\n" + realisticRow, comment: '#'},
	{name: "trim_space", rows: "10293, Jane Doe, jane.doe@example.com, \"Jl. Sudirman 12, Jakarta\", 2026-12-17T10:11:12Z,\t199.50, true, \n", trim: true},
	{name: "crlf_line_breaks", rows: strings.ReplaceAll(repeatField("\"line one\nline two\nline three\"", 5), "\n", "\r\n"), crlf: true},
}

// text returns at least 256 KB of rows, and at least 8 repetitions.
func (in input) text() []byte {
	if in.once {
		return []byte(in.rows)
	}
	n := 256<<10/len(in.rows) + 1
	if n < 8 {
		n = 8
	}
	return []byte(strings.Repeat(in.rows, n))
}

func readCases() []compareCase {
	var cases []compareCase
	for _, in := range inputs {
		in := in
		cases = append(cases, compareCase{"read/" + in.name, func() work { return readWork(in) }})
	}
	return append(cases, compareCase{"read/ReadAll", readAllWork}, compareCase{"read/typed_values", scanWork},
		compareCase{"read/field_positions", fieldPosWork})
}

// positionSink keeps the field positions read by fieldPosWork.
var positionSink int

// fieldPosWork reads realistic rows with a quoted line break and gets the
// position of every field.
func fieldPosWork() work {
	data := []byte(strings.Repeat(realisticRow+"7,\"two\nlines\",x\n", 2500))
	return work{
		size: len(data),
		stdlib: func() int {
			r := csv.NewReader(bytes.NewReader(data))
			r.ReuseRecord, r.FieldsPerRecord = true, -1
			n := 0
			for {
				record, err := r.Read()
				if err == io.EOF {
					return n
				}
				check(err)
				for i := range record {
					line, column := r.FieldPos(i)
					positionSink += line + column
				}
				n++
			}
		},
		zerocsv: func() int {
			r := zerocsv.NewReader(bytes.NewReader(data), zerocsv.WithFieldsPerRecord(-1))
			n := 0
			for {
				record, err := r.Read()
				if err == io.EOF {
					return n
				}
				check(err)
				for i := 0; i < record.Len(); i++ {
					line, column := r.FieldPos(i)
					positionSink += line + column
				}
				n++
			}
		},
	}
}

func readWork(in input) work {
	data := in.text()
	return work{
		size: len(data),
		stdlib: func() int {
			r := csv.NewReader(bytes.NewReader(data))
			r.ReuseRecord, r.LazyQuotes, r.FieldsPerRecord = true, in.lazy, -1
			r.Comment, r.TrimLeadingSpace = rune(in.comment), in.trim
			n := 0
			for {
				_, err := r.Read()
				if err == io.EOF {
					return n
				}
				if err == nil {
					n++
				}
			}
		},
		zerocsv: func() int {
			opts := append(make([]zerocsv.Option, 0, 4), zerocsv.WithFieldsPerRecord(-1))
			if in.lazy {
				opts = append(opts, zerocsv.WithLazyQuotes())
			}
			if in.comment != 0 {
				opts = append(opts, zerocsv.WithComment(in.comment))
			}
			if in.trim {
				opts = append(opts, zerocsv.WithTrimLeadingSpace())
			}
			r := zerocsv.NewReader(bytes.NewReader(data), opts...)
			n := 0
			for {
				_, err := r.Read()
				if err == io.EOF {
					return n
				}
				if err == nil {
					n++
				}
			}
		},
	}
}

func readAllWork() work {
	data := []byte(strings.Repeat(realisticRow, 2500))
	return work{
		size: len(data),
		stdlib: func() int {
			records, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
			check(err)
			return len(records)
		},
		zerocsv: func() int {
			records, err := zerocsv.NewReader(bytes.NewReader(data)).ReadAll()
			check(err)
			return len(records)
		},
	}
}

func scanWork() work {
	data := []byte(strings.Repeat("12345,some user,98765432,199.25,true\n", 7000))
	return work{
		size: len(data),
		stdlib: func() int {
			r := csv.NewReader(bytes.NewReader(data))
			r.ReuseRecord = true
			var (
				id, views int64
				name      string
				price     float64
				active    bool
			)
			for n := 0; ; n++ {
				rec, err := r.Read()
				if err == io.EOF {
					_ = name
					return n
				}
				check(err)
				id, err = strconv.ParseInt(rec[0], 10, 64)
				check(err)
				name = rec[1]
				views, err = strconv.ParseInt(rec[2], 10, 64)
				check(err)
				price, err = strconv.ParseFloat(rec[3], 64)
				check(err)
				active, err = strconv.ParseBool(rec[4])
				check(err)
				_, _, _, _ = id, views, price, active
			}
		},
		zerocsv: func() int {
			r := zerocsv.NewReader(bytes.NewReader(data))
			var (
				id, views int64
				name      []byte
				price     float64
				active    bool
			)
			for n := 0; ; n++ {
				rec, err := r.Read()
				if err == io.EOF {
					return n
				}
				check(err)
				check(rec.Scan(&id, &name, &views, &price, &active))
			}
		},
	}
}

func writeCases(out io.Writer) []compareCase {
	var cases []compareCase
	for _, in := range inputs {
		if in.lazy || in.bad || in.comment != 0 || in.trim {
			continue
		}
		in := in
		cases = append(cases, compareCase{"write/" + in.name, func() work { return writeWork(in, out) }})
	}
	// Cases that write to a *bufio.Writer.
	for _, in := range inputs {
		if in.name == "realistic" || in.name == "one_column_3B" {
			in := in
			cases = append(cases, compareCase{"write/" + in.name + "_bufio", func() work {
				return writeWork(in, bufio.NewWriter(out))
			}})
		}
	}
	return append(cases, compareCase{"write/typed_values", func() work { return typedWriteWork(out) }})
}

func writeWork(in input, out io.Writer) work {
	data := in.text()
	records, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	check(err)
	rows := make([][]zerocsv.Column, len(records))
	for i, rec := range records {
		for _, f := range rec {
			rows[i] = append(rows[i], zerocsv.ColumnString(f))
		}
	}
	return work{
		size: len(data),
		stdlib: func() int {
			w := csv.NewWriter(out)
			w.UseCRLF = in.crlf
			for _, rec := range records {
				check(w.Write(rec))
			}
			w.Flush()
			check(w.Error())
			return len(records)
		},
		zerocsv: func() int {
			var opts []zerocsv.Option
			if in.crlf {
				opts = append(opts, zerocsv.WithCRLF())
			}
			w := zerocsv.NewWriter(out, opts...)
			for _, row := range rows {
				check(w.Write(row...))
			}
			check(w.Flush())
			return len(rows)
		},
	}
}

func typedWriteWork(out io.Writer) work {
	const rows = 7000
	return work{
		size: rows * len("12345,some user,98765432,199.25,true\n"),
		stdlib: func() int {
			w := csv.NewWriter(out)
			rec := make([]string, 5)
			for i := 0; i < rows; i++ {
				rec[0] = strconv.Itoa(12345 + i)
				rec[1] = "some user"
				rec[2] = strconv.Itoa(98765432 + i)
				rec[3] = strconv.FormatFloat(199.25, 'f', -1, 64)
				rec[4] = strconv.FormatBool(true)
				check(w.Write(rec))
			}
			w.Flush()
			check(w.Error())
			return rows
		},
		zerocsv: func() int {
			w := zerocsv.NewWriter(out)
			row := make([]zerocsv.Column, 5)
			for i := 0; i < rows; i++ {
				row[0] = zerocsv.ColumnInt(12345 + i)
				row[1] = zerocsv.ColumnString("some user")
				row[2] = zerocsv.ColumnInt(98765432 + i)
				row[3] = zerocsv.ColumnFloat64(199.25)
				row[4] = zerocsv.ColumnBool(true)
				check(w.Write(row...))
			}
			check(w.Flush())
			return rows
		},
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

// bench returns a benchmark that calls f for size bytes of CSV per iteration.
func bench(size int, f func() int) func(b *testing.B) {
	return func(b *testing.B) {
		b.SetBytes(int64(size))
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			f()
		}
	}
}

// BenchmarkCompare runs every case as a standard benchmark. It builds the data
// of a case only if -bench selects the case.
func BenchmarkCompare(b *testing.B) {
	for _, c := range append(readCases(), writeCases(io.Discard)...) {
		c := c
		b.Run(c.name, func(b *testing.B) {
			w := c.build()
			b.Run("stdlib", bench(w.size, w.stdlib))
			b.Run("zerocsv", bench(w.size, w.zerocsv))
		})
	}
}

// TestCompare measures every case with both libraries in turn and prints the
// median throughput of each. Run with:
//
//	go test ./benchmark -run 'TestCompare$' -v -compare 10 -benchtime 200ms -timeout 0
//
// The -run pattern can select single cases, as in 'TestCompare$/write/json'.
func TestCompare(t *testing.T) {
	if *compareRounds <= 0 {
		t.Skip("use -compare to set the number of rounds")
	}
	var results []result
	for _, c := range append(readCases(), writeCases(io.Discard)...) {
		c := c
		t.Run(c.name, func(t *testing.T) {
			w := c.build()
			r := result{name: c.name}
			for i := 0; i < *compareRounds; i++ {
				std := testing.Benchmark(bench(w.size, w.stdlib))
				zero := testing.Benchmark(bench(w.size, w.zerocsv))
				r.stdlib = append(r.stdlib, megabytesPerSecond(std))
				r.zerocsv = append(r.zerocsv, megabytesPerSecond(zero))
				r.stdlibAllocs, r.zerocsvAllocs = std.AllocsPerOp(), zero.AllocsPerOp()
				r.stdlibBytes, r.zerocsvBytes = std.AllocedBytesPerOp(), zero.AllocedBytesPerOp()
			}
			results = append(results, r)
		})
	}
	printResults(os.Stdout, results)
}

// result holds the throughput of each round in MB/s, and the number and total
// size of the allocations for the whole input.
type result struct {
	name                        string
	stdlib, zerocsv             []float64
	stdlibAllocs, zerocsvAllocs int64
	stdlibBytes, zerocsvBytes   int64
}

func megabytesPerSecond(r testing.BenchmarkResult) float64 {
	return float64(r.Bytes) * float64(r.N) / 1e6 / r.T.Seconds()
}

func median(values []float64) float64 {
	s := append([]float64(nil), values...)
	sort.Float64s(s)
	return (s[(len(s)-1)/2] + s[len(s)/2]) / 2
}

func printResults(out io.Writer, results []result) {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.AlignRight)
	_, _ = fmt.Fprintln(tw, "case\tstdlib MB/s\tzerocsv MB/s\tratio\tstdlib allocs\tzerocsv allocs\tstdlib KB\tzerocsv KB\t")
	slower := 0
	for _, r := range results {
		std, zero := median(r.stdlib), median(r.zerocsv)
		note := ""
		if zero < std {
			slower++
			note = "  slower"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%.0f\t%.0f\t%.2fx\t%d\t%d\t%.1f\t%.1f\t%s\n",
			r.name, std, zero, zero/std, r.stdlibAllocs, r.zerocsvAllocs,
			float64(r.stdlibBytes)/1024, float64(r.zerocsvBytes)/1024, note)
	}
	_ = tw.Flush()
	_, _ = fmt.Fprintf(out, "slower than encoding/csv: %d of %d cases\n", slower, len(results))
}

func TestPrintResults(t *testing.T) {
	var out strings.Builder
	printResults(&out, []result{
		{name: "odd", stdlib: []float64{300, 100, 200}, zerocsv: []float64{900, 500, 100}, stdlibAllocs: 7, zerocsvBytes: 1536},
		{name: "even", stdlib: []float64{400, 100, 200, 300}, zerocsv: []float64{100, 200, 100, 100}, zerocsvAllocs: 3},
		{name: "equal", stdlib: []float64{50}, zerocsv: []float64{50}},
	})
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{
		"odd 200 500 2.50x 7 0 0.0 1.5",
		"even 250 100 0.40x 0 3 0.0 0.0 slower",
		"equal 50 50 1.00x 0 0 0.0 0.0",
		"slower than encoding/csv: 1 of 3 cases",
	}
	if len(lines) != len(want)+1 {
		t.Fatalf("got %d lines, want %d:\n%s", len(lines), len(want)+1, out.String())
	}
	for i, w := range want {
		if got := strings.Join(strings.Fields(lines[i+1]), " "); got != w {
			t.Errorf("line %d: got %q, want %q", i+1, got, w)
		}
	}
}

// TestCompareCases checks that both libraries do the same work in every case.
func TestCompareCases(t *testing.T) {
	for _, c := range readCases() {
		w := c.build()
		if std, zero := w.stdlib(), w.zerocsv(); std != zero || std == 0 {
			t.Errorf("%s: encoding/csv read %d records, zerocsv %d", c.name, std, zero)
		}
	}
	var out bytes.Buffer
	for _, c := range writeCases(&out) {
		w := c.build()
		out.Reset()
		w.stdlib()
		std := append([]byte(nil), out.Bytes()...)
		out.Reset()
		w.zerocsv()
		if !bytes.Equal(std, out.Bytes()) {
			t.Errorf("%s: the outputs differ", c.name)
		}
		if len(std) != w.size {
			t.Errorf("%s: size is %d, but %d bytes were written", c.name, w.size, len(std))
		}
	}
}
