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

// FieldValuer is implemented by types that format themselves as a CSV field.
//
// AppendCSV appends the field text, without CSV quoting, to dst and returns
// the result. It must not retain dst. Write calls it once, with an empty dst,
// before any part of the record is written. The returned slice is copied and
// never modified. An error stops the Writer: nothing is written for the
// record, and every later Write and Flush returns it.
//
// The memory behind dst is reused, so appending to it normally does not
// allocate. AppendCSV may allocate on every call if it uses more than 4 KB and
// returns only part of it, or if the returned slice does not start at the
// first byte of dst or has a reduced capacity.
type FieldValuer interface {
	AppendCSV(dst []byte) ([]byte, error)
}

// initialScratchSize is the initial size of the buffer for formatted numbers.
// It fits every 64-bit integer. Long floats grow the buffer.
const initialScratchSize = 32

// typedColumnBytes lists every byte that a formatted number or bool can
// contain, including those of "NaN", "+Inf", "-Inf", "true" and "false".
const typedColumnBytes = "0123456789+-.NaInftruels"

// maxValuerRoom limits the spare capacity reserved after a FieldValuer returns
// a slice with more capacity than text. Such a slice can also be a small part
// of a large one owned by the valuer.
const maxValuerRoom = 4096

// Writer writes CSV records, reusing its buffers for every record. Write and
// WriteAll do not allocate if the caller reuses a []Column slice, as in
// Write(row...).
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

// NewWriter returns a Writer that writes CSV records to w, applying opts. If w
// is a *bufio.Writer with a buffer of at least the configured size, it is used
// directly.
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
	if o.maxBuf > 0 && bufSize > o.maxBuf {
		bufSize = o.maxBuf
	}
	wr.w = bufio.NewWriterSize(w, bufSize)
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
		c := &cols[i]
		switch c.kind {
		case ColumnKindString, ColumnKindBytes:
			w.writeField(c.s)
		case ColumnKindValuer:
			w.writeField(w.valuerText(valuers))
			valuers++
		default:
			w.writeTyped(w.typedText(c))
		}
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

// formatValuers formats the FieldValuer columns of cols into w.valuerBuf. It
// returns ErrRecordTooLarge once their text alone exceeds w.maxBuf.
func (w *Writer) formatValuers(cols []Column) error {
	w.valuerBuf = w.valuerBuf[:0]
	w.valuerEnds = w.valuerEnds[:0]
	for i := range cols {
		c := &cols[i]
		if c.kind != ColumnKindValuer {
			continue
		}
		if c.valuer != nil {
			n := len(w.valuerBuf)
			text, err := c.valuer.AppendCSV(w.valuerBuf[n:n])
			if err != nil {
				return err
			}
			w.reserveValuer(n, cap(text))
			// text can be a slice owned by the valuer.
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
// to maxValuerRoom. When the buffer grows, its capacity at least doubles.
func (w *Writer) reserveValuer(n, size int) {
	if size > maxValuerRoom {
		size = maxValuerRoom
	}
	if newCap := n + size; newCap > cap(w.valuerBuf) {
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

// recordSize returns the number of bytes that cols occupy in the output, or
// some number above w.maxBuf if they exceed it. formatValuers must have been
// called for cols.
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
		case ColumnKindString, ColumnKindBytes:
			total += w.fieldSize(c.s)
		case ColumnKindValuer:
			total += w.fieldSize(w.valuerText(valuers))
			valuers++
		default:
			total += w.typedSize(w.typedText(c))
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

// checkFieldCount returns ErrFieldCount if n differs from the expected number
// of fields. If that number is 0, it is set to n.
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
// first error encountered while writing, if any.
func (w *Writer) Flush() error {
	flushErr := w.w.Flush()
	if w.err != nil {
		return w.err
	}
	w.err = flushErr
	return w.err
}

// Error returns the first error encountered while writing, or nil if none has
// occurred. ErrFieldCount and ErrEmptyRecord are not reported.
func (w *Writer) Error() error {
	return w.err
}

// FieldsPerRecord returns the expected number of fields per record. With
// auto-detection (the default) it is 0 until the first record is written. A
// negative value means that no check is made.
func (w *Writer) FieldsPerRecord() int {
	return w.fieldsPerRecord
}

// typedText returns the text of a number or bool column. It is valid until the
// next call to typedText.
func (w *Writer) typedText(c *Column) string {
	switch c.kind {
	case ColumnKindInt:
		w.scratch = strconv.AppendInt(w.scratch[:0], int64(c.n), 10)
	case ColumnKindUint:
		w.scratch = strconv.AppendUint(w.scratch[:0], c.n, 10)
	case ColumnKindFloat:
		w.scratch = strconv.AppendFloat(w.scratch[:0], math.Float64frombits(c.n), 'f', -1, 64)
	case ColumnKindFloat32:
		w.scratch = strconv.AppendFloat(w.scratch[:0], math.Float64frombits(c.n), 'f', -1, 32)
	case ColumnKindBool:
		w.scratch = strconv.AppendBool(w.scratch[:0], c.n != 0)
	}
	return bytesToString(w.scratch)
}

// writeTyped writes the text of a number or bool, which needs quotes only if
// it contains the delimiter.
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
