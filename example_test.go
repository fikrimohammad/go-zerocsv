package zerocsv_test

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	zerocsv "github.com/fikrimohammad/go-zerocsv"
)

// Date is a custom type that implements FieldScanner and FieldValuer.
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

func ExampleWriter() {
	w := zerocsv.NewWriter(os.Stdout)
	if err := w.Write(zerocsv.ColumnString("name"), zerocsv.ColumnString("age")); err != nil {
		log.Fatal(err)
	}
	if err := w.Write(zerocsv.ColumnString("alice"), zerocsv.ColumnInt(30)); err != nil {
		log.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	// Output:
	// name,age
	// alice,30
}

func ExampleWriter_mixedTypes() {
	w := zerocsv.NewWriter(os.Stdout)
	err := w.Write(
		zerocsv.ColumnInt(42),
		zerocsv.ColumnFloat64(3.14),
		zerocsv.ColumnBool(true),
		zerocsv.ColumnString("comma,inside"),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	// Output:
	// 42,3.14,true,"comma,inside"
}

func ExampleWriter_WriteAll() {
	w := zerocsv.NewWriter(os.Stdout)
	err := w.WriteAll([][]zerocsv.Column{
		{zerocsv.ColumnString("a"), zerocsv.ColumnInt(1)},
		{zerocsv.ColumnString("b"), zerocsv.ColumnInt(2)},
	})
	if err != nil {
		log.Fatal(err)
	}
	// Output:
	// a,1
	// b,2
}

// A row of Columns that is reused for every record keeps Write free of
// allocations.
func ExampleWriter_reuseRow() {
	w := zerocsv.NewWriter(os.Stdout)
	row := make([]zerocsv.Column, 3)
	for i := 0; i < 3; i++ {
		row[0] = zerocsv.ColumnInt(i)
		row[1] = zerocsv.ColumnString("x")
		row[2] = zerocsv.ColumnBool(i%2 == 0)
		if err := w.Write(row...); err != nil {
			log.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	// Output:
	// 0,x,true
	// 1,x,false
	// 2,x,true
}

func ExampleColumnString_time() {
	t := time.Date(2026, 8, 18, 9, 30, 0, 0, time.UTC)
	w := zerocsv.NewWriter(os.Stdout)
	err := w.Write(
		zerocsv.ColumnString(t.Format(time.RFC3339)),
		zerocsv.ColumnString(t.Format("2006-01-02")),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	// Output:
	// 2026-08-18T09:30:00Z,2026-08-18
}

func ExampleColumnValuer() {
	w := zerocsv.NewWriter(os.Stdout)
	d := Date(time.Date(2026, 8, 18, 0, 0, 0, 0, time.UTC))
	if err := w.Write(zerocsv.ColumnString("alice"), zerocsv.ColumnValuer(d)); err != nil {
		log.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	// Output:
	// alice,2026-08-18
}

func ExampleWithDelimiter() {
	w := zerocsv.NewWriter(os.Stdout, zerocsv.WithDelimiter('\t'))
	if err := w.Write(zerocsv.ColumnString("a"), zerocsv.ColumnInt(1)); err != nil {
		log.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	// Output:
	// a	1
}

func ExampleWithCRLF() {
	var buf bytes.Buffer
	w := zerocsv.NewWriter(&buf, zerocsv.WithCRLF())
	if err := w.Write(zerocsv.ColumnString("a"), zerocsv.ColumnString("b")); err != nil {
		log.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%q\n", buf.String())
	// Output:
	// "a,b\r\n"
}

func ExampleReader() {
	input := "name,age\n\"alice, a.\",30\nbob,40\n"
	r := zerocsv.NewReader(strings.NewReader(input))
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%d fields: %q\n", rec.Len(), rec.Strings())
	}
	// Output:
	// 2 fields: ["name" "age"]
	// 2 fields: ["alice, a." "30"]
	// 2 fields: ["bob" "40"]
}

func ExampleRecord_Scan() {
	input := "id,name,score,active\n1,alice,3.14,true\n2,bob,2.5,false\n"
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
			fmt.Printf("header: %s\n", strings.Join(rec.Strings(), ", "))
			continue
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
		fmt.Printf("id=%d name=%s score=%.2f active=%t\n", id, name, score, active)
	}
	// Output:
	// header: id, name, score, active
	// id=1 name=alice score=3.14 active=true
	// id=2 name=bob score=2.50 active=false
}

func ExampleFieldScanner() {
	input := "id,name,birthday\n1,alice,2026-08-18\n2,bob,1990-01-01\n"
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
			continue
		}
		var (
			id       int
			name     string
			birthday Date
		)
		if err := rec.Scan(&id, &name, &birthday); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("id=%d name=%s birthday=%s\n", id, name, time.Time(birthday).Format("Jan 02, 2006"))
	}
	// Output:
	// id=1 name=alice birthday=Aug 18, 2026
	// id=2 name=bob birthday=Jan 01, 1990
}
