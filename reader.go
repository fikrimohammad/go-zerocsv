package zerocsv

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"sync"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

// Reader reads CSV records, reusing its buffers for every record. Read returns
// one record at a time without allocating. ReadAll returns all remaining
// records, which stay valid. At the end of the input or a final error, a
// buffer of DefaultBufferSize bytes and the other memory of the Reader go back
// to pools shared by all Readers and Writers, so a new Reader often allocates
// nothing.
type Reader struct {
	options  // if fieldsPerRecord is 0, the first record sets it
	r        io.Reader
	rowsRead int // rows read so far, including bad ones; backs IsFirst

	buf   []byte // reusable input buffer
	start int    // first unprocessed byte
	end   int    // number of valid bytes in buf
	eof   bool

	suspended scanState // where scan continues once more data has arrived
	scanNext  bool      // scan reads the next record: a scan is suspended, or an option needs it
	skipLine  bool      // rest of the line at start belongs to a bad row
	readErr   error     // read error that arrived with data; see fill

	err        error         // sticky error
	quoteErr   error         // first bad quote; reading continues after it
	fields     [][]byte      // reused field views
	fieldSpans []fieldSpan   // field boundaries recorded by scan, consumed by decode
	escapes    []escape      // fields that scanFast has to decode
	decoded    []byte        // values of quoted fields decoded by parseFast
	plain      span          // a range of buf without '\n' or '"', found by parseFast
	slices     *readerSlices // entry of slicePool for the slices above, or nil

	// The fields below are used for positions, and seldom in reading.

	consumed int64 // input bytes before buf[0]

	// The lines before row k are k-1, extraLines, and rowLines if linesRow
	// is before k.
	extraLines   int    // blank lines, comment lines, and line breaks in quoted fields
	rowLines     int    // line breaks in the quoted fields of row linesRow
	linesRow     int    // a row number, or 0
	scanQuoted   bool   // the record that scan reads has a quoted field
	quoteErrLine [3]int // StartLine, Line and Column of quoteErr
}

// readerSlices holds the slices of a Reader between uses, in slicePool.
type readerSlices struct {
	fields     [][]byte
	fieldSpans []fieldSpan
	escapes    []escape
	decoded    []byte
	parseErr   csv.ParseError // the error that Read returns, reused

	spansRow int // the row whose fields fieldSpans holds, or 0
	recStart int // start in buf of row spansRow
	cursor   fieldCursor
	view     viewCursor
}

// slicePool holds the slices of Readers that reached the end of their input.
var slicePool = sync.Pool{New: func() any { return new(readerSlices) }}

// Largest capacities of Reader.fields and Reader.decoded that release keeps in
// slicePool.
const (
	maxPooledFields  = 1024
	maxPooledDecoded = 64 << 10
)

// fieldSpan is the range [start, end) of a field in buf. closed reports
// whether the range ends with a closing quote, which is not part of the value.
type fieldSpan struct {
	start  int
	end    int
	closed bool
	lastNL int // 1 + index of the last '\n' of a quoted field before decode, or 0
}

// span is the range [from, to) of buf.
type span struct {
	from, to int
}

// escape locates the first escaped quote or '\r' in the value of a field.
type escape struct {
	field  int // index in Reader.fields
	offset int // index in the field
	size   int // length of the field's text before decoding
}

// scanState is the position of a scan that ran out of data, as offsets into
// buf. Resuming from it keeps parse time linear in the record size.
type scanState struct {
	active     bool
	pos        int // first byte whose meaning is not yet decided
	fieldStart int
	inQuotes   bool
}

// maxEmptyReads is the number of consecutive reads without data or error after
// which the Reader returns io.ErrNoProgress.
const maxEmptyReads = 100

// NewReader returns a Reader that parses CSV records from r, applying opts.
// An invalid delimiter marks the Reader as failed; Read, ReadAll and Error
// report the error.
func NewReader(r io.Reader, opts ...Option) *Reader {
	rd := new(Reader)
	rd.init(r, opts)
	return rd
}

// init sets up rd. NewReader stays small enough to be inlined, so a Reader
// used only in the function that created it can be allocated on its stack.
func (rd *Reader) init(r io.Reader, opts []Option) {
	*rd = Reader{options: applyOptions(opts), r: r}
	rd.scanNext = rd.scanOnly()
	if !validDelim(rd.delimiter) || rd.comment != 0 && (!validDelim(rd.comment) || rd.comment == rd.delimiter) {
		rd.err = ErrInvalidDelim
	}
}

// scanOnly reports whether the options need scan for every record.
func (r *Reader) scanOnly() bool {
	return r.trimSpace || r.comment != 0
}

// rowLine returns the line on which row number row starts: the last row
// read, or the row being read.
func (r *Reader) rowLine(row int) int {
	line := row + r.extraLines
	if r.linesRow < row {
		line += r.rowLines
	}
	return line
}

// addLines adds n line breaks in the quoted fields of the row being read.
func (r *Reader) addLines(n int) {
	if row := r.rowsRead + 1; r.linesRow != row {
		r.extraLines += r.rowLines
		r.linesRow, r.rowLines = row, 0
	}
	r.rowLines += n
}

// setLines sets the number of line breaks in the quoted fields of the row
// being read by scan to n, replacing what parseFast has added for the row.
func (r *Reader) setLines(n int) {
	if r.linesRow == r.rowsRead+1 {
		r.rowLines = n
	} else if n != 0 {
		r.addLines(n)
	}
}

// parseError returns the *csv.ParseError that Read returns, set to the given
// values. It is reused by the next call.
func (r *Reader) parseError(startLine, line, column int, err error) *csv.ParseError {
	var pe *csv.ParseError
	if r.slices != nil {
		pe = &r.slices.parseErr
	} else {
		pe = new(csv.ParseError)
	}
	pe.StartLine, pe.Line, pe.Column, pe.Err = startLine, line, column, err
	return pe
}

// fieldCountError returns ErrFieldCount for the last row read.
func (r *Reader) fieldCountError() error {
	line := r.rowLine(r.rowsRead)
	return r.parseError(line, line, 1, ErrFieldCount)
}

// quoteError returns err, found by scan at buf[pos] in the row that starts at
// r.start, with its position, and keeps the first one for Error. At the end of
// the input, the position is that of encoding/csv: after the last byte, where
// a final '\r' is dropped and then a final "\r\n" counts as one byte.
func (r *Reader) quoteError(pos int, err error) error {
	startLine := r.rowLine(r.rowsRead + 1)
	line, column := startLine, pos-r.start+1
	if r.eof || r.scanQuoted {
		line, column = r.quotePosition(pos, startLine)
	}
	if r.quoteErr == nil {
		r.quoteErr, r.quoteErrLine = err, [3]int{startLine, line, column}
	}
	return r.parseError(startLine, line, column, err)
}

// quotePosition returns the line and column of a quote error at buf[pos] in
// the row that starts at r.start, on line startLine.
func (r *Reader) quotePosition(pos, startLine int) (line, column int) {
	// scan reports a quote left open by the end of the input at the end, or at
	// a final '\r'.
	atEnd := r.eof && (pos == r.end || pos == r.end-1 && r.buf[pos] == '\r')
	text := r.buf[r.start:pos]
	if atEnd && pos == r.end && len(text) > 0 && text[len(text)-1] == '\r' {
		text = text[:len(text)-1]
	}
	n := len(text)
	if atEnd {
		if bytes.HasSuffix(text, []byte("\r\n")) {
			n--
		}
		if len(text) > 0 && text[len(text)-1] == '\n' {
			text = text[:len(text)-1] // the column counts it, as a byte of the line
		}
	}
	if !r.scanQuoted {
		return startLine, n + 1
	}
	// Only a quoted field can have a '\n' before pos.
	lines := bytes.Count(text, newline)
	r.setLines(lines)
	return startLine + lines, n - bytes.LastIndexByte(text, '\n')
}

// badRow returns err, found at buf[pos] in the row that starts at r.start, with
// its position, and makes the next scan skip the rest of the line.
func (r *Reader) badRow(pos int, err error) error {
	pe := r.quoteError(pos, err)
	r.fields = r.fields[:0] // no record
	r.start, r.skipLine, r.scanQuoted = pos, true, false
	r.rowsRead++
	return pe
}

// next returns the fields of the next record, or io.EOF when no records
// remain. The fields are nil unless a record was read, which includes a record
// with ErrFieldCount.
func (r *Reader) next() ([][]byte, error) {
	if r.err != nil {
		return nil, r.err
	}
	for {
		if !r.scanNext && (!r.skipLine || r.skipBadLine()) {
			result, pos := r.scanFast()
			if result == fastDone {
				r.rowsRead++
				if err := r.checkFieldCount(len(r.fields)); err != nil {
					return r.fields, r.fieldCountError()
				}
				return r.fields, nil
			}
			if result == fastBareQuote {
				// Line breaks before pos are in quoted fields that parseFast
				// has counted.
				r.scanQuoted = r.linesRow == r.rowsRead+1
				return nil, r.badRow(pos, ErrBareQuote)
			}
			// A record that starts at the front of the buffer is left to scan,
			// which can continue where it stopped.
			if result == fastIncomplete && (r.start > 0 || r.end == 0) && !r.eof && r.readErr == nil {
				if err := r.fill(); err != nil {
					return nil, r.fail(err)
				}
				continue
			}
		}
		recEnd, nlLen, complete, err := r.scan()
		if err != nil {
			return nil, r.badRow(recEnd, err)
		}
		if complete {
			if recEnd == r.start {
				// Skip blank lines.
				r.start = recEnd + nlLen
				r.extraLines++
				continue
			}
			lines := 0
			if r.scanQuoted {
				r.scanQuoted = false
				lines = bytes.Count(r.buf[r.start:recEnd], newline)
				r.setLines(lines)
			}
			fields := r.decode(lines != 0)
			r.slices.spansRow, r.slices.recStart = r.rowsRead+1, r.start
			r.start = recEnd + nlLen
			r.rowsRead++
			if err := r.checkFieldCount(len(fields)); err != nil {
				return fields, r.fieldCountError()
			}
			return fields, nil
		}
		if r.eof {
			r.release()
			return nil, io.EOF
		}
		if r.readErr != nil {
			return nil, r.fail(r.readErr)
		}
		if err := r.fill(); err != nil {
			return nil, r.fail(err)
		}
	}
}

// fail makes err the final error of r and releases the buffers of r.
func (r *Reader) fail(err error) error {
	r.err = err
	r.release()
	return err
}

// release makes the buffers of r available to other Readers and Writers. It is
// called when no record from Read can still be in use: at the end of the input
// and at a final error, after which r parses nothing.
func (r *Reader) release() {
	if cap(r.buf) == DefaultBufferSize {
		freeBuffer(r.buf[:0])
	}
	r.consumed += int64(r.start)
	r.buf, r.start, r.end = nil, 0, 0
	if s := r.slices; s != nil && cap(r.fields) <= maxPooledFields && cap(r.decoded) <= maxPooledDecoded {
		fields := r.fields[:cap(r.fields)]
		for i := range fields {
			fields[i] = nil // the views must not keep other buffers in use
		}
		s.fields, s.fieldSpans, s.escapes, s.decoded = fields[:0], r.fieldSpans[:0], r.escapes[:0], r.decoded[:0]
		s.spansRow, s.cursor.row, s.view.row = 0, 0, 0 // no row is 0
		slicePool.Put(s)
	}
	r.slices, r.fields, r.fieldSpans, r.escapes, r.decoded = nil, nil, nil, nil, nil
}

// Read reads one record from r. The returned Record provides zero-allocation
// access to fields via Scan, or safe access via String, Bytes, and Strings.
//
// If the record has an unexpected number of fields (see WithFieldsPerRecord),
// Read returns the Record along with ErrFieldCount. Like encoding/csv, this
// error is non-fatal: the record is usable and subsequent calls to Read
// continue reading the stream.
//
// ErrBareQuote and ErrQuote are non-fatal too, but come without a record: the
// rest of the line with the bad quote is skipped, and the next call to Read
// continues with the line after it. A quoted field that is never closed extends
// to the end of the input. Any other error is final, and every later call
// returns it.
//
// ErrFieldCount, ErrBareQuote and ErrQuote come in a *csv.ParseError with the
// same positions as encoding/csv. The Reader reuses that *csv.ParseError, so,
// like the record, it is valid until the next call; copy it to keep it.
//
// If no more records remain, Read returns a zero Record with io.EOF. The
// record returned before is then no longer valid, as after any other call:
// its memory is reused by other Readers and Writers.
func (r *Reader) Read() (Record, error) {
	fields, err := r.next()
	if fields == nil {
		return Record{}, err
	}
	return Record{
		err:     err,
		isFirst: r.rowsRead == 1,
		fields:  fields,
	}, err
}

// ReadAll reads all remaining records. The returned Records stay valid. At the
// end of the input, ReadAll returns a nil error, not io.EOF.
//
// ReadAll stops at the first error, including ErrFieldCount, and returns it
// with the records read so far. This differs from encoding/csv, which returns
// no records. Unless the error is final (see Read), another call continues
// after it. A *csv.ParseError that ReadAll returns stays valid.
func (r *Reader) ReadAll() ([]Record, error) {
	if r.err != nil {
		return nil, r.err
	}
	var records recordList
	var store recordStore
	for {
		rec, err := r.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return records.records(), nil
			}
			var pe *csv.ParseError
			if errors.As(err, &pe) {
				kept := *pe // pe is reused by the next call
				err = &kept
			}
			if errors.Is(err, ErrFieldCount) {
				rec.err = err
				records.add(store.add(rec))
			}
			return records.records(), err
		}
		records.add(store.add(rec))
	}
}

// Error returns the first error encountered while reading, or nil if none has
// occurred. A bad quote is still reported after Read has continued past it.
// io.EOF and ErrFieldCount are not reported.
func (r *Reader) Error() error {
	if r.quoteErr != nil {
		l := r.quoteErrLine
		return &csv.ParseError{StartLine: l[0], Line: l[1], Column: l[2], Err: r.quoteErr}
	}
	return r.err
}

// FieldPos returns the line and column on which field i of the record most
// recently returned by Read starts, as encoding/csv's FieldPos does. The
// position of a quoted field is that of its opening quote. Lines and columns
// are counted from 1, and columns in bytes. FieldPos panics if i is out of
// range, which it is for every i after Read has returned no record.
func (r *Reader) FieldPos(i int) (line, column int) {
	if i < 0 || i >= len(r.fields) {
		panic("zerocsv: FieldPos: field index out of range")
	}
	if pos, ok := r.viewStart(r.fields[i]); ok {
		v := &r.slices.view
		if v.row != r.rowsRead {
			r.startView(v)
		}
		if v.ok {
			if v.oneLine {
				return v.line, pos - v.rowStart + 1
			}
			if !r.escapedBefore(i) {
				// buf from v.rowStart to pos is unchanged.
				if v.pos > pos {
					v.pos, v.line, v.lineStart = v.rowStart, r.rowLine(r.rowsRead), v.rowStart
				}
				if n := bytes.Count(r.buf[v.pos:pos], newline); n > 0 {
					v.line += n
					v.lineStart = v.pos + bytes.LastIndexByte(r.buf[v.pos:pos], '\n') + 1
				}
				v.pos = pos
				return v.line, pos - v.lineStart + 1
			}
		}
	}
	c := &r.slices.cursor
	if c.row != r.rowsRead || c.field > i {
		*c = fieldCursor{row: r.rowsRead}
		c.pos, c.lineStart = r.rowStart()
		c.line = r.rowLine(r.rowsRead)
	}
	for ; c.field < i; c.field++ {
		size := r.rawSize(c.field, c.pos)
		if n := bytes.Count(r.fields[c.field], newline); n > 0 {
			c.line += n
			c.lineStart = r.lastNewline(c.field, c.pos, size) + 1
		}
		if r.slices.spansRow == r.rowsRead {
			c.pos = r.fieldSpans[c.field+1].start
		} else {
			c.pos += size + 1
		}
	}
	return c.line, c.pos - c.lineStart + 1
}

// viewCursor is the state of FieldPos for fields that are views of buf, in row
// number row. ok reports whether rowStart, the start in buf of the row's line,
// is known and can be used: the row is on one line, or parseFast read it.
type viewCursor struct {
	row, rowStart, pos, line, lineStart int
	oneLine, ok                         bool
}

// startView sets v for the last row read.
func (r *Reader) startView(v *viewCursor) {
	v.row = r.rowsRead
	v.oneLine = r.linesRow != r.rowsRead || r.rowLines == 0
	if r.slices.spansRow == r.rowsRead {
		// decode can change buf in a row that scan read.
		v.rowStart, v.ok = r.slices.recStart, v.oneLine
	} else {
		// parseFast read the row, so the line starts with field 0.
		v.rowStart, v.ok = r.viewStart(r.fields[0])
	}
	v.pos, v.line, v.lineStart = v.rowStart, r.rowLine(r.rowsRead), v.rowStart
}

// fieldCursor is where FieldPos stopped: the start in buf of field number
// field of row number row, and the line and the start of the line it is on.
type fieldCursor struct {
	row, field, pos, line, lineStart int
}

// rowStart returns the start in buf of the first field of the last row read,
// and the start of its line.
func (r *Reader) rowStart() (pos, lineStart int) {
	if r.slices.spansRow == r.rowsRead {
		return r.fieldSpans[0].start, r.slices.recStart
	}
	// The row ends with '\n' at r.start-1, perhaps after '\r'.
	pos = r.start - 1
	if pos > 0 && r.buf[pos-1] == '\r' {
		pos--
	}
	for j := range r.fields {
		pos -= r.rawSize(j, -1) + 1
	}
	return pos + 1, pos + 1
}

// rawSize returns the length of field j of the last row read before decoding,
// quotes included. pos is the start of the field in buf, or -1 if unknown; a
// row read by scan needs it.
func (r *Reader) rawSize(j, pos int) int {
	if r.slices.spansRow == r.rowsRead {
		return r.fieldSpans[j].end - pos
	}
	f := r.fields[j]
	if !r.inBuffer(f) {
		// A value decoded into r.decoded: each '"' in it was two.
		return len(f) + bytes.Count(f, quote) + 2
	}
	for _, e := range r.escapes {
		if e.field == j {
			return e.size + 2
		}
	}
	if start := cap(r.buf) - cap(f); start > 0 && r.buf[start-1] == '"' {
		return len(f) + 2
	}
	return len(f)
}

// lastNewline returns the index in buf of the last '\n' in field j of the last
// row read, which starts at pos and is size bytes long before decoding.
func (r *Reader) lastNewline(j, pos, size int) int {
	if r.slices.spansRow == r.rowsRead {
		return r.fieldSpans[j].lastNL - 1
	}
	f := r.fields[j]
	if !r.inBuffer(f) || len(f)+2 == size {
		// The text of the field is unchanged in buf.
		return pos + bytes.LastIndexByte(r.buf[pos:pos+size], '\n')
	}
	// The field was decoded in place. After its last '\n', each '"' was two
	// bytes before decoding, and the text ends with the closing quote.
	v := bytes.LastIndexByte(f, '\n')
	after := f[v+1:]
	return pos + size - 2 - len(after) - bytes.Count(after, quote)
}

// inBuffer reports whether b is part of r.buf.
// escapedBefore reports whether a field before field i of the last row read
// has an entry in r.escapes, which decode removes in buf.
func (r *Reader) escapedBefore(i int) bool {
	for _, e := range r.escapes {
		if e.field < i {
			return true
		}
	}
	return false
}

// viewStart returns the index in buf at which field f of the last row read
// starts, that of its opening quote if it is quoted. ok is false if f is not
// a view of buf.
func (r *Reader) viewStart(f []byte) (pos int, ok bool) {
	if cap(f) == 0 || !r.inBuffer(f) {
		return 0, false
	}
	// Only an opening quote comes right before the text of a field.
	if pos = cap(r.buf) - cap(f); pos > 0 && r.buf[pos-1] == '"' {
		pos--
	}
	return pos, true
}

func (r *Reader) inBuffer(b []byte) bool {
	if cap(b) == 0 || cap(r.buf) == 0 {
		return cap(b) == 0
	}
	p := uintptr(unsafe.Pointer(&b[:1][0]))
	base := uintptr(unsafe.Pointer(&r.buf[:1][0]))
	return base <= p && p < base+uintptr(cap(r.buf))
}

// quote and newline are separators for bytes.Count.
var quote, newline = []byte{'"'}, []byte{'\n'}

// InputOffset returns the number of input bytes up to the end of the record
// most recently read, including line terminators, blank lines and comment
// lines, like encoding/csv's InputOffset. After a quote error it is the end of
// the line that is skipped, once that line end has been received.
func (r *Reader) InputOffset() int64 {
	if r.skipLine {
		if i := bytes.IndexByte(r.buf[r.start:r.end], '\n'); i >= 0 {
			return r.consumed + int64(r.start+i+1)
		}
		return r.consumed + int64(r.end)
	}
	return r.consumed + int64(r.start)
}

// FieldsPerRecord returns the expected number of fields per record. With
// auto-detection (the default) it is 0 until the first record is read. A
// negative value means that no check is made.
func (r *Reader) FieldsPerRecord() int {
	return r.fieldsPerRecord
}

// scan finds the end of the next record and stores the boundaries of its
// fields in r.fieldSpans. It returns the index of the line terminator, its
// length (2 for CRLF, 0 if the input ends without one), and whether the record
// is complete.
//
// An incomplete result without an error means that more data is needed, and
// the next call continues where this one stopped. At the end of the input it
// means that no data remains. With an error, recEnd is a position on the line
// to skip.
func (r *Reader) scan() (recEnd, nlLen int, complete bool, err error) {
	if r.skipLine && !r.skipBadLine() {
		return 0, 0, false, nil
	}
	if r.comment != 0 && (!r.suspended.active || r.suspended.pos == r.start) {
		for r.start < r.end && r.buf[r.start] == r.comment {
			r.suspended.active, r.scanNext = false, r.scanOnly()
			r.skipLine = true
			r.extraLines++
			if !r.skipBadLine() {
				return 0, 0, false, nil
			}
		}
	}
	pos := r.start
	fieldStart := r.start
	inQuotes := false
	closedAt := -1 // position of the current field's closing quote, if closed
	if r.suspended.active {
		pos, fieldStart, inQuotes = r.suspended.pos, r.suspended.fieldStart, r.suspended.inQuotes
		r.suspended.active, r.scanNext = false, r.scanOnly()
	} else {
		r.fieldSpans = r.fieldSpans[:0]
	}
	if r.trimSpace && pos == fieldStart && !inQuotes {
		var more bool
		if pos, more = r.skipSpace(pos); more {
			return r.suspend(pos, pos, false)
		}
		fieldStart = pos
	}

	for pos < r.end {
		c := r.buf[pos]

		if inQuotes {
			if c != '"' {
				if c == '\r' && pos+1 == r.end {
					if !r.eof {
						// The next read decides whether this '\r' ends the
						// input.
						return r.suspend(pos, fieldStart, inQuotes)
					}
					// A '\r' at the end of the input is dropped, even inside
					// quotes.
					if r.lazyQuotes {
						return r.recordField(pos, 1, fieldStart, pos, closedAt == pos-1)
					}
					return pos, 0, false, ErrQuote
				}
				pos = indexQuote(r.buf[:r.end], pos)
				if pos == r.end {
					pos-- // the last byte can be a '\r'
					if r.buf[pos] != '\r' {
						pos++
					}
				}
				continue
			}
			// The next byte decides what this quote means.
			if pos+1 < r.end {
				switch r.buf[pos+1] {
				case '"':
					pos += 2 // escaped quote
					continue
				case r.delimiter, '\n':
					inQuotes = false // closing quote
					closedAt = pos
					pos++
					continue
				case '\r':
					if pos+2 < r.end {
						if r.buf[pos+2] == '\n' {
							inQuotes = false // closing quote before CRLF
							closedAt = pos
							pos++
							continue
						}
						if r.lazyQuotes {
							pos++ // literal quote, field stays quoted
							continue
						}
						return pos, 0, false, ErrQuote
					}
					if r.eof {
						// A '\r' at the end of the input is dropped, so the
						// quote closes the field.
						inQuotes = false
						closedAt = pos
						pos++
						continue
					}
					return r.suspend(pos, fieldStart, inQuotes)
				default:
					if r.lazyQuotes {
						pos++ // literal quote, field stays quoted
						continue
					}
					return pos, 0, false, ErrQuote
				}
			}
			// The quote is the last buffered byte. At the end of the input it
			// closes the field.
			if r.eof {
				inQuotes = false
				closedAt = pos
				pos++
				continue
			}
			return r.suspend(pos, fieldStart, inQuotes)
		}

		switch c {
		case '"':
			if pos == fieldStart {
				inQuotes, r.scanQuoted = true, true
				pos++
				continue
			}
			if r.lazyQuotes {
				pos++
				continue
			}
			return pos, 0, false, ErrBareQuote
		case r.delimiter:
			r.fieldSpans = append(r.fieldSpans, fieldSpan{fieldStart, pos, closedAt == pos-1, 0})
			pos++
			if r.trimSpace {
				var more bool
				if pos, more = r.skipSpace(pos); more {
					return r.suspend(pos, pos, false)
				}
			}
			fieldStart = pos
			closedAt = -1
		case '\n':
			return r.recordField(pos, 1, fieldStart, pos, closedAt == pos-1)
		case '\r':
			if pos+1 < r.end {
				if r.buf[pos+1] == '\n' {
					return r.recordField(pos, 2, fieldStart, pos, closedAt == pos-1)
				}
				pos++ // bare '\r' is a regular byte, not a terminator
				continue
			}
			// The '\r' is the last buffered byte. At the end of the input it
			// is dropped.
			if r.eof {
				return r.recordField(pos, 1, fieldStart, pos, closedAt == pos-1)
			}
			return r.suspend(pos, fieldStart, inQuotes)
		default:
			pos = indexSpecial(r.buf[:r.end], pos, r.delimiter)
			if r.buf[pos-1] == '\r' {
				pos--
			}
		}
	}

	if r.eof {
		if pos == r.start {
			return 0, 0, false, nil
		}
		if inQuotes {
			if r.lazyQuotes {
				return r.recordField(r.end, 0, fieldStart, r.end, closedAt == r.end-1)
			}
			return pos, 0, false, ErrQuote
		}
		return r.recordField(r.end, 0, fieldStart, r.end, closedAt == r.end-1)
	}
	return r.suspend(pos, fieldStart, inQuotes)
}

// skipBadLine moves r.start past the next '\n' and reports whether there was
// one. Otherwise it discards all buffered data.
func (r *Reader) skipBadLine() bool {
	i := bytes.IndexByte(r.buf[r.start:r.end], '\n')
	if i < 0 {
		r.start = r.end
		return false
	}
	r.start += i + 1
	r.skipLine = false
	return true
}

// skipSpace returns the position of the first byte at or after pos that does
// not start Unicode white space, where a line terminator is not white space.
// more reports that the buffered input ends before that position is known.
func (r *Reader) skipSpace(pos int) (_ int, more bool) {
	for pos < r.end {
		c := r.buf[pos]
		switch {
		case c == '\n':
			return pos, false
		case c == '\r':
			if pos+1 == r.end {
				return pos, !r.eof
			}
			if r.buf[pos+1] == '\n' {
				return pos, false
			}
			pos++
		case c < utf8.RuneSelf:
			if c != ' ' && (c < '\t' || c > '\r') {
				return pos, false
			}
			pos++
		default:
			if !r.eof && !utf8.FullRune(r.buf[pos:r.end]) {
				return pos, true
			}
			ch, size := utf8.DecodeRune(r.buf[pos:r.end])
			if !unicode.IsSpace(ch) {
				return pos, false
			}
			pos += size
		}
	}
	return pos, !r.eof
}

// suspend saves the state of a scan that needs more data and returns scan's
// incomplete result. pos is the first byte whose meaning depends on data that
// has not arrived.
func (r *Reader) suspend(pos, fieldStart int, inQuotes bool) (int, int, bool, error) {
	r.scanNext = true
	r.suspended = scanState{
		active:     true,
		pos:        pos,
		fieldStart: fieldStart,
		inQuotes:   inQuotes,
	}
	return 0, 0, false, nil
}

// shiftScan moves the offsets of a suspended scan back by n bytes.
func (r *Reader) shiftScan(n int) {
	r.suspended.pos -= n
	r.suspended.fieldStart -= n
	r.plain.from -= n
	r.plain.to -= n
	for i := range r.fieldSpans {
		r.fieldSpans[i].start -= n
		r.fieldSpans[i].end -= n
	}
}

// recordField adds the last field of a record and returns scan's complete
// result. A blank line adds no field.
func (r *Reader) recordField(recEnd, nlLen int, fieldStart, pos int, closed bool) (int, int, bool, error) {
	if pos != fieldStart || len(r.fieldSpans) != 0 || fieldStart != r.start {
		r.fieldSpans = append(r.fieldSpans, fieldSpan{fieldStart, pos, closed, 0})
	}
	return recEnd, nlLen, true, nil
}

// decode returns the values of the fields found by scan, decoding quoted
// fields in place. lines tells whether the fields have a '\n'.
func (r *Reader) decode(lines bool) [][]byte {
	r.fields = r.fields[:0]
	for k, span := range r.fieldSpans {
		s := r.buf[span.start:span.end]
		if len(s) > 0 && s[0] == '"' {
			s = s[1:]
			if span.closed {
				s = s[:len(s)-1]
			}
			if lines && bytes.IndexByte(s, '\n') >= 0 {
				r.fieldSpans[k].lastNL = span.start + 2 + bytes.LastIndexByte(s, '\n')
			}
			s = unescape(s, 0)
		}
		r.fields = append(r.fields, s)
	}
	return r.fields
}

// fill moves the unprocessed bytes to the front of the buffer and reads more
// data, growing the buffer if it is full. An error that arrives with data is
// kept in r.readErr until that data has been parsed.
func (r *Reader) fill() error {
	if r.start > 0 {
		r.consumed += int64(r.start)
		if r.linesRow == r.rowsRead+1 {
			r.rowLines = 0 // the row is read again
		}
		n := copy(r.buf, r.buf[r.start:r.end])
		r.end = n
		r.shiftScan(r.start)
		r.start = 0
	}
	if r.end == len(r.buf) {
		if len(r.buf) == 0 {
			size := r.bufSize
			if r.maxBuf > 0 && size > r.maxBuf {
				size = r.maxBuf
			}
			s := slicePool.Get().(*readerSlices)
			r.slices, r.fields, r.fieldSpans, r.escapes, r.decoded = s, s.fields, s.fieldSpans, s.escapes, s.decoded
			r.buf = newBuffer(size)[:size]
		} else {
			if r.maxBuf > 0 && len(r.buf) >= r.maxBuf {
				return ErrRecordTooLarge
			}
			size := len(r.buf) * 2
			if r.maxBuf > 0 && size > r.maxBuf {
				size = r.maxBuf
			}
			nb := make([]byte, size)
			copy(nb, r.buf)
			freeBuffer(r.buf[:0])
			r.buf = nb
		}
	}
	for i := 0; i < maxEmptyReads; i++ {
		n, err := r.r.Read(r.buf[r.end:])
		r.end += n
		if err == io.EOF {
			r.eof = true
			return nil
		}
		if n > 0 {
			r.readErr = err
			return nil
		}
		if err != nil {
			return err
		}
	}
	return io.ErrNoProgress
}
