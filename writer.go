package zerocsv

import (
	"bufio"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FieldValuer is implemented by custom types that can append their CSV field
// representation directly into a scratch buffer with zero heap allocations.
//
// AppendCSV is called once per Write, with an empty dst, before any part of
// the record is written: if it returns an error, Write returns that error and
// nothing is written for the record. The returned slice is copied and never
// modified, so it does not have to be based on dst.
//
// Implementations must not retain dst. An error stops the Writer: every later
// Write and Flush returns it.
//
// The Writer reuses the memory behind dst, so appending to it does not
// allocate once the Writer has warmed up. The exception is an implementation
// that uses more than 4 KB and returns only part of it, or that returns a slice
// not starting at dst's first byte or with its capacity cut off: it may
// allocate on every call, and can avoid that by keeping a buffer of its own.
type FieldValuer interface {
	AppendCSV(dst []byte) ([]byte, error)
}

// initialScratchSize pre-sizes the numeric/time scratch buffer. It covers the
// longest common fields — int64/uint64 min/max (20 bytes) and RFC3339 time
// (25 bytes) — so the first Write performs no allocation. Floats formatted
// with 'f' can exceed this and grow the buffer lazily.
const initialScratchSize = 32

// typedColumnBytes lists every byte that formatted numbers and bools can
// contain, including "NaN", "+Inf", "-Inf", "true" and "false".
const typedColumnBytes = "0123456789+-.NaInftruels"

// maxValuerRoom limits the room reserved for a FieldValuer that used more
// memory than its final text needs, for example to trim trailing zeros.
//
// The Writer sees only the capacity of the returned slice. That is either the
// room the valuer needed, which is worth keeping for the next record, or the
// size of a large slice the valuer owns, which must not be reserved. Taking
// over the returned slice would need no limit, but could overwrite the
// valuer's own data. 4 KB is far more than a formatted number or date needs
// and cheap to waste; the value affects only allocations, never the output.
const maxValuerRoom = 4096

// Writer writes CSV records with zero allocations per write.
//
// The bufio.Writer and the numeric scratch buffer are allocated once in
// NewWriter and reused for the lifetime of the Writer. Write/WriteAll perform
// no heap allocations on the hot path as long as the caller reuses a []Column
// slice (e.g. Write(row...)) rather than passing freshly constructed variadic
// args.
type Writer struct {
	w               *bufio.Writer
	err             error
	comma           byte
	useCRLF         bool
	fieldsPerRecord int // expected fields per record; see WithFieldsPerRecord
	maxBuf          int // record size cap; see WithMaxBufferSize
	scratch         []byte

	quoteTyped bool   // numbers and bools may contain the delimiter
	valuerBuf  []byte // text of the current record's FieldValuer columns
	valuerEnds []int  // end offset of each of those columns in valuerBuf
}

// NewWriter returns a Writer that writes CSV records to w, applying opts. If
// w is already a *bufio.Writer with a buffer at least as large as the configured
// buffer size (default 4096 bytes), it is reused directly rather than being
// wrapped again.
func NewWriter(w io.Writer, opts ...Option) *Writer {
	o := defaultOptions()
	for _, opt := range opts {
		opt(o)
	}
	wr := &Writer{
		comma:           o.delimiter,
		useCRLF:         o.useCRLF,
		fieldsPerRecord: o.fieldsPerRecord,
		maxBuf:          o.maxBuf,
		scratch:         make([]byte, 0, initialScratchSize),
		quoteTyped:      strings.IndexByte(typedColumnBytes, o.delimiter) >= 0,
	}
	bufSize := o.bufSize
	if bufSize <= 0 {
		bufSize = DefaultBufferSize
	}
	if o.maxBuf > 0 && bufSize > o.maxBuf {
		bufSize = o.maxBuf
	}
	if bw, ok := w.(*bufio.Writer); ok && bw.Size() >= bufSize && (o.maxBuf <= 0 || bw.Size() <= o.maxBuf) {
		wr.w = bw
	} else {
		wr.w = bufio.NewWriterSize(w, bufSize)
	}
	if !validDelim(o.delimiter) {
		wr.err = ErrInvalidDelim
	}
	return wr
}

// Write writes cols as a single CSV record to the underlying writer. It
// returns ErrEmptyRecord if cols is empty, or the first error encountered
// while writing the record.
//
// If a field count is in effect (see WithFieldsPerRecord) and cols has a
// different number of fields, Write returns ErrFieldCount. Like encoding/csv,
// the error is non-fatal: the record is still written and writing may
// continue.
func (w *Writer) Write(cols ...Column) error {
	if w.err != nil {
		return w.err
	}
	if len(cols) == 0 {
		return ErrEmptyRecord
	}
	if err := w.formatValuers(cols); err != nil {
		w.err = err
		return err
	}
	if w.maxBuf > 0 && w.recordSize(cols) > w.maxBuf {
		w.err = ErrRecordTooLarge
		return ErrRecordTooLarge
	}
	countErr := w.checkFieldCount(len(cols))
	valuers := 0
	for i := range cols {
		if i > 0 {
			w.writeByte(w.comma)
		}
		if cols[i].kind == columnValuer {
			w.writeField(w.valuerText(valuers))
			valuers++
			continue
		}
		w.writeColumn(&cols[i])
	}
	if w.useCRLF {
		w.writeByte('\r')
	}
	w.writeByte('\n')
	if w.err != nil {
		return w.err
	}
	return countErr
}

// formatValuers formats the FieldValuer columns of cols into w.valuerBuf, so
// that a failing one is noticed before any part of the record is written.
// It stops with ErrRecordTooLarge once their text alone exceeds w.maxBuf.
func (w *Writer) formatValuers(cols []Column) error {
	w.valuerBuf = w.valuerBuf[:0]
	w.valuerEnds = w.valuerEnds[:0]
	for i := range cols {
		c := &cols[i]
		if c.kind != columnValuer {
			continue
		}
		if c.valuer != nil {
			n := len(w.valuerBuf)
			text, err := c.valuer.AppendCSV(w.valuerBuf[n:n])
			if err != nil {
				return err
			}
			w.reserveValuer(n, cap(text))
			// Copy even if text was appended in place: the valuer may have
			// returned a slice of its own, which must not be reused here.
			w.valuerBuf = append(w.valuerBuf, text...)
			if w.maxBuf > 0 && len(w.valuerBuf) > w.maxBuf {
				return ErrRecordTooLarge
			}
		}
		w.valuerEnds = append(w.valuerEnds, len(w.valuerBuf))
	}
	return nil
}

// reserveValuer makes room in w.valuerBuf for size bytes after the first n, up
// to maxValuerRoom, so that a valuer needing more room than its final text does
// not have to allocate it for every record.
func (w *Writer) reserveValuer(n, size int) {
	if size > maxValuerRoom {
		size = maxValuerRoom
	}
	if newCap := n + size; newCap > cap(w.valuerBuf) {
		// At least double, so that a record with many valuers does not copy
		// the buffer for each of them.
		if newCap < 2*cap(w.valuerBuf) {
			newCap = 2 * cap(w.valuerBuf)
		}
		buf := make([]byte, n, newCap)
		copy(buf, w.valuerBuf)
		w.valuerBuf = buf
	}
}

// valuerText returns the text of the i-th FieldValuer column of the current
// record. It is valid until the next call to formatValuers.
func (w *Writer) valuerText(i int) string {
	start := 0
	if i > 0 {
		start = w.valuerEnds[i-1]
	}
	return bytesToString(w.valuerBuf[start:w.valuerEnds[i]])
}

// recordSize returns the number of bytes cols occupies in the output. If that
// exceeds w.maxBuf, it may stop early and return any size above it.
// formatValuers must have been called for cols.
func (w *Writer) recordSize(cols []Column) int {
	total := len(cols) - 1 // delimiters
	if w.useCRLF {
		total += 2
	} else {
		total += 1
	}

	valuers := 0
	for i := range cols {
		c := &cols[i]
		switch c.kind {
		case columnString, columnBytes:
			total += w.fieldSize(c.s)
		case columnInt:
			w.scratch = strconv.AppendInt(w.scratch[:0], int64(c.n), 10)
			total += w.typedSize(bytesToString(w.scratch))
		case columnUint:
			w.scratch = strconv.AppendUint(w.scratch[:0], c.n, 10)
			total += w.typedSize(bytesToString(w.scratch))
		case columnFloat:
			w.scratch = strconv.AppendFloat(w.scratch[:0], math.Float64frombits(c.n), 'f', -1, 64)
			total += w.typedSize(bytesToString(w.scratch))
		case columnFloat32:
			w.scratch = strconv.AppendFloat(w.scratch[:0], math.Float64frombits(c.n), 'f', -1, 32)
			total += w.typedSize(bytesToString(w.scratch))
		case columnBool:
			total += w.typedSize(boolText(c.n))
		case columnValuer:
			total += w.fieldSize(w.valuerText(valuers))
			valuers++
		}
		if total > w.maxBuf {
			return total
		}
	}
	return total
}

// fieldSize returns the number of bytes writeField writes for field.
func (w *Writer) fieldSize(field string) int {
	if !fieldNeedsQuotes(field, w.comma) {
		return len(field)
	}
	return 2 + len(field) + strings.Count(field, `"`)
}

// typedSize returns the number of bytes writeTyped writes for s.
func (w *Writer) typedSize(s string) int {
	if w.quoteTyped {
		return w.fieldSize(s)
	}
	return len(s)
}

// checkFieldCount enforces the expected fields per record. A positive count
// requires every record to match it and returns ErrFieldCount otherwise; a
// zero count is learned from the first record written. Empty records never
// reach this check because Write rejects them beforehand.
func (w *Writer) checkFieldCount(n int) error {
	if w.fieldsPerRecord > 0 {
		if n != w.fieldsPerRecord {
			return ErrFieldCount
		}
	} else if w.fieldsPerRecord == 0 {
		w.fieldsPerRecord = n
	}
	return nil
}

// WriteAll writes each row of rows as a CSV record to the underlying writer,
// flushes any buffered data, and returns the first error encountered, if any.
func (w *Writer) WriteAll(rows [][]Column) error {
	for _, row := range rows {
		if err := w.Write(row...); err != nil {
			return err
		}
	}
	return w.Flush()
}

// Flush writes any buffered data to the underlying writer and returns the
// first error encountered during Write, WriteAll or Flush, if any.
func (w *Writer) Flush() error {
	flushErr := w.w.Flush()
	if w.err != nil {
		return w.err
	}
	w.err = flushErr
	return w.err
}

// Error returns the first error encountered during Write, WriteAll or Flush,
// or nil if none has occurred.
func (w *Writer) Error() error {
	return w.err
}

// FieldsPerRecord returns the expected number of fields per record, as
// configured with WithFieldsPerRecord. With auto-detection (the default) it
// is 0 until the first record is written, after which it is the field count
// learned from that record; a negative value means no check is in effect.
func (w *Writer) FieldsPerRecord() int {
	return w.fieldsPerRecord
}

// writeColumn writes any column except a FieldValuer, which Write handles.
func (w *Writer) writeColumn(c *Column) {
	switch c.kind {
	case columnString, columnBytes:
		w.writeField(c.s)
	case columnInt:
		w.scratch = strconv.AppendInt(w.scratch[:0], int64(c.n), 10)
		w.writeTyped(bytesToString(w.scratch))
	case columnUint:
		w.scratch = strconv.AppendUint(w.scratch[:0], c.n, 10)
		w.writeTyped(bytesToString(w.scratch))
	case columnFloat:
		w.scratch = strconv.AppendFloat(w.scratch[:0], math.Float64frombits(c.n), 'f', -1, 64)
		w.writeTyped(bytesToString(w.scratch))
	case columnFloat32:
		w.scratch = strconv.AppendFloat(w.scratch[:0], math.Float64frombits(c.n), 'f', -1, 32)
		w.writeTyped(bytesToString(w.scratch))
	case columnBool:
		w.writeTyped(boolText(c.n))
	}
}

// boolText returns the text of a bool column with payload n.
func boolText(n uint64) string {
	if n != 0 {
		return "true"
	}
	return "false"
}

// writeTyped writes the text of a number or bool. Such text needs quotes only
// if it contains the delimiter, which is impossible for common delimiters.
func (w *Writer) writeTyped(s string) {
	if w.quoteTyped {
		w.writeField(s)
		return
	}
	w.writeString(s)
}

func (w *Writer) writeField(field string) {
	if w.err != nil {
		return
	}
	if !fieldNeedsQuotes(field, w.comma) {
		w.writeString(field)
		return
	}
	w.writeByte('"')
	for i := 0; i < len(field); i++ {
		c := field[i]
		if c == '"' {
			w.writeByte('"')
		}
		w.writeByte(c)
	}
	w.writeByte('"')
}

func fieldNeedsQuotes(field string, comma byte) bool {
	if field == "" {
		return false
	}
	if field == `\.` {
		return true
	}
	for i := 0; i < len(field); i++ {
		switch field[i] {
		case comma, '"', '\r', '\n':
			return true
		}
	}
	r, _ := utf8.DecodeRuneInString(field)
	return unicode.IsSpace(r)
}

func (w *Writer) writeString(s string) {
	if w.err != nil {
		return
	}
	_, w.err = w.w.WriteString(s)
}

func (w *Writer) writeByte(c byte) {
	if w.err != nil {
		return
	}
	w.err = w.w.WriteByte(c)
}
