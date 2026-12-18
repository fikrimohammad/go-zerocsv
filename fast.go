package zerocsv

import (
	"bytes"
	"encoding/binary"
)

// fastResult is the result of scanFast.
type fastResult int

const (
	fastDone       fastResult = iota // r.fields holds the record
	fastGeneral                      // scan must parse the record
	fastIncomplete                   // the record needs more data than buffered
)

// longField is the field length from which scanFast searches for the next
// delimiter with bytes.IndexByte.
const longField = 48

// scanFast parses the next record if it is well formed and completely
// buffered. It then stores the values of the fields in r.fields and moves
// r.start past the record. Otherwise the buffered data is unchanged.
//
// After fastIncomplete, scan cannot complete or reject the record either, unless
// the input has ended.
func (r *Reader) scanFast() fastResult {
	fields, end, result := r.parseFast(r.fields[:0])
	r.fields = fields
	if result == fastDone {
		for _, e := range r.escapes {
			fields[e.field] = unescape(fields[e.field], e.offset)
		}
		r.start = end
	}
	return result
}

// parseFast appends the fields of the next record to fields, with the escapes
// in r.escapes not decoded yet. end is the index after the record.
func (r *Reader) parseFast(fields [][]byte) (_ [][]byte, end int, _ fastResult) {
	buf := r.buf[:r.end]
	delimiters, quotes, newlines := repeatByte(r.delimiter), repeatByte('"'), repeatByte('\n')
	r.escapes, r.decoded = r.escapes[:0], r.decoded[:0]
	pos, fieldStart := r.start, r.start
	long := false                    // search for the next delimiter directly
	nextNewline, nextQuote := -1, -1 // known positions; valid if not below pos

next:
	for pos < len(buf) {
		if long {
			if nextQuote < pos {
				from := pos
				if nextNewline < pos {
					if r.plain.from <= pos && pos < r.plain.to {
						from = r.plain.to
					}
					nextNewline = indexFrom(buf, from, '\n')
				}
				nextQuote = indexFrom(buf[:nextNewline], from, '"')
				if nextNewline == len(buf) {
					if nextQuote < len(buf) {
						// scan reports a bad quote before more data is read.
						return fields, 0, fastGeneral
					}
					r.plain = span{pos, len(buf)}
					return fields, 0, fastIncomplete
				}
			}
			// No quote or newline is in buf[pos:nextQuote].
			i := bytes.IndexByte(buf[pos:nextQuote], r.delimiter)
			if i < 0 {
				pos, long = nextQuote, false
				continue
			}
			pos += i
			fields = append(fields, buf[fieldStart:pos])
			long = pos-fieldStart >= longField
			pos++
			fieldStart = pos
			continue
		}

		w := loadBytes(buf, pos)
		m := zeroBytes(w^delimiters) | zeroBytes(w^quotes) | zeroBytes(w^newlines)
		if m == 0 {
			pos += wordSize
			long = pos-fieldStart >= longField
			continue
		}
		for ; m != 0; m &= m - 1 {
			p := pos + firstMatch(m)
			switch buf[p] {
			case '\n':
				end := p
				if end > fieldStart && buf[end-1] == '\r' {
					end--
				}
				if end == fieldStart && len(fields) == 0 {
					return fields, 0, fastGeneral // blank line
				}
				return append(fields, buf[fieldStart:end]), p + 1, fastDone
			case '"':
				if p != fieldStart {
					if r.lazyQuotes {
						continue // literal quote
					}
					return fields, 0, fastGeneral
				}
				field, end := r.quoted(buf, p+1, len(fields))
				if end+1 >= len(buf) {
					return fields, 0, fastIncomplete
				}
				fields = append(fields, field)
				p = end + 1
				if buf[p] == r.delimiter {
					pos = p + 1
					fieldStart = pos
					continue next
				}
				if buf[p] == '\r' && p+1 < len(buf) {
					p++
				}
				if buf[p] != '\n' {
					return fields, 0, fastGeneral
				}
				return fields, p + 1, fastDone
			default:
				fields = append(fields, buf[fieldStart:p])
				long = p-fieldStart >= longField
				fieldStart = p + 1
				if long {
					pos = fieldStart
					continue next
				}
			}
		}
		pos += wordSize
	}
	return fields, 0, fastIncomplete
}

// maxDecoded is the length of quoted text up to which an escaped quote is
// decoded into Reader.decoded during the search for the closing quote.
const maxDecoded = 256

// quoted returns the value of the quoted field whose text starts at buf[i],
// and the index of its closing quote, or len(buf). A value with an escaped
// quote is decoded into r.decoded if it is short enough; otherwise the first
// '\r' or escaped quote is recorded in r.escapes for field n.
func (r *Reader) quoted(buf []byte, i, n int) (field []byte, end int) {
	start := i
	quotes, returns := repeatByte('"'), repeatByte('\r')
	for k := 0; k < 4 && i+wordSize <= len(buf); k++ {
		w := binary.LittleEndian.Uint64(buf[i:])
		if m := zeroBytes(w^quotes) | zeroBytes(w^returns); m != 0 {
			p := i + firstMatch(m)
			if buf[p] == '"' && p+1 < len(buf) {
				if buf[p+1] != '"' {
					return buf[start:p], p
				}
				if field, end, ok := r.decodeQuoted(buf, start, p); ok {
					return field, end
				}
			}
			i = p
			break
		}
		i += wordSize
	}
	end, first := closingQuote(buf, i)
	if j := bytes.IndexByte(buf[i:first], '\r'); j >= 0 {
		first = i + j
	}
	if first < end {
		r.escapes = append(r.escapes, escape{n, first - start})
	}
	return buf[start:end], end
}

// decodeQuoted appends the value of the quoted text that starts at buf[start]
// to r.decoded and returns it with the index of the closing quote. buf[p] and
// buf[p+1] are the first escaped quote. ok is false if the text has a '\r',
// is longer than maxDecoded, or reaches the last eight bytes of buf.
func (r *Reader) decodeQuoted(buf []byte, start, p int) (field []byte, end int, ok bool) {
	if p-start > maxDecoded {
		return nil, 0, false
	}
	d := r.decoded
	if cap(d)-len(d) < maxDecoded+2*wordSize {
		// Values decoded before keep the old array.
		d = make([]byte, 0, 2*cap(d)+maxDecoded+2*wordSize)
	}
	r.decoded = d
	n := len(d)
	d = append(d, buf[start:p+1]...)
	quotes, returns := repeatByte('"'), repeatByte('\r')
	for i := p + 2; i+wordSize <= len(buf) && i-start <= maxDecoded; {
		w := binary.LittleEndian.Uint64(buf[i:])
		k := len(d)
		binary.LittleEndian.PutUint64(d[k:k+wordSize], w)
		m := zeroBytes(w^quotes) | zeroBytes(w^returns)
		if m == 0 {
			d = d[:k+wordSize]
			i += wordSize
			continue
		}
		q := i + firstMatch(m)
		if buf[q] != '"' || q+1 >= len(buf) {
			break
		}
		d = d[:k+q-i]
		if buf[q+1] != '"' {
			r.decoded = d
			return d[n:], q, true
		}
		d = d[:len(d)+1] // the first quote of the pair, already copied
		i = q + 2
	}
	return nil, 0, false
}

// closingQuote returns the index of the first '"' in b at or after i that is
// not part of an escaped pair, or len(b). escaped is the index of the first
// pair, or end if there is none.
func closingQuote(b []byte, i int) (end, escaped int) {
	i = indexFrom(b, i, '"')
	if i+1 >= len(b) || b[i+1] != '"' {
		return i, i
	}
	escaped = i
	i += 2
	quotes := repeatByte('"')
	for i < len(b) {
		m := zeroBytes(loadBytes(b, i) ^ quotes)
		next := i + wordSize
		for m != 0 {
			p := i + firstMatch(m)
			if p+1 >= len(b) || b[p+1] != '"' {
				return p, escaped
			}
			if p+2 > next {
				next = p + 2 // the pair ends in the next word
			}
			m &= m - 1
			m &= m - 1
		}
		i = next
	}
	return len(b), escaped
}
