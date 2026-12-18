package zerocsv

import (
	"math"
	"unsafe"
)

// ColumnKind identifies the payload type stored in a Column.
type ColumnKind uint8

const (
	ColumnKindString ColumnKind = iota
	ColumnKindBytes
	ColumnKindInt
	ColumnKindUint
	ColumnKindFloat
	ColumnKindFloat32
	ColumnKindBool
	ColumnKindValuer
)

// Column is a single typed CSV field. Pass it to Write by value.
type Column struct {
	valuer FieldValuer
	s      string
	n      uint64
	kind   ColumnKind
}

// Kind returns the ColumnKind of c.
func (c Column) Kind() ColumnKind {
	return c.kind
}

// ColumnString returns a Column containing s.
func ColumnString(s string) Column { return Column{kind: ColumnKindString, s: s} }

// ColumnBytes returns a Column containing b. The slice is not copied, so it
// must not be modified until the column has been written.
func ColumnBytes(b []byte) Column {
	return Column{
		kind: ColumnKindBytes,
		s:    bytesToString(b),
	}
}

// bytesToString returns a string that shares the memory of b.
func bytesToString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return *(*string)(unsafe.Pointer(&b))
}

// stringToBytes returns the bytes of s without copying them. They must not be
// modified.
func stringToBytes(s string) []byte {
	return *(*[]byte)(unsafe.Pointer(&struct {
		string
		int
	}{s, len(s)}))
}

// ColumnInt returns a Column containing v.
func ColumnInt(v int) Column { return Column{kind: ColumnKindInt, n: uint64(int64(v))} }

// ColumnInt8 returns a Column containing v.
func ColumnInt8(v int8) Column { return Column{kind: ColumnKindInt, n: uint64(int64(v))} }

// ColumnInt16 returns a Column containing v.
func ColumnInt16(v int16) Column { return Column{kind: ColumnKindInt, n: uint64(int64(v))} }

// ColumnInt32 returns a Column containing v.
func ColumnInt32(v int32) Column { return Column{kind: ColumnKindInt, n: uint64(int64(v))} }

// ColumnInt64 returns a Column containing v.
func ColumnInt64(v int64) Column { return Column{kind: ColumnKindInt, n: uint64(v)} }

// ColumnUint returns a Column containing v.
func ColumnUint(v uint) Column { return Column{kind: ColumnKindUint, n: uint64(v)} }

// ColumnUint8 returns a Column containing v.
func ColumnUint8(v uint8) Column { return Column{kind: ColumnKindUint, n: uint64(v)} }

// ColumnUint16 returns a Column containing v.
func ColumnUint16(v uint16) Column { return Column{kind: ColumnKindUint, n: uint64(v)} }

// ColumnUint32 returns a Column containing v.
func ColumnUint32(v uint32) Column { return Column{kind: ColumnKindUint, n: uint64(v)} }

// ColumnUint64 returns a Column containing v.
func ColumnUint64(v uint64) Column { return Column{kind: ColumnKindUint, n: v} }

// ColumnUintptr returns a Column containing v.
func ColumnUintptr(v uintptr) Column { return Column{kind: ColumnKindUint, n: uint64(v)} }

// ColumnFloat32 returns a Column containing v.
func ColumnFloat32(v float32) Column {
	return Column{kind: ColumnKindFloat32, n: math.Float64bits(float64(v))}
}

// ColumnFloat64 returns a Column containing v.
func ColumnFloat64(v float64) Column { return Column{kind: ColumnKindFloat, n: math.Float64bits(v)} }

// ColumnBool returns a Column containing v, written as "true" or "false".
func ColumnBool(v bool) Column {
	var n uint64
	if v {
		n = 1
	}
	return Column{kind: ColumnKindBool, n: n}
}

// ColumnValuer returns a Column with the text appended by v. A nil v is
// written as an empty field.
func ColumnValuer(v FieldValuer) Column { return Column{kind: ColumnKindValuer, valuer: v} }
