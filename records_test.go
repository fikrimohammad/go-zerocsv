package zerocsv

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestReadAllAndScan(t *testing.T) {
	input := "id,name,score,active\n1,alice,3.14,true\n2,bob,2.5,false\n"
	records, err := NewReader(strings.NewReader(input)).ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("got %d records, want 3", len(records))
	}

	if !records[0].IsFirst() {
		t.Fatal("first record: IsFirst = false, want true")
	}
	var h1, h2, h3, h4 string
	if err := records[0].Scan(&h1, &h2, &h3, &h4); err != nil {
		t.Fatalf("Scan header: %v", err)
	}
	if h1 != "id" || h2 != "name" || h3 != "score" || h4 != "active" {
		t.Fatalf("header = %q/%q/%q/%q", h1, h2, h3, h4)
	}

	for i, rec := range records[1:] {
		if rec.IsFirst() {
			t.Fatalf("data row %d: IsFirst = true, want false", i)
		}
		var id int
		var name string
		var score float64
		var active bool
		if err := rec.Scan(&id, &name, &score, &active); err != nil {
			t.Fatalf("Scan row %d: %v", i, err)
		}
		if i == 0 {
			if id != 1 || name != "alice" || score != 3.14 || active != true {
				t.Fatalf("row 1 = %d/%q/%f/%t", id, name, score, active)
			}
		} else {
			if id != 2 || name != "bob" || score != 2.5 || active != false {
				t.Fatalf("row 2 = %d/%q/%f/%t", id, name, score, active)
			}
		}
	}
}

func TestReadAllScanAllPrimitiveTypes(t *testing.T) {
	input := "s,by,bs,i,i8,i16,i32,i64,u,u8,u16,u32,u64,p,f32,f64,b\n" +
		"x,\"\",bytes,7,-8,300,-70000,5000000000,9,200,60000,4000000000,123,456,1.5,2.25,true\n"
	records, err := NewReader(strings.NewReader(input)).ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("got %d records, want 2", len(records))
	}
	var (
		s, by string
		bs    []byte
		i     int
		i8    int8
		i16   int16
		i32   int32
		i64   int64
		u     uint
		u8    uint8
		u16   uint16
		u32   uint32
		u64   uint64
		p     uintptr
		f32   float32
		f64   float64
		b     bool
	)
	if err := records[1].Scan(&s, &by, &bs, &i, &i8, &i16, &i32, &i64, &u, &u8, &u16, &u32, &u64, &p, &f32, &f64, &b); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if s != "x" || by != "" || string(bs) != "bytes" {
		t.Fatalf("strings: %q %q %q", s, by, bs)
	}
	if i != 7 || i8 != -8 || i16 != 300 || i32 != -70000 || i64 != 5e9 {
		t.Fatalf("ints: %d %d %d %d %d", i, i8, i16, i32, i64)
	}
	if u != 9 || u8 != 200 || u16 != 60000 || u32 != 4e9 || u64 != 123 || p != 456 {
		t.Fatalf("uints: %d %d %d %d %d %d", u, u8, u16, u32, u64, p)
	}
	if f32 != 1.5 || f64 != 2.25 {
		t.Fatalf("floats: %v %v", f32, f64)
	}
	if b != true {
		t.Fatalf("bool: %v", b)
	}
}

func TestRecordAccessors(t *testing.T) {
	r := NewReader(strings.NewReader("alpha,beta,gamma\n"))
	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if rec.Len() != 3 {
		t.Fatalf("Len() = %d, want 3", rec.Len())
	}
	if got := rec.String(0); got != "alpha" {
		t.Fatalf("String(0) = %q, want alpha", got)
	}
	if got := rec.String(2); got != "gamma" {
		t.Fatalf("String(2) = %q, want gamma", got)
	}
	buf := make([]byte, 0, 16)
	buf = rec.Bytes(1, buf)
	if string(buf) != "beta" {
		t.Fatalf("Bytes(1) = %q, want beta", string(buf))
	}
	if want := []string{"alpha", "beta", "gamma"}; !reflect.DeepEqual(rec.Strings(), want) {
		t.Fatalf("Strings() = %q, want %q", rec.Strings(), want)
	}
	for _, i := range []int{-1, 3} {
		if got := rec.String(i); got != "" {
			t.Errorf("String(%d) = %q, want empty", i, got)
		}
		if got := rec.Bytes(i, []byte("old")); len(got) != 0 || cap(got) != 3 {
			t.Errorf("Bytes(%d) = %q with capacity %d, want the empty dst", i, got, cap(got))
		}
	}
}

func TestRecordScanNilPointers(t *testing.T) {
	r := NewReader(strings.NewReader("1,alice,3.14\n"))
	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}

	var nilInt *int
	var nilStr *string
	var nilFloat *float64

	// Each nil pointer returns an error.
	if err := rec.Scan(nilInt, &nilStr, &nilFloat); err == nil {
		t.Fatal("Scan with nil *int destination: want error, got nil")
	}
	if err := rec.Scan(nil, nil, nil); err == nil {
		t.Fatal("Scan with untyped nil destinations: want error, got nil")
	}
}

func TestScanDestCountMismatch(t *testing.T) {
	records, _ := NewReader(strings.NewReader("a,b\n1,2\n")).ReadAll()
	var a, b, c string
	err := records[1].Scan(&a, &b, &c)
	if err == nil {
		t.Fatal("Scan with 3 dests for 2 fields: want error")
	}
	if !strings.Contains(err.Error(), "got 3 destinations") {
		t.Fatalf("error = %v, want destination-count error", err)
	}
}

func TestScanParseErrors(t *testing.T) {
	records, _ := NewReader(strings.NewReader("1,bad,c\n")).ReadAll()
	var i int
	var f float64
	if err := records[0].Scan(&i, &f); err == nil {
		t.Fatal("Scan of bad dest count: want error")
	}
	var f2 float64
	var s string
	if err := records[0].Scan(&i, &f2, &s); err == nil {
		t.Fatal("Scan of bad float: want error")
	}
}

func TestReadAllEmptyInput(t *testing.T) {
	records, err := NewReader(strings.NewReader("")).ReadAll()
	if err != nil {
		t.Fatalf("ReadAll empty: %v", err)
	}
	if records != nil {
		t.Fatalf("ReadAll empty: got %v, want nil", records)
	}
}

func TestReadAllFatalError(t *testing.T) {
	_, err := NewReader(strings.NewReader("a\nb\"c\n")).ReadAll()
	if !errors.Is(err, ErrBareQuote) {
		t.Fatalf("ReadAll = %v, want ErrBareQuote", err)
	}
}

func TestReadAllFieldCountStopsAtError(t *testing.T) {
	input := "a,b\n1,2\n3\nx,y\n"
	records, err := NewReader(strings.NewReader(input), WithFieldsPerRecord(2)).ReadAll()
	if !errors.Is(err, ErrFieldCount) {
		t.Fatalf("ReadAll error = %v, want ErrFieldCount", err)
	}
	// ReadAll stops at the mismatched record and includes it.
	if len(records) != 3 {
		t.Fatalf("got %d records, want 3 (including the mismatched record)", len(records))
	}
}

func TestReadFieldCountReturnsRecordAndError(t *testing.T) {
	input := "a,b\n1,2\nx\ny,z\n"
	r := NewReader(strings.NewReader(input), WithFieldsPerRecord(2))

	rec0, err := r.Read()
	if err != nil {
		t.Fatalf("Read(0): %v", err)
	}
	if got := rec0.Strings(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("rec0 = %q, want [a b]", got)
	}

	rec1, err := r.Read()
	if err != nil {
		t.Fatalf("Read(1): %v", err)
	}
	if got := rec1.Strings(); !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("rec1 = %q, want [1 2]", got)
	}

	rec2, err := r.Read()
	if !errors.Is(err, ErrFieldCount) {
		t.Fatalf("Read(2) error = %v, want ErrFieldCount", err)
	}
	if got := rec2.Strings(); !reflect.DeepEqual(got, []string{"x"}) {
		t.Fatalf("rec2 = %q, want [x]", got)
	}
	if !errors.Is(rec2.Error(), ErrFieldCount) {
		t.Fatalf("rec2.Error() = %v, want ErrFieldCount", rec2.Error())
	}

	rec3, err := r.Read()
	if err != nil {
		t.Fatalf("Read(3): %v", err)
	}
	if got := rec3.Strings(); !reflect.DeepEqual(got, []string{"y", "z"}) {
		t.Fatalf("rec3 = %q, want [y z]", got)
	}

	_, err = r.Read()
	if err != io.EOF {
		t.Fatalf("Read(4) past EOF = %v, want io.EOF", err)
	}
}

func TestReadAllThenReadContinues(t *testing.T) {
	r := NewReader(strings.NewReader("a\nb\nc\n"))
	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if rec.String(0) != "a" {
		t.Fatalf("first record = %q, want a", rec.String(0))
	}
	rest, err := r.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(rest) != 2 {
		t.Fatalf("got %d remaining records, want 2", len(rest))
	}
	if rest[0].String(0) != "b" || rest[1].String(0) != "c" {
		t.Fatalf("remaining = %q/%q, want b/c", rest[0].String(0), rest[1].String(0))
	}
}

type testCustomDate struct {
	year  int
	month int
	day   int
}

func (d *testCustomDate) ScanCSV(field []byte) error {
	parts := strings.Split(string(field), "-")
	if len(parts) != 3 {
		return errors.New("invalid date format")
	}
	_, _ = fmt.Sscanf(string(field), "%d-%d-%d", &d.year, &d.month, &d.day)
	return nil
}

func TestScanFieldScanner(t *testing.T) {
	input := "2026-08-18,hello\n"
	records, err := NewReader(strings.NewReader(input)).ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}

	var d testCustomDate
	var txt string
	if err := records[0].Scan(&d, &txt); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if d.year != 2026 || d.month != 8 || d.day != 18 {
		t.Fatalf("d = %+v, want 2026-08-18", d)
	}
	if txt != "hello" {
		t.Fatalf("txt = %q, want hello", txt)
	}

	var nilScanner *testCustomDate
	if err := records[0].Scan(nilScanner, &txt); !errors.Is(err, ErrNilDestinationPointer) {
		t.Fatalf("Scan with nil FieldScanner: got error %v, want ErrNilDestinationPointer", err)
	}
}

func TestRecordScanEmptyRecordAndNilDestinations(t *testing.T) {
	var emptyRec Record
	var s string
	if err := emptyRec.Scan(&s); !errors.Is(err, ErrEmptyRecord) {
		t.Fatalf("emptyRec.Scan: got %v, want ErrEmptyRecord", err)
	}

	r := NewReader(strings.NewReader("a,b\n"))
	rec, err := r.Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if err := rec.Scan(nil, &s); !errors.Is(err, ErrNilDestination) {
		t.Fatalf("rec.Scan(nil, ...): got %v, want ErrNilDestination", err)
	}

	var nilStr *string
	if err := rec.Scan(nilStr, &s); !errors.Is(err, ErrNilDestinationPointer) {
		t.Fatalf("rec.Scan(nilStr, ...): got %v, want ErrNilDestinationPointer", err)
	}
}

func TestReadAllRoundTripWithWriter(t *testing.T) {
	rows := [][]Column{
		{ColumnString("id"), ColumnString("name"), ColumnString("score"), ColumnString("active")},
		{ColumnInt(1), ColumnString("alice"), ColumnFloat64(3.14), ColumnBool(true)},
		{ColumnInt(2), ColumnString("bob"), ColumnFloat64(2.5), ColumnBool(false)},
	}
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.WriteAll(rows); err != nil {
		t.Fatalf("WriteAll: %v", err)
	}

	records, err := NewReader(bytes.NewReader(buf.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("got %d records, want 3", len(records))
	}
	var id int
	var name string
	var score float64
	var active bool
	if err := records[1].Scan(&id, &name, &score, &active); err != nil {
		t.Fatalf("Scan row 1: %v", err)
	}
	if id != 1 || name != "alice" || score != 3.14 || active != true {
		t.Fatalf("row 1 = %d/%q/%f/%t", id, name, score, active)
	}
}

func FuzzRecordsConformance(f *testing.F) {
	for _, s := range conformanceSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		putMarkedBuffer() // bytes left in reused memory must not show
		records, err := NewReader(bytes.NewReader(data), WithFieldsPerRecord(-1)).ReadAll()
		var rows [][]string
		for _, rec := range records {
			rows = append(rows, rec.Strings())
		}
		want, wantErr := readAllStdlib(string(data))
		if errorCategory(err) != errorCategory(wantErr) || !reflect.DeepEqual(rows, want) {
			t.Fatalf("input %q: got %q, %v, want %q, %v", data, rows, err, want, wantErr)
		}
	})
}

// appendingScanner keeps the field and appends to it.
type appendingScanner struct{ field []byte }

func (a *appendingScanner) ScanCSV(field []byte) error {
	a.field = append(field, "XXXX"...)
	return nil
}

func TestReadAllRecordsStayValid(t *testing.T) {
	var in strings.Builder
	var want [][]string
	for i := 0; i < 3000; i++ {
		row := []string{strconv.Itoa(i), "", strings.Repeat("x", i%50), `a "quoted" one`}
		if i%500 == 0 {
			row[2] = strings.Repeat("long", 20000) // larger than a block
		}
		want = append(want, row)
		fmt.Fprintf(&in, "%s,,%s,\"a \"\"quoted\"\" one\"\n", row[0], row[2])
		if i == 1499 {
			in.WriteString("bad\"row\n")
		}
	}

	r := NewReader(strings.NewReader(in.String()))
	first, err := r.ReadAll()
	if !errors.Is(err, ErrBareQuote) {
		t.Fatalf("first ReadAll() = %v, want %v", err, ErrBareQuote)
	}
	second, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	records := append(first, second...)
	for i := range records {
		var dst [4]appendingScanner
		if err := records[i].Scan(&dst[0], &dst[1], &dst[2], &dst[3]); err != nil {
			t.Fatal(err)
		}
	}
	if len(records) != len(want) {
		t.Fatalf("got %d records, want %d", len(records), len(want))
	}
	for i, rec := range records {
		if got := rec.Strings(); !reflect.DeepEqual(got, want[i]) {
			t.Fatalf("record %d: got %.100q, want %.100q", i, got, want[i])
		}
		if rec.IsFirst() != (i == 0) {
			t.Errorf("record %d: IsFirst() = %v", i, rec.IsFirst())
		}
	}
}

// TestScanErrorOwnsText checks that the text in a parse error does not change
// when the next record is read.
func TestScanErrorOwnsText(t *testing.T) {
	for name, dst := range map[string]any{"int": new(int), "uint": new(uint), "float": new(float64), "bool": new(bool)} {
		r := NewReader(strings.NewReader("first\nother\n"))
		rec, err := r.Read()
		if err != nil {
			t.Fatal(err)
		}
		scanErr := rec.Scan(dst)
		var numErr *strconv.NumError
		if !errors.As(scanErr, &numErr) {
			t.Fatalf("%s: Scan() = %v, want a *strconv.NumError", name, scanErr)
		}
		for i := range r.buf {
			r.buf[i] = '#'
		}
		if numErr.Num != "first" {
			t.Errorf("%s: the error text changed to %q", name, numErr.Num)
		}
	}
}

func TestReadAllAllocs(t *testing.T) {
	in := strings.Repeat("1,two,3.5,true,five,6,seven,8\n", 2500)
	allocs := testing.AllocsPerRun(10, func() {
		records, err := NewReader(strings.NewReader(in)).ReadAll()
		if err != nil || len(records) != 2500 {
			t.Fatalf("got %d records, %v", len(records), err)
		}
	})
	if allocs >= 100 {
		t.Errorf("got %v allocations for 2,500 records, want fewer than 100", allocs)
	}
}

// TestRecordClone checks the copy that recordStore uses for a record of 4 GB or
// more.
func TestRecordClone(t *testing.T) {
	r := NewReader(strings.NewReader("a,\"b\"\"c\",\nxxxxxxxxxx\n"), WithFieldsPerRecord(-1))
	rec, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	clone := rec.clone()
	if _, err := r.Read(); err != nil {
		t.Fatal(err)
	}
	if got, want := clone.Strings(), []string{"a", `b"c`, ""}; !reflect.DeepEqual(got, want) || !clone.IsFirst() {
		t.Errorf("got %q, first %v, want %q", got, clone.IsFirst(), want)
	}
}

// TestAllocsIndependentOfRecordCount checks that the number of allocations is
// the same for 1,000 and 100,000 records, including those of NewReader and
// NewWriter.
func TestAllocsIndependentOfRecordCount(t *testing.T) {
	skipUnderRace(t)
	const row = "10293,Jane Doe,\"Jl. Sudirman 12, \"\"Jakarta\"\"\",199.5,true,\n"
	read := func(records int) float64 {
		in := strings.Repeat(row, records)
		return testing.AllocsPerRun(5, func() {
			var id int
			var name, address []byte
			var price float64
			var active bool
			var note []byte
			r := NewReader(strings.NewReader(in))
			for n := 0; ; n++ {
				rec, err := r.Read()
				if err == io.EOF {
					if n != records {
						t.Fatalf("read %d records, want %d", n, records)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := rec.Scan(&id, &name, &address, &price, &active, &note); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	write := func(records int) float64 {
		return testing.AllocsPerRun(5, func() {
			w := NewWriter(io.Discard)
			cols := make([]Column, 6)
			for n := 0; n < records; n++ {
				cols[0], cols[1], cols[2] = ColumnInt(n), ColumnString("Jane Doe"), ColumnString(`Jl. Sudirman 12, "Jakarta"`)
				cols[3], cols[4], cols[5] = ColumnFloat64(199.5), ColumnBool(true), ColumnString("")
				if err := w.Write(cols...); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Flush(); err != nil {
				t.Fatal(err)
			}
		})
	}
	for name, count := range map[string]func(int) float64{"reading": read, "writing": write} {
		few, many := count(1000), count(100000)
		if few != many {
			t.Errorf("%s: %v allocations for 1,000 records, %v for 100,000", name, few, many)
		}
	}
}
