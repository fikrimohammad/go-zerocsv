package zerocsv

import (
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"strconv"
)

// FieldScanner is implemented by types that parse themselves from the text of
// a CSV field. field is valid only during the call to ScanCSV: it can point
// into the Reader's buffer. To keep it, copy it.
type FieldScanner interface {
	ScanCSV(field []byte) error
}

// Record is a single CSV record.
//
// The fields of a Record returned by Read are only valid until the next call
// to Read or ReadAll. This includes the call that returns io.EOF or a final
// error, after which other Readers and Writers reuse the Reader's memory.
//
// Records returned by ReadAll stay valid. They share blocks of memory of up to
// 48 KB, or more for a larger record. A block is freed when none of its records
// is in use. Strings returns a copy that does not keep a block in use.
type Record struct {
	fields  [][]byte // fields of a record from Read
	packed  []byte   // fields of a record from ReadAll, as recordStore.add stores them
	packedN uint32   // number of fields in packed
	isFirst bool
	err     error
}

// Len returns the number of fields in the record.
func (rec Record) Len() int {
	return len(rec.fields) + int(rec.packedN)
}

// field returns field i, which must exist.
func (rec *Record) field(i int) []byte {
	p := rec.packed
	if p == nil {
		return rec.fields[i]
	}
	text := p[4*rec.packedN:]
	start := uint32(0)
	if i > 0 {
		start = binary.LittleEndian.Uint32(p[4*(i-1):])
	}
	end := binary.LittleEndian.Uint32(p[4*i:])
	return text[start:end:end]
}

// IsFirst reports whether the record is the first row of the input. Blank
// lines do not count as rows, but a row with a bad quote does.
func (rec Record) IsFirst() bool {
	return rec.isFirst
}

// Error returns the error that Read returned with the record (for example
// ErrFieldCount in a *csv.ParseError), or nil. Like the record, it is valid
// until the next call to Read.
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
	minFieldBlock  = 1 << 10 // bytes
	maxFieldBlock  = 48 << 10
	minRecordBlock = 64 // records
	maxRecordBlock = 1 << 10
)

// recordStore copies records into shared blocks of memory.
type recordStore struct {
	block []byte // current block; its length is the used part
}

// add returns a copy of rec that stays valid. rec must come from Read.
//
// The copy stores the end of each field in the text, as four bytes
// little-endian, followed by the text of all fields.
func (s *recordStore) add(rec Record) Record {
	n := len(rec.fields)
	size := 4 * n
	for _, f := range rec.fields {
		size += len(f)
	}
	if uint64(size) > math.MaxUint32 {
		return rec.clone()
	}
	if size > cap(s.block)-len(s.block) {
		s.block = make([]byte, 0, blockSize(cap(s.block), size, minFieldBlock, maxFieldBlock))
	}
	b := s.block
	start := len(b)
	b = b[:start+4*n]
	text := len(b)
	for i, f := range rec.fields {
		b = append(b, f...)
		binary.LittleEndian.PutUint32(b[start+4*i:], uint32(len(b)-text))
	}
	rec.fields = nil
	rec.packed = b[start:len(b):len(b)]
	rec.packedN = uint32(n)
	s.block = b
	return rec
}

// recordList collects records in blocks, so that adding one does not copy
// the records before it.
type recordList struct {
	full [][]Record // blocks before cur
	cur  []Record
	n    int // number of records
}

// add appends rec.
func (l *recordList) add(rec Record) {
	if len(l.cur) == cap(l.cur) {
		if l.cur != nil {
			l.full = append(l.full, l.cur)
		}
		l.cur = make([]Record, 0, blockSize(cap(l.cur), 1, minRecordBlock, maxRecordBlock))
	}
	l.cur = append(l.cur, rec)
	l.n++
}

// records returns all records in one slice, or nil if there are none.
func (l *recordList) records() []Record {
	if l.full == nil {
		return l.cur
	}
	out := make([]Record, 0, l.n)
	for _, b := range l.full {
		out = append(out, b...)
	}
	return append(out, l.cur...)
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
	n := len(rec.fields) + int(rec.packedN)
	if n == 0 && rec.err == nil {
		return ErrEmptyRecord
	}
	if len(dst) != n {
		return fmt.Errorf("zerocsv: scan: got %d destinations, want %d fields", len(dst), n)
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
