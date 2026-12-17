package zerocsv

import (
	"fmt"
	"math"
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
// to Read or ReadAll. Records returned by ReadAll stay valid. They share blocks
// of memory of up to 48 KB, or more for a larger record. A block is freed when
// none of its records is in use. Strings returns a copy that does not keep a
// block in use.
type Record struct {
	err     error
	isFirst bool
	fields  [][]byte // fields of a record from Read; nil if ends is used
	text    []byte   // text of all fields of a record from ReadAll
	ends    []uint32 // end of each field in text
}

// Len returns the number of fields in the record.
func (rec Record) Len() int {
	return len(rec.fields) + len(rec.ends)
}

// field returns field i, which must exist.
func (rec *Record) field(i int) []byte {
	if rec.ends == nil {
		return rec.fields[i]
	}
	start := uint32(0)
	if i > 0 {
		start = rec.ends[i-1]
	}
	end := rec.ends[i]
	return rec.text[start:end:end]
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
	if i < 0 || i >= rec.Len() {
		return ""
	}
	return string(rec.field(i))
}

// Bytes copies field i into dst and returns the result, allocating only if the
// capacity of dst is too small. If i is out of range it returns dst[:0].
func (rec Record) Bytes(i int, dst []byte) []byte {
	if i < 0 || i >= rec.Len() {
		return dst[:0]
	}
	f := rec.field(i)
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
	if rec.Len() == 0 {
		return nil
	}
	out := make([]string, rec.Len())
	for i := range out {
		out[i] = string(rec.field(i))
	}
	return out
}

// Sizes of the memory blocks for records from ReadAll. The first block of each
// kind is small, and each later one is twice as large up to the maximum.
const (
	minTextBlock = 1 << 10 // bytes
	maxTextBlock = 32 << 10
	minEndsBlock = 64 // fields
	maxEndsBlock = 4 << 10
)

// recordStore copies records into shared blocks of memory.
type recordStore struct {
	text []byte   // current block; its length is the used part
	ends []uint32 // current block; its length is the used part
}

// add returns a copy of rec that stays valid. rec must come from Read.
func (s *recordStore) add(rec Record) Record {
	size := 0
	for _, f := range rec.fields {
		size += len(f)
	}
	if uint64(size) > math.MaxUint32 {
		return rec.clone()
	}
	if size > cap(s.text)-len(s.text) {
		s.text = make([]byte, 0, blockSize(cap(s.text), size, minTextBlock, maxTextBlock))
	}
	if n := len(rec.fields); n > cap(s.ends)-len(s.ends) {
		s.ends = make([]uint32, 0, blockSize(cap(s.ends), n, minEndsBlock, maxEndsBlock))
	}
	text, ends := s.text, s.ends
	for _, f := range rec.fields {
		text = append(text, f...)
		ends = append(ends, uint32(len(text)-len(s.text)))
	}
	rec.fields = nil
	rec.text = text[len(s.text):len(text):len(text)]
	rec.ends = ends[len(s.ends):len(ends):len(ends)]
	s.text, s.ends = text, ends
	return rec
}

// blockSize returns the size of the block after one of size last that has room
// for need.
func blockSize(last, need, min, max int) int {
	size := 2 * last
	if size < min {
		size = min
	}
	if size > max {
		size = max
	}
	if size < need {
		size = need
	}
	return size
}

// clone returns a copy of rec with separate memory for each field.
func (rec Record) clone() Record {
	fields := make([][]byte, len(rec.fields))
	for i, f := range rec.fields {
		fields[i] = append([]byte(nil), f...)
	}
	rec.fields = fields
	return rec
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
// for an error.
func (rec Record) Scan(dst ...any) error {
	if rec.Len() == 0 && rec.err == nil {
		return ErrEmptyRecord
	}
	if len(dst) != rec.Len() {
		return fmt.Errorf("zerocsv: scan: got %d destinations, want %d fields", len(dst), rec.Len())
	}
	for i, d := range dst {
		if err := scanField(d, rec.field(i)); err != nil {
			return fmt.Errorf("zerocsv: scan field %d: %w", i, err)
		}
	}
	return nil
}

// scanField converts field into the value that dst points to. A failed number
// or bool is parsed again from a copy, because the error keeps the text.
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
		v, err := strconv.ParseBool(bytesToString(field))
		if err != nil {
			_, err = strconv.ParseBool(string(field))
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
	v, err := strconv.ParseInt(bytesToString(field), 10, bits)
	if err != nil {
		_, err = strconv.ParseInt(string(field), 10, bits)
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
	v, err := strconv.ParseUint(bytesToString(field), 10, bits)
	if err != nil {
		_, err = strconv.ParseUint(string(field), 10, bits)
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
	v, err := strconv.ParseFloat(bytesToString(field), bits)
	if err != nil {
		_, err = strconv.ParseFloat(string(field), bits)
		return err
	}
	*p = T(v)
	return nil
}
