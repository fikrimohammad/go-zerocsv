package zerocsv

import "bytes"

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
	r.escapes = r.escapes[:0]
	pos, fieldStart := r.start, r.start
	long := false                    // search for the next delimiter directly
	nextNewline, nextQuote := -1, -1 // known positions; valid if not below pos

next:
	for pos < len(buf) {
		if long {
			if nextQuote < pos {
				if nextNewline < pos {
					nextNewline = indexFrom(buf, pos, '\n')
				}
				nextQuote = indexFrom(buf[:nextNewline], pos, '"')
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
				end, escaped := closingQuote(buf, p+1)
				if end+1 >= len(buf) {
					return fields, 0, fastIncomplete
				}
				field := buf[p+1 : end]
				// Up to the first escaped quote, only a '\r' needs decoding.
				first := escaped - (p + 1)
				if i := bytes.IndexByte(buf[p+1:escaped], '\r'); i >= 0 {
					first = i
				}
				if first < len(field) {
					r.escapes = append(r.escapes, escape{len(fields), first})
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

// closingQuote returns the index of the first '"' in b at or after i that is
// not part of an escaped pair, or len(b). escaped is the index of the first
// pair, or end if there is none.
func closingQuote(b []byte, i int) (end, escaped int) {
	i = indexQuote(b, i)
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
