package zerocsv

import (
	"fmt"
	"reflect"
	"strconv"
)

// FieldScanner is implemented by types that parse themselves from the text of
// a CSV field.
type FieldScanner interface {
	ScanCSV(field []byte) error
}

// Record is a single CSV record.
//
// The fields of a Record returned by Read are only valid until the next call
// to Read or ReadAll. Records returned by ReadAll stay valid.
type Record struct {
	err     error
	isFirst bool
	fields  [][]byte
}

// Len returns the number of fields in the record.
func (rec Record) Len() int {
	return len(rec.fields)
}

// IsFirst reports whether the record is the first row of the input. Blank
// lines do not count as rows, but a row with a bad quote does.
func (rec Record) IsFirst() bool {
	return rec.isFirst
}

// Error returns the error that Read returned with the record (for example
// ErrFieldCount), or nil.
func (rec Record) Error() error {
	return rec.err
}

// String returns field i as a newly allocated string, or "" if i is out of
// range.
func (rec Record) String(i int) string {
	if i < 0 || i >= len(rec.fields) {
		return ""
	}
	return string(rec.fields[i])
}

// Bytes copies field i into dst and returns the result, allocating only if the
// capacity of dst is too small. If i is out of range it returns dst[:0].
func (rec Record) Bytes(i int, dst []byte) []byte {
	if i < 0 || i >= len(rec.fields) {
		return dst[:0]
	}
	f := rec.fields[i]
	if cap(dst) < len(f) {
		dst = make([]byte, len(f))
	} else {
		dst = dst[:len(f)]
	}
	copy(dst, f)
	return dst
}

// Strings returns all fields as newly allocated strings.
func (rec Record) Strings() []string {
	if len(rec.fields) == 0 {
		return nil
	}
	out := make([]string, len(rec.fields))
	for i, f := range rec.fields {
		out[i] = string(f)
	}
	return out
}

// clone returns a copy of the record that owns its field data.
func (rec Record) clone() Record {
	owned := make([][]byte, len(rec.fields))
	for i, f := range rec.fields {
		owned[i] = append([]byte(nil), f...)
	}
	return Record{
		err:     rec.err,
		isFirst: rec.isFirst,
		fields:  owned,
	}
}

// Scan converts the fields of the record, in order, into the values that dst
// point to. The number of destinations must match Len.
//
// Supported destination types:
//   - *string
//   - *[]byte, reusing its capacity
//   - *bool, as accepted by strconv.ParseBool
//   - pointers to all integer and float types
//   - FieldScanner
//
// Scan allocates for a *string, for a *[]byte with too little capacity, and
// for a number or bool field longer than 32 bytes.
func (rec Record) Scan(dst ...any) error {
	if len(rec.fields) == 0 && rec.err == nil {
		return ErrEmptyRecord
	}
	if len(dst) != len(rec.fields) {
		return fmt.Errorf("zerocsv: scan: got %d destinations, want %d fields", len(dst), len(rec.fields))
	}
	for i, d := range dst {
		if err := scanField(d, rec.fields[i]); err != nil {
			return fmt.Errorf("zerocsv: scan field %d: %w", i, err)
		}
	}
	return nil
}

func scanField(dst any, field []byte) error {
	if dst == nil {
		return ErrNilDestination
	}
	switch p := dst.(type) {
	case *string:
		if p == nil {
			return ErrNilDestinationPointer
		}
		*p = string(field)
	case *[]byte:
		if p == nil {
			return ErrNilDestinationPointer
		}
		*p = append((*p)[:0], field...)
	case *bool:
		if p == nil {
			return ErrNilDestinationPointer
		}
		v, err := strconv.ParseBool(string(field))
		if err != nil {
			return err
		}
		*p = v
	case *int:
		return scanInt(p, field, 0)
	case *int8:
		return scanInt(p, field, 8)
	case *int16:
		return scanInt(p, field, 16)
	case *int32:
		return scanInt(p, field, 32)
	case *int64:
		return scanInt(p, field, 64)
	case *uint:
		return scanUint(p, field, 0)
	case *uint8:
		return scanUint(p, field, 8)
	case *uint16:
		return scanUint(p, field, 16)
	case *uint32:
		return scanUint(p, field, 32)
	case *uint64:
		return scanUint(p, field, 64)
	case *uintptr:
		return scanUint(p, field, 0)
	case *float32:
		return scanFloat(p, field, 32)
	case *float64:
		return scanFloat(p, field, 64)
	case FieldScanner:
		if p == nil || (reflect.ValueOf(p).Kind() == reflect.Pointer && reflect.ValueOf(p).IsNil()) {
			return ErrNilDestinationPointer
		}
		return p.ScanCSV(field)
	default:
		return fmt.Errorf("cannot scan into %T", dst)
	}
	return nil
}

// scanInt parses field into *p as an integer of the given bit size.
func scanInt[T int | int8 | int16 | int32 | int64](p *T, field []byte, bits int) error {
	if p == nil {
		return ErrNilDestinationPointer
	}
	v, err := strconv.ParseInt(string(field), 10, bits)
	if err != nil {
		return err
	}
	*p = T(v)
	return nil
}

// scanUint parses field into *p as an unsigned integer of the given bit size.
func scanUint[T uint | uint8 | uint16 | uint32 | uint64 | uintptr](p *T, field []byte, bits int) error {
	if p == nil {
		return ErrNilDestinationPointer
	}
	v, err := strconv.ParseUint(string(field), 10, bits)
	if err != nil {
		return err
	}
	*p = T(v)
	return nil
}

// scanFloat parses field into *p as a float of the given bit size.
func scanFloat[T float32 | float64](p *T, field []byte, bits int) error {
	if p == nil {
		return ErrNilDestinationPointer
	}
	v, err := strconv.ParseFloat(string(field), bits)
	if err != nil {
		return err
	}
	*p = T(v)
	return nil
}
