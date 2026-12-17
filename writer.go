package zerocsv

import (
	"bufio"
	"bytes"
	"encoding/binary"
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
// the result. It must not retain dst. Write calls it at most once per column,
// with an empty dst, before any part of the record is written. The returned
// slice is copied and never modified. An error stops the Writer: nothing is
// written for the record, and every later Write and Flush returns it.
//
// The memory behind dst is reused, so appending to it normally does not
// allocate. AppendCSV may allocate on every call if it uses more than 4 KB and
// returns only part of it, or if the returned slice does not start at the
// first byte of dst or has a reduced capacity.
type FieldValuer interface {
	AppendCSV(dst []byte) ([]byte, error)
}

// recordRoom is the buffer space, in addition to the configured size, for the
// record that reaches that size.
const recordRoom = 512

// typedColumnBytes lists every byte that a formatted number or bool can
// contain, including those of "NaN", "+Inf", "-Inf", "true" and "false".
const typedColumnBytes = "0123456789+-.NaInftruels"

// maxValuerRoom limits the capacity reserved for a FieldValuer. Longer text
// reserves its own length.
const maxValuerRoom = 4096

// Byte classes, used in Writer.classes. Bytes of class 0 never cause quoting.
const (
	classAnywhere = 1 << iota // can cause quoting at any position
	classFirst                // can cause quoting only as the first byte
)

// defaultClasses holds the class of each byte value for DefaultDelimiter.
var defaultClasses = byteClasses(DefaultDelimiter)

// byteClasses returns the class of each byte value for the delimiter comma.
func byteClasses(comma byte) *[256]byte {
	classes := new([256]byte)
	for c := range classes {
		if c <= ' ' || c >= utf8.RuneSelf {
			classes[c] = classFirst // can start a space character
		}
	}
	for _, c := range []byte{comma, '"', '\r', '\n', '\\'} {
		classes[c] = classAnywhere
	}
	return classes
}

// Writer writes CSV records, reusing its buffers for every record. Write and
// WriteAll do not allocate if the caller reuses a []Column slice, as in
// Write(row...).
//
// The Writer holds each record in memory until it is complete, so it uses at
// least as much memory as the largest record. WithMaxBufferSize limits it.
type Writer struct {
	options    // if fieldsPerRecord is 0, the first record sets it
	out        io.Writer
	shared     *bufio.Writer // out, if it receives each record directly; otherwise nil
	err        error
	quoteTyped bool       // numbers and bools may contain the delimiter
	classes    *[256]byte // class of each byte value
	buf        []byte     // complete records not yet passed to out
	valuerBuf  []byte     // reused for the text of each FieldValuer column
}

// NewWriter returns a Writer that writes CSV records to w, applying opts. If w
// is a *bufio.Writer with a buffer of at least the configured size, every
// record is added to that buffer directly.
func NewWriter(w io.Writer, opts ...Option) *Writer {
	wr := new(Writer)
	wr.init(w, opts)
	return wr
}

// init sets up wr. NewWriter stays small enough to be inlined, so a Writer
// created without options can be allocated on the caller's stack.
func (wr *Writer) init(w io.Writer, opts []Option) {
	*wr = Writer{options: defaultOptions(), out: w, classes: defaultClasses}
	if len(opts) > 0 {
		o := new(options) // an Option receives a pointer, which moves its target to the heap
		*o = wr.options
		for _, opt := range opts {
			opt(o)
		}
		wr.options = *o
	}
	if wr.delimiter != DefaultDelimiter {
		wr.classes = byteClasses(wr.delimiter)
		wr.quoteTyped = strings.IndexByte(typedColumnBytes, wr.delimiter) >= 0
	}
	if wr.maxBuf <= 0 {
		wr.maxBuf = math.MaxInt
	}
	if wr.bufSize > wr.maxBuf {
		wr.bufSize = wr.maxBuf
	}
	size := wr.bufSize + recordRoom
	if bw, ok := w.(*bufio.Writer); ok && bw.Size() >= wr.bufSize {
		wr.shared = bw
		size = recordRoom
	}
	wr.buf = make([]byte, 0, size)
	if !validDelim(wr.delimiter) {
		wr.err = ErrInvalidDelim
	}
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
	b := w.buf
	start := len(b)
	for i := range cols {
		if i > 0 {
			b = append(b, w.delimiter)
		}
		c := &cols[i]
		var text string
		switch c.kind {
		case ColumnKindString, ColumnKindBytes:
			text = c.s
			if len(text) == 0 {
				continue
			}
		case ColumnKindValuer:
			var err error
			if text, err = w.valuerText(c.valuer); err != nil {
				w.err = err
				return err
			}
		default:
			b = w.appendTyped(b, c)
			continue
		}
		if len(b)-start+len(text) > w.maxBuf {
			w.err = ErrRecordTooLarge
			return w.err
		}
		if n := len(b); len(text) < 8 && cap(b)-n >= 8 {
			if word, ok := w.shortPlain(text); ok {
				// This stores 8 bytes, of which b keeps len(text).
				binary.LittleEndian.PutUint64(b[n:n+8], word)
				b = b[:n+len(text)]
				continue
			}
		}
		b = w.appendField(b, text)
	}
	if w.useCRLF {
		b = append(b, '\r')
	}
	b = append(b, '\n')
	if len(b)-start > w.maxBuf {
		w.err = ErrRecordTooLarge
		return w.err
	}
	countErr := w.checkFieldCount(len(cols))
	if w.shared != nil {
		w.buf = b[:0]
		_, w.err = w.shared.Write(b)
	} else {
		w.buf = b
		if len(b) >= w.bufSize {
			w.err = w.writeOut()
		}
	}
	if w.err != nil {
		return w.err
	}
	return countErr
}

// writeOut passes the complete records in w.buf to w.out.
func (w *Writer) writeOut() error {
	if len(w.buf) == 0 {
		return nil
	}
	n, err := w.out.Write(w.buf)
	if err == nil && n < len(w.buf) {
		err = io.ErrShortWrite
	}
	w.buf = w.buf[:0]
	return err
}

// valuerText returns the text of v, or "" if v is nil. It is valid until the
// next call to valuerText.
func (w *Writer) valuerText(v FieldValuer) (string, error) {
	if v == nil {
		return "", nil
	}
	text, err := v.AppendCSV(w.valuerBuf[:0])
	if err != nil {
		return "", err
	}
	// Reserve the capacity of text, up to maxValuerRoom, and at least its length.
	size := cap(text)
	if size > maxValuerRoom {
		size = maxValuerRoom
	}
	if size < len(text) {
		size = len(text)
	}
	if size > cap(w.valuerBuf) {
		if size < 2*cap(w.valuerBuf) {
			size = 2 * cap(w.valuerBuf)
		}
		w.valuerBuf = make([]byte, 0, size)
	}
	return bytesToString(text), nil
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
	err := w.writeOut()
	if err == nil && w.shared != nil {
		err = w.shared.Flush()
	}
	if w.err == nil {
		w.err = err
	}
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

// appendTyped appends a number or bool column to b, in quotes if it contains
// the delimiter.
func (w *Writer) appendTyped(b []byte, c *Column) []byte {
	start := len(b)
	switch c.kind {
	case ColumnKindInt:
		b = strconv.AppendInt(b, int64(c.n), 10)
	case ColumnKindUint:
		b = strconv.AppendUint(b, c.n, 10)
	case ColumnKindFloat:
		b = strconv.AppendFloat(b, math.Float64frombits(c.n), 'f', -1, 64)
	case ColumnKindFloat32:
		b = strconv.AppendFloat(b, math.Float64frombits(c.n), 'f', -1, 32)
	case ColumnKindBool:
		b = strconv.AppendBool(b, c.n != 0)
	}
	if w.quoteTyped && bytes.IndexByte(b[start:], w.delimiter) >= 0 {
		end := len(b)
		b = append(b, `""`...)
		copy(b[start+1:], b[start:end])
		b[start] = '"'
	}
	return b
}

// shortPlain returns the bytes of field, which must be shorter than 8 bytes,
// as a little-endian word. ok is false if field may need quotes.
func (w *Writer) shortPlain(field string) (word uint64, ok bool) {
	var classes byte
	for i := 0; i < len(field); i++ {
		c := field[i]
		classes |= w.classes[c]
		word |= uint64(c) << (8 * uint(i) & 63)
	}
	return word, classes == 0 || classes == classFirst && w.classes[field[0]] == 0
}

// appendField appends field to b, in quotes if it needs them.
func (w *Writer) appendField(b []byte, field string) []byte {
	if !fieldNeedsQuotes(field, w.delimiter) {
		return append(b, field...)
	}
	b = append(b, '"')
	for {
		i := strings.IndexByte(field, '"')
		if i < 0 {
			break
		}
		b = append(b, field[:i+1]...)
		b = append(b, '"')
		field = field[i+1:]
	}
	b = append(b, field...)
	return append(b, '"')
}

// fieldNeedsQuotes reports whether field must be quoted, by the same rules as
// encoding/csv.
func fieldNeedsQuotes(field string, comma byte) bool {
	if field == "" {
		return false
	}
	if field == `\.` {
		return true
	}
	if c := field[0]; c <= ' ' || c >= utf8.RuneSelf {
		if r, _ := utf8.DecodeRuneInString(field); unicode.IsSpace(r) {
			return true
		}
	}
	if len(field) < 8 {
		for i := 0; i < len(field); i++ {
			switch field[i] {
			case comma, '"', '\r', '\n':
				return true
			}
		}
		return false
	}
	commas, quotes, crs, lfs := repeatByte(comma), repeatByte('"'), repeatByte('\r'), repeatByte('\n')
	last := len(field) - 8
	for i := 0; ; i += 8 {
		if i > last {
			i = last // the last word can overlap the previous one
		}
		x := loadString(field, i)
		if zeroBytes(x^commas)|zeroBytes(x^quotes)|zeroBytes(x^crs)|zeroBytes(x^lfs) != 0 {
			return true
		}
		if i == last {
			return false
		}
	}
}
