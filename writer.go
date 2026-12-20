package zerocsv

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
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

// Buffer space that Write makes sure of before it formats a number or bool
// column, including the delimiter before it and quotes. The longest float in
// the 'f' format has 326 bytes.
const (
	typedRoom = 24
	floatRoom = 352
)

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
// A record larger than the buffer is written in parts if no limit is set (see
// WithMaxBufferSize) and no later column is a FieldValuer, which can fail.
// Otherwise the buffer grows to hold the whole record and keeps that size.
type Writer struct {
	options    // if fieldsPerRecord is 0, the first record sets it
	out        io.Writer
	shared     *bufio.Writer // out, if it receives each record when it is complete; otherwise nil
	err        error
	quoteTyped bool       // numbers and bools may contain the delimiter
	classes    *[256]byte // class of each byte value
	delimWord  uint64     // the delimiter in each byte
	buf        []byte     // complete records not yet passed to out, and the record being built
	start      int        // index in buf of the record that Write builds
	valuerBuf  []byte     // reused for the text of each FieldValuer column
	quoted     bool       // Write has quoted a field in b since the last crlfFields
}

// NewWriter returns a Writer that writes CSV records to w, applying opts. If w
// is a *bufio.Writer with a buffer of at least the configured size, Write
// passes each record to it as soon as the record is complete.
func NewWriter(w io.Writer, opts ...Option) *Writer {
	wr := new(Writer)
	wr.init(w, opts)
	return wr
}

// init sets up wr. NewWriter stays small enough to be inlined, so a Writer
// created without options can be allocated on the caller's stack.
func (wr *Writer) init(w io.Writer, opts []Option) {
	*wr = Writer{options: applyOptions(opts), out: w, classes: defaultClasses}
	wr.delimWord = repeatByte(wr.delimiter)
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
	if bw, ok := w.(*bufio.Writer); ok && bw.Size() >= wr.bufSize {
		wr.shared = bw
	}
	wr.buf = newBuffer(wr.bufSize)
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
	if w.buf == nil {
		w.buf = newBuffer(w.bufSize) // Flush returned the buffer
	}
	// The record is built in b from index w.start.
	b := w.buf
	w.start = len(b)
	for i := range cols {
		c := &cols[i]
		var text string
		switch c.kind {
		case ColumnKindString, ColumnKindBytes:
			text = c.s
		case ColumnKindValuer:
			var err error
			if text, err = w.valuerText(c.valuer); err != nil {
				w.err = err
				return err
			}
		default:
			room := typedRoom
			if c.kind == ColumnKindFloat || c.kind == ColumnKindFloat32 {
				room = floatRoom
			}
			if cap(b)-len(b) < room {
				if b = w.makeRoom(b, room, cols[i+1:]); w.err != nil {
					return w.err
				}
			}
			if i > 0 {
				b = append(b, w.delimiter)
			}
			b = w.appendTyped(b, c)
			continue
		}
		// A field takes at most 2*len(text)+2 bytes, and the delimiter one.
		if cap(b)-len(b) <= 2*len(text)+2 {
			if b = w.addLarge(b, text, i > 0, cols[i+1:]); w.err != nil {
				return w.err
			}
			continue
		}
		if i > 0 {
			b = append(b, w.delimiter)
		}
		if len(text) == 0 {
			continue
		}
		if n := len(b); len(text) < 8 && cap(b)-n >= 8 {
			// word holds text in little-endian order, from parts that may
			// overlap. A byte read twice is stored at the same position.
			var word uint64
			plain := false
			if k := uint(len(text)); k >= 4 {
				word = uint64(le32(text)) | uint64(le32(text[k-4:]))<<(8*(k-4)&63)
				// Each byte must be printable ASCII, other than '"', '\\'
				// and the delimiter. The bytes of word after text are 0.
				ctrl := ^(word + repeatByte(0x80-' ')) & (1<<(8*k&63) - 1)
				bad := (word|ctrl)&repeatByte(0x80) | zeroBytes(word^repeatByte('"')) |
					zeroBytes(word^repeatByte('\\')) | zeroBytes(word^w.delimWord)
				plain = bad == 0 && text[0] != ' '
			} else {
				// The three bytes read are all bytes of text.
				c0, c1, c2 := text[0], text[k/2], text[k-1]
				word = uint64(c0) | uint64(c1)<<(8*(k/2)&63) | uint64(c2)<<(8*(k-1)&63)
				classes := w.classes[c0] | w.classes[c1] | w.classes[c2]
				plain = classes == 0 || classes == classFirst && w.classes[c0] == 0
			}
			if plain {
				// This stores 8 bytes, of which b keeps len(text).
				binary.LittleEndian.PutUint64(b[n:n+8], word)
				b = b[:n+len(text)]
				continue
			}
		}
		if fieldNeedsQuotes(text, w.delimiter) {
			b = appendQuoted(b, text)
			w.quoted = true
		} else {
			b = append(b, text...)
		}
	}
	if cap(b)-len(b) < 2 && (w.useCRLF || cap(b) == len(b)) {
		if b = w.makeRoom(b, 2, nil); w.err != nil {
			return w.err
		}
	}
	if w.useCRLF {
		if w.quoted {
			if b = w.crlfFields(b); w.err == nil && cap(b)-len(b) < 2 {
				b = w.makeRoom(b, 2, nil)
			}
			if w.err != nil {
				return w.err
			}
		}
		b = append(b, '\r')
	}
	b = append(b, '\n')
	if len(b)-w.start > w.maxBuf {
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

// addLarge adds field text, after a delimiter if delim is true, to the record
// in b, for which b may not have room, and returns the new b. rest holds the
// columns after it.
func (w *Writer) addLarge(b []byte, text string, delim bool, rest []Column) []byte {
	if b = w.crlfFields(b); w.err != nil {
		return b
	}
	quoted := fieldNeedsQuotes(text, w.delimiter)
	size := len(text)
	if quoted {
		size += 2 + strings.Count(text, `"`)
		if w.useCRLF {
			size += strings.Count(text, "\n") - strings.Count(text, "\r")
		}
	}
	n := size
	if delim {
		n++
	}
	if cap(b)-len(b) < n {
		if len(b)-w.start+n > w.maxBuf {
			w.err = ErrRecordTooLarge
			return b
		}
		if b = w.makeRoom(b, n, rest); w.err != nil {
			return b
		}
	}
	if delim {
		b = append(b, w.delimiter)
	}
	switch {
	case cap(b)-len(b) < size:
		b = w.streamField(b, text, quoted)
	case quoted:
		b = appendQuoted(b, text)
		w.quoted = true
	default:
		b = append(b, text...)
	}
	return b
}

// makeRoom makes room for n more bytes after the record in b, which starts at
// b[w.start], and returns the new b. It updates w.start. rest holds the
// columns that are not yet in b.
//
// If no later part of the record can fail, the part in b is written out, and
// the result has room for n bytes or is empty. Otherwise the record stays
// whole: the complete records before it are written out, and the buffer
// grows if the record still does not fit.
func (w *Writer) makeRoom(b []byte, n int, rest []Column) []byte {
	if b = w.crlfFields(b); w.err != nil {
		return b
	}
	if w.canStream(rest) {
		w.start = 0
		return w.emit(b)
	}
	return w.reserve(b, n)
}

// reserve writes out the complete records in b and grows b, if it can, to
// have room for n more bytes.
func (w *Writer) reserve(b []byte, n int) []byte {
	if w.start > 0 {
		if w.err = w.writeBytes(b[:w.start]); w.err != nil {
			return b
		}
		b = b[:copy(b, b[w.start:])]
		w.start = 0
	}
	if cap(b)-len(b) < n {
		b = w.grow(b, n)
	}
	w.buf = b[:0] // the complete records are written out
	return b
}

// canStream reports whether a record can be written out before it is
// complete: no limit is set and no column in rest can fail.
func (w *Writer) canStream(rest []Column) bool {
	if w.maxBuf != math.MaxInt {
		return false
	}
	for i := range rest {
		if rest[i].kind == ColumnKindValuer {
			return false
		}
	}
	return true
}

// grow returns b with room for n more bytes, up to a capacity of w.maxBuf.
func (w *Writer) grow(b []byte, n int) []byte {
	size := 2 * cap(b)
	if size < len(b)+n {
		size = len(b) + n
	}
	if size > w.maxBuf {
		size = w.maxBuf
	}
	if size <= cap(b) {
		return b
	}
	nb := make([]byte, len(b), size)
	copy(nb, b)
	return nb
}

// emit writes out b and returns it empty.
func (w *Writer) emit(b []byte) []byte {
	w.err = w.writeBytes(b)
	w.buf = b[:0]
	return w.buf
}

// streamField appends text, which is longer than the free space of b, to b
// and writes it out in parts. quoted reports whether it needs quotes.
func (w *Writer) streamField(b []byte, text string, quoted bool) []byte {
	if !quoted {
		b = w.emit(b)
		if w.err == nil {
			w.err = w.writeBytes(stringToBytes(text))
		}
		return b
	}
	b = append(b, '"')
	for len(text) > 0 && w.err == nil {
		free := cap(b) - len(b)
		if free < 2 {
			if len(b) > 0 {
				b = w.emit(b)
				continue
			}
			free = 2 // the buffer is smaller than two bytes and grows
		}
		// One byte stays free for the second byte of `""` or "\r\n".
		part := text
		if len(part) > free-1 {
			part = part[:free-1]
		}
		var i int
		if w.useCRLF {
			i = strings.IndexAny(part, "\"\r\n")
		} else {
			i = strings.IndexByte(part, '"')
		}
		if i < 0 {
			b = append(b, part...)
			text = text[len(part):]
			continue
		}
		b = append(b, part[:i]...)
		switch part[i] {
		case '"':
			b = append(b, `""`...)
		case '\n':
			b = append(b, "\r\n"...)
		}
		text = text[i+1:]
	}
	if w.err == nil && cap(b) == len(b) {
		b = w.emit(b)
	}
	return append(b, '"')
}

// bufferPool holds unused buffers of DefaultBufferSize bytes.
var bufferPool = sync.Pool{New: func() any { return new([DefaultBufferSize]byte) }}

// newBuffer returns an empty buffer with a capacity of size bytes.
func newBuffer(size int) []byte {
	if size == DefaultBufferSize {
		return bufferPool.Get().(*[DefaultBufferSize]byte)[:0]
	}
	return make([]byte, 0, size)
}

// freeBuffer returns nil after it makes b, if it has a capacity of
// DefaultBufferSize, available to newBuffer. It returns any other b emptied.
func freeBuffer(b []byte) []byte {
	if cap(b) != DefaultBufferSize {
		return b[:0]
	}
	bufferPool.Put((*[DefaultBufferSize]byte)(b[:DefaultBufferSize]))
	return nil
}

// writeOut passes the complete records in w.buf to w.out.
func (w *Writer) writeOut() error {
	if len(w.buf) == 0 {
		return nil
	}
	err := w.writeBytes(w.buf)
	w.buf = w.buf[:0]
	return err
}

// writeBytes writes p to w.out.
func (w *Writer) writeBytes(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	n, err := w.out.Write(p)
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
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
// first error encountered while writing, if any. A buffer of
// DefaultBufferSize bytes goes back to a pool shared by all Readers and Writers, and the
// next Write takes one from it. A buffer of another size is kept.
func (w *Writer) Flush() error {
	err := w.writeOut()
	w.buf = freeBuffer(w.buf)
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

// le32 returns the first 4 bytes of s as a little-endian number.
func le32(s string) uint32 {
	_ = s[3]
	return uint32(s[0]) | uint32(s[1])<<8 | uint32(s[2])<<16 | uint32(s[3])<<24
}

// crlfFields drops each '\r' in the record that starts at b[w.start] and writes
// each '\n' in it as "\r\n", as encoding/csv does in CRLF mode, if CRLF mode is
// on and w.quoted is true. The record has no terminator yet, so every '\r' and
// '\n' in it is in a quoted field. Text converted before is unchanged.
func (w *Writer) crlfFields(b []byte) []byte {
	if !w.useCRLF || !w.quoted {
		return b
	}
	w.quoted = false
	if bytes.IndexByte(b[w.start:], '\r') >= 0 {
		k := w.start
		for _, c := range b[w.start:] {
			if c != '\r' {
				b[k] = c
				k++
			}
		}
		b = b[:k]
	}
	n := bytes.Count(b[w.start:], []byte{'\n'})
	if n == 0 {
		return b
	}
	if cap(b)-len(b) < n {
		if b = w.reserve(b, n); w.err != nil {
			return b
		}
		if cap(b)-len(b) < n {
			w.err = ErrRecordTooLarge
			return b
		}
	}
	// Each segment from a '\n' to the end moves right by the number of
	// '\n' before it, after a '\r'.
	i, j := len(b), len(b)+n
	b = b[:j]
	for ; n > 0; n-- {
		k := w.start + bytes.LastIndexByte(b[w.start:i], '\n')
		j -= copy(b[j-(i-k):j], b[k:i]) + 1
		b[j] = '\r'
		i = k
	}
	return b
}

// appendQuoted appends field to b in quotes, doubling each quote in it.
func appendQuoted(b []byte, field string) []byte {
	b = append(b, '"')
	if len(field) < 8 {
		for i := 0; i < len(field); i++ {
			if b = append(b, field[i]); field[i] == '"' {
				b = append(b, '"')
			}
		}
		return append(b, '"')
	}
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
