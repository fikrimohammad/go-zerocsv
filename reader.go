package zerocsv

import (
	"bytes"
	"errors"
	"io"
	"sync"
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
}

// readerSlices holds the slices of a Reader between uses, in slicePool.
type readerSlices struct {
	fields     [][]byte
	fieldSpans []fieldSpan
	escapes    []escape
	decoded    []byte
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
}

// span is the range [from, to) of buf.
type span struct {
	from, to int
}

// escape locates the first escaped quote or '\r' in the value of a field.
type escape struct {
	field  int // index in Reader.fields
	offset int // index in the field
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
	if !validDelim(rd.delimiter) {
		rd.err = ErrInvalidDelim
	}
}

// next returns the fields of the next record, or io.EOF when no records
// remain. The fields are nil unless a record was read, which includes a record
// with ErrFieldCount.
func (r *Reader) next() ([][]byte, error) {
	if r.err != nil {
		return nil, r.err
	}
	for {
		if !r.suspended.active && (!r.skipLine || r.skipBadLine()) {
			result := r.scanFast()
			if result == fastDone {
				r.rowsRead++
				return r.fields, r.checkFieldCount(len(r.fields))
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
			// The next scan skips the rest of the line.
			r.start, r.skipLine = recEnd, true
			r.rowsRead++
			if r.quoteErr == nil {
				r.quoteErr = err
			}
			return nil, err
		}
		if complete {
			if recEnd == r.start {
				// Skip blank lines.
				r.start = recEnd + nlLen
				continue
			}
			fields := r.decode()
			r.start = recEnd + nlLen
			r.rowsRead++
			return fields, r.checkFieldCount(len(fields))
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
	r.buf, r.start, r.end = nil, 0, 0
	if s := r.slices; s != nil && cap(r.fields) <= maxPooledFields && cap(r.decoded) <= maxPooledDecoded {
		fields := r.fields[:cap(r.fields)]
		for i := range fields {
			fields[i] = nil // the views must not keep other buffers in use
		}
		*s = readerSlices{fields[:0], r.fieldSpans[:0], r.escapes[:0], r.decoded[:0]}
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
// after it.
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
			if errors.Is(err, ErrFieldCount) {
				records.add(store.add(rec))
			}
			return records.records(), err
		}
		records.add(store.add(rec))
	}
}

// checkFieldCount returns ErrFieldCount if n differs from the expected number
// of fields. If that number is 0, it is set to n.
func (r *Reader) checkFieldCount(n int) error {
	if r.fieldsPerRecord > 0 {
		if n != r.fieldsPerRecord {
			return ErrFieldCount
		}
	} else if r.fieldsPerRecord == 0 {
		r.fieldsPerRecord = n
	}
	return nil
}

// Error returns the first error encountered while reading, or nil if none has
// occurred. A bad quote is still reported after Read has continued past it.
// io.EOF and ErrFieldCount are not reported.
func (r *Reader) Error() error {
	if r.quoteErr != nil {
		return r.quoteErr
	}
	return r.err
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
	pos := r.start
	fieldStart := r.start
	inQuotes := false
	closedAt := -1 // position of the current field's closing quote, if closed
	if r.suspended.active {
		pos, fieldStart, inQuotes = r.suspended.pos, r.suspended.fieldStart, r.suspended.inQuotes
		r.suspended.active = false
	} else {
		r.fieldSpans = r.fieldSpans[:0]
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
				inQuotes = true
				pos++
				continue
			}
			if r.lazyQuotes {
				pos++
				continue
			}
			return pos, 0, false, ErrBareQuote
		case r.delimiter:
			r.recordSpan(fieldStart, pos, closedAt == pos-1)
			pos++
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

// suspend saves the state of a scan that needs more data and returns scan's
// incomplete result. pos is the first byte whose meaning depends on data that
// has not arrived.
func (r *Reader) suspend(pos, fieldStart int, inQuotes bool) (int, int, bool, error) {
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

// recordSpan adds the field buf[fieldStart:pos] to r.fieldSpans.
func (r *Reader) recordSpan(fieldStart, pos int, closed bool) {
	r.fieldSpans = append(r.fieldSpans, fieldSpan{start: fieldStart, end: pos, closed: closed})
}

// recordField adds the last field of a record and returns scan's complete
// result. A blank line adds no field.
func (r *Reader) recordField(recEnd, nlLen int, fieldStart, pos int, closed bool) (int, int, bool, error) {
	if pos != fieldStart || len(r.fieldSpans) != 0 {
		r.recordSpan(fieldStart, pos, closed)
	}
	return recEnd, nlLen, true, nil
}

// decode returns the values of the fields found by scan.
func (r *Reader) decode() [][]byte {
	r.fields = r.fields[:0]
	for i := range r.fieldSpans {
		s := &r.fieldSpans[i]
		r.appendField(s.start, s.end, s.closed)
	}
	return r.fields
}

// appendField appends the value of the field buf[fstart:fend] to r.fields,
// decoding a quoted field in place. stripQuote reports whether the field ends
// with a closing quote.
func (r *Reader) appendField(fstart, fend int, stripQuote bool) {
	s := r.buf[fstart:fend]
	if len(s) > 0 && s[0] == '"' {
		s = s[1:]
		if stripQuote {
			s = s[:len(s)-1]
		}
		s = unescape(s, 0)
	}
	r.fields = append(r.fields, s)
}

// fill moves the unprocessed bytes to the front of the buffer and reads more
// data, growing the buffer if it is full. An error that arrives with data is
// kept in r.readErr until that data has been parsed.
func (r *Reader) fill() error {
	if r.start > 0 {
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
