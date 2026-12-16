package zerocsv

import (
	"bytes"
	"errors"
	"io"
)

// Reader reads CSV records with zero allocations per record.
//
// The input buffer and the field slice are allocated once in NewReader and
// reused for the lifetime of the Reader. Read returns records lazily one at
// a time with zero heap allocations, while ReadAll eagerly reads all remaining
// records into a slice of owned Records.
type Reader struct {
	r          io.Reader
	delimiter  byte
	lazyQuotes bool

	fieldsPerRecord int // expected fields per record; see WithFieldsPerRecord
	maxBuf          int // buffer size cap; see WithMaxBufferSize
	bufSize         int // initial buffer size; see WithBufferSize
	rowsRead        int // rows read so far, including bad ones; backs IsFirst

	buf   []byte // reusable input buffer
	start int    // first unprocessed byte
	end   int    // number of valid bytes in buf
	eof   bool

	suspended scanState // where scan continues once more data has arrived
	skipLine  bool      // rest of the line at start belongs to a bad row
	readErr   error     // read error that arrived with data; see fill

	err        error       // sticky error
	quoteErr   error       // first bad quote; reading continues after it
	fields     [][]byte    // reused field views
	fieldSpans []fieldSpan // field boundaries recorded by scan, consumed by decode
}

// fieldSpan describes one field of the record currently being scanned, as a
// half-open interval [start, end) into buf. closed reports whether the field
// ends with a genuine closing quote, which is excluded from the decoded value.
type fieldSpan struct {
	start  int
	end    int
	closed bool
}

// scanState is the position of a scan that ran out of data. Resuming from it,
// rather than from the start of the record, keeps parse time linear in the
// record size. The offsets are into buf, so fill adjusts them when it moves
// the data.
//
// The position of a closing quote is not part of it: a quote is only known to
// close a field once the byte after it has arrived, and scan then finishes the
// field without stopping.
type scanState struct {
	active     bool
	pos        int // first byte whose meaning is not yet decided
	fieldStart int
	inQuotes   bool
}

// maxEmptyReads is the number of consecutive reads without data or error
// after which the Reader gives up, the same limit as package bufio.
const maxEmptyReads = 100

// NewReader returns a Reader that parses CSV records from r, applying opts.
// An invalid delimiter marks the Reader as failed; Read, ReadAll and Error
// report the error.
func NewReader(r io.Reader, opts ...Option) *Reader {
	o := defaultOptions()
	for _, opt := range opts {
		opt(o)
	}
	rd := &Reader{
		r:               r,
		delimiter:       o.delimiter,
		lazyQuotes:      o.lazyQuotes,
		fieldsPerRecord: o.fieldsPerRecord,
		maxBuf:          o.maxBuf,
		bufSize:         o.bufSize,
	}
	if !validDelim(o.delimiter) {
		rd.err = ErrInvalidDelim
	}
	return rd
}

// next parses and returns the fields of the next record, or io.EOF when no
// records remain. The fields are nil unless a record was read, which includes
// a record returned together with ErrFieldCount.
func (r *Reader) next() ([][]byte, error) {
	if r.err != nil {
		return nil, r.err
	}
	for {
		recEnd, nlLen, complete, err := r.scan()
		if err != nil {
			// A bad quote. Report it without waiting for the rest of its
			// line, which may not have arrived; the next scan skips it.
			r.start, r.skipLine = recEnd, true
			r.rowsRead++
			if r.quoteErr == nil {
				r.quoteErr = err
			}
			return nil, err
		}
		if complete {
			if recEnd == r.start {
				// Blank line: skip, like the standard library does.
				r.start = recEnd + nlLen
				continue
			}
			fields := r.decode()
			r.start = recEnd + nlLen
			r.rowsRead++
			return fields, r.checkFieldCount(len(fields))
		}
		if r.eof {
			return nil, io.EOF
		}
		if r.readErr != nil {
			r.err = r.readErr
			return nil, r.err
		}
		if err := r.fill(); err != nil {
			r.err = err
			return nil, err
		}
	}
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
// If no more records remain, Read returns a zero Record with io.EOF.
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

// ReadAll reads all remaining records from r into a slice of Records.
// Each Record in the returned slice owns its field data and remains valid
// indefinitely. A successful call returns err == nil (io.EOF is treated as
// normal completion).
//
// If an error (such as ErrFieldCount or a parse error) is encountered,
// ReadAll stops immediately and returns the records read so far along with
// the error. This differs from encoding/csv, which returns no records. Unless
// the error is final (see Read), another call continues after it.
func (r *Reader) ReadAll() ([]Record, error) {
	if r.err != nil {
		return nil, r.err
	}
	var records []Record
	for {
		rec, err := r.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return records, nil
			}
			if errors.Is(err, ErrFieldCount) {
				records = append(records, rec.clone())
			}
			return records, err
		}
		records = append(records, rec.clone())
	}
}

// checkFieldCount enforces the expected fields per record. A positive count
// requires every record to match it and returns ErrFieldCount otherwise; a
// zero count is learned from the first record. Blank lines never reach this
// check because next skips them before decode.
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
// io.EOF and ErrFieldCount are not reported here. A Reader configured with an
// invalid delimiter is failed from the start.
func (r *Reader) Error() error {
	if r.quoteErr != nil {
		return r.quoteErr
	}
	return r.err
}

// FieldsPerRecord returns the expected number of fields per record. It
// reflects the value configured with WithFieldsPerRecord: with
// auto-detection (the default) it is 0 until the first record is read, after
// which it is the field count learned from that record; a negative value
// means no check is in effect.
func (r *Reader) FieldsPerRecord() int {
	return r.fieldsPerRecord
}

// scan locates the end of the next record starting at r.start, recording the
// boundary of each field into r.fieldSpans as it goes. It returns the index
// of the line terminator, the terminator length (1 or 2 for CRLF), and
// whether a complete record was found. A (false, nil) result means the record
// spans the current buffer and more data is needed, in which case the next
// call continues where this one stopped; when eof is set it means no data
// remains and Read returns io.EOF. With an error, recEnd is a position
// on the line that has to be skipped.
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
						// Only the next read tells whether this is the end of
						// input, so it must not be skipped yet.
						return r.suspend(pos, fieldStart, inQuotes)
					}
					// Trailing '\r' at EOF is a stripped terminator, even
					// inside quotes, matching the standard library.
					if r.lazyQuotes {
						return r.recordField(pos, 1, fieldStart, pos, closedAt == pos-1)
					}
					return pos, 0, false, ErrQuote
				}
				pos++
				continue
			}
			// Decide what this quote does by peeking at the next byte.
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
						// The '\r' is the last byte of input; the stdlib
						// strips it, so the quote closes the field.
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
			// The quote is the last buffered byte; a following byte may still
			// arrive. At EOF it closes the field.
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
			// '\r' is the last buffered byte; a following '\n' may arrive in
			// the next chunk. At EOF it is a stripped terminator.
			if r.eof {
				return r.recordField(pos, 1, fieldStart, pos, closedAt == pos-1)
			}
			return r.suspend(pos, fieldStart, inQuotes)
		default:
			pos++
		}
	}

	if r.eof {
		if pos == r.start {
			// No data at all in this buffer; Read reports io.EOF.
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

// skipBadLine moves r.start past the rest of a line with a bad quote and
// reports whether the end of the line was found. Like encoding/csv, only '\n'
// ends the line. Skipped data is discarded at once, so a long line does not
// grow the buffer.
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
// "incomplete" result. pos must be the first byte whose meaning depends on
// data that has not arrived yet.
func (r *Reader) suspend(pos, fieldStart int, inQuotes bool) (int, int, bool, error) {
	r.suspended = scanState{
		active:     true,
		pos:        pos,
		fieldStart: fieldStart,
		inQuotes:   inQuotes,
	}
	return 0, 0, false, nil
}

// shiftScan moves the state of a suspended scan back by n bytes, to match data
// moved to the front of the buffer.
func (r *Reader) shiftScan(n int) {
	r.suspended.pos -= n
	r.suspended.fieldStart -= n
	for i := range r.fieldSpans {
		r.fieldSpans[i].start -= n
		r.fieldSpans[i].end -= n
	}
}

// recordSpan records the field buf[fieldStart:pos] into r.fieldSpans. closed
// reports whether the field ends with a genuine closing quote.
func (r *Reader) recordSpan(fieldStart, pos int, closed bool) {
	r.fieldSpans = append(r.fieldSpans, fieldSpan{start: fieldStart, end: pos, closed: closed})
}

// recordField records the final field of the record ending at recEnd with a
// terminator of length nlLen (0 for a final record without a trailing
// newline) and returns a complete record. A blank line records no fields and
// is skipped by Read.
func (r *Reader) recordField(recEnd, nlLen int, fieldStart, pos int, closed bool) (int, int, bool, error) {
	if pos != fieldStart || len(r.fieldSpans) != 0 {
		r.recordSpan(fieldStart, pos, closed)
	}
	return recEnd, nlLen, true, nil
}

// decode converts the spans recorded by scan into r.fields, decoding quoted
// fields in place.
func (r *Reader) decode() [][]byte {
	r.fields = r.fields[:0]
	for i := range r.fieldSpans {
		s := &r.fieldSpans[i]
		r.appendField(s.start, s.end, s.closed)
	}
	return r.fields
}

// appendField stores the field buf[fstart:fend] as a string view, decoding it
// in place if it is quoted. stripQuote is true when the field ends with a
// genuine closing quote (which is therefore excluded from the value).
func (r *Reader) appendField(fstart, fend int, stripQuote bool) {
	var s []byte
	switch {
	case fstart < fend && r.buf[fstart] == '"':
		src := fstart + 1
		stop := fend
		if stripQuote {
			stop--
		}
		dst := fstart
		for src < stop {
			c := r.buf[src]
			if c == '"' && src+1 < stop && r.buf[src+1] == '"' {
				src += 2 // collapsed ""
			} else if c == '\r' && src+1 < stop && r.buf[src+1] == '\n' {
				src++ // normalize \r\n to \n, like the standard library
				continue
			} else {
				src++
			}
			r.buf[dst] = c
			dst++
		}
		s = r.buf[fstart:dst]
	case fstart < fend:
		s = r.buf[fstart:fend]
	}
	r.fields = append(r.fields, s)
}

// fill moves unprocessed bytes to the front of the buffer and reads more data.
// An error that arrives together with data is kept in r.readErr, so that the
// records in that data are returned before the error.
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
			r.buf = make([]byte, size)
		} else {
			if r.maxBuf > 0 && len(r.buf) >= r.maxBuf {
				// The current record spans the whole buffer and the cap would
				// not let it grow any further; it cannot be parsed in memory.
				return ErrRecordTooLarge
			}
			size := len(r.buf) * 2
			if r.maxBuf > 0 && size > r.maxBuf {
				size = r.maxBuf
			}
			nb := make([]byte, size)
			copy(nb, r.buf)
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
