package zerocsv

import (
	"bytes"
	"encoding/binary"
	"math/bits"
)

// The functions in this file handle eight bytes at a time, loaded into a
// uint64 ("word") with the first byte in the lowest bits.
//
// A byte is found in two steps. XOR with a word that repeats it turns every
// match into zero, and zeroBytes marks the zero bytes. For "ab,cd-,f" and ',':
//
//	text         a  b  ,  c  d  -  ,  f
//	bytes       61 62 2c 63 64 2d 2c 66
//	XOR 2c...   4d 4e 00 4f 48 01 00 4a
//	zeroBytes   00 00 80 00 00 00 80 00

// wordSize is the number of bytes in a word.
const wordSize = 8

// lowBits has every bit set except the highest bit of each byte.
const lowBits = 0x7f7f7f7f7f7f7f7f

// repeatByte returns a word in which every byte is c.
func repeatByte(c byte) uint64 {
	return uint64(c) * 0x0101010101010101
}

// zeroBytes returns a word with the highest bit set in each byte that is zero
// in x, and every other bit clear.
//
// Adding 0x7f to the low seven bits of a byte sets its highest bit unless they
// are all zero, and never carries into the next byte. Together with the byte's
// own highest bit, the result is clear only for a zero byte.
func zeroBytes(x uint64) uint64 {
	return ^((x&lowBits + lowBits) | x | lowBits)
}

// firstMatch returns the index of the first byte marked in a non-zero result
// of zeroBytes.
func firstMatch(mask uint64) int {
	return bits.TrailingZeros64(mask) / 8
}

// controlBytes returns a word with the highest bit set in the lowest byte of x
// that is below 0x0e, if there is one. Bytes after it can be marked too.
func controlBytes(x uint64) uint64 {
	return (x - repeatByte(0x0e)) &^ x &^ lowBits
}

// lowBytes returns a word with the highest bit set in each byte of x that is
// below 0x0e, and every other bit clear.
func lowBytes(x uint64) uint64 {
	return ^((x&lowBits + repeatByte(0x80-0x0e)) | x | lowBits)
}

// countMarks returns the number of bytes marked in a result of zeroBytes.
func countMarks(mask uint64) int {
	return int((mask >> 7) * 0x0101010101010101 >> 56)
}

// loadString returns the eight bytes of s that start at i.
func loadString(s string, i int) uint64 {
	_ = s[i+7]
	return uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
		uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
}

// loadBytes returns the eight bytes of b that start at i. Bytes after the end
// of b are zero.
func loadBytes(b []byte, i int) uint64 {
	if i+wordSize <= len(b) {
		return binary.LittleEndian.Uint64(b[i:])
	}
	var tail [wordSize]byte
	copy(tail[:], b[i:])
	return binary.LittleEndian.Uint64(tail[:])
}

// indexFrom returns the index of the first c in b at or after i, or len(b).
func indexFrom(b []byte, i int, c byte) int {
	if n := bytes.IndexByte(b[i:], c); n >= 0 {
		return i + n
	}
	return len(b)
}

// indexQuote is indexFrom for '"', faster if the quote is less than 32 bytes
// away.
func indexQuote(b []byte, i int) int {
	quotes := repeatByte('"')
	for n := 0; n < 4 && i+wordSize <= len(b); n++ {
		if m := zeroBytes(binary.LittleEndian.Uint64(b[i:]) ^ quotes); m != 0 {
			return i + firstMatch(m)
		}
		i += wordSize
	}
	return indexFrom(b, i, '"')
}

// maxWindow is the largest number of bytes that indexSpecial searches for
// each of its three bytes in turn. A window this size stays in the CPU cache.
const maxWindow = 16 << 10

// indexSpecial returns the index of the first delimiter, '"' or '\n' in b at
// or after i, or len(b).
func indexSpecial(b []byte, i int, delimiter byte) int {
	delimiters, quotes, newlines := repeatByte(delimiter), repeatByte('"'), repeatByte('\n')
	for n := 0; n < 4; n++ {
		if i >= len(b) {
			return len(b)
		}
		w := loadBytes(b, i)
		if m := zeroBytes(w^delimiters) | zeroBytes(w^quotes) | zeroBytes(w^newlines); m != 0 {
			return i + firstMatch(m)
		}
		i += wordSize
	}
	// The window starts small and doubles, so that the work is proportional
	// to the distance of the first match.
	for window := 4 * wordSize; i < len(b); {
		if window < maxWindow {
			window *= 2
		}
		end := i + window
		if end > len(b) {
			end = len(b)
		}
		w := b[i:end]
		found := false
		for _, c := range [3]byte{'\n', '"', delimiter} {
			if n := bytes.IndexByte(w, c); n >= 0 {
				w, found = w[:n], true
			}
		}
		if found {
			return i + len(w)
		}
		i = end
	}
	return len(b)
}

// unescape decodes the text between the quotes of a quoted field in place:
// `""` becomes `"` and "\r\n" becomes "\n". The first i bytes contain neither.
func unescape(b []byte, i int) []byte {
	quotes, returns := repeatByte('"'), repeatByte('\r')
	src, dst := i, i
	for src+wordSize <= len(b) {
		w := binary.LittleEndian.Uint64(b[src:])
		if r := zeroBytes(w ^ returns); r != 0 {
			if zeroBytes(w^quotes) != 0 {
				src, dst = unescapeBytes(b, src, dst, src+wordSize)
				continue
			}
			// Remove each '\r' that comes before a '\n', the highest first.
			crlf := r & (zeroBytes(w^repeatByte('\n')) >> 8)
			if r>>63 != 0 && src+wordSize < len(b) && b[src+wordSize] == '\n' {
				crlf |= 1 << 63
			}
			kept := wordSize
			for ; crlf != 0; crlf &^= 1 << (63 - bits.LeadingZeros64(crlf)) {
				n := (63 - bits.LeadingZeros64(crlf)) / 8
				before := uint64(1)<<(8*uint(n)) - 1
				w = w&before | w>>8&^before
				kept--
			}
			src += wordSize
			binary.LittleEndian.PutUint64(b[dst:], w)
			dst += kept
			continue
		}
		kept := wordSize // number of bytes in w that belong to the value
		src += wordSize
		for m := zeroBytes(w ^ quotes); m != 0; m &= m - 1 {
			n := firstMatch(m)
			if n == kept-1 {
				if src < len(b) && b[src] == '"' {
					src++ // the second quote is in the next word
				}
				break
			}
			if rest := m & (m - 1); rest != 0 && firstMatch(rest) == n+1 {
				// Remove byte n from w. Byte n is then the second quote.
				before := uint64(1)<<(8*uint(n)) - 1
				w = w&before | w>>8&^before
				m = rest >> 8
				kept--
			}
		}
		// Every byte up to src has been loaded, and dst+wordSize <= src.
		binary.LittleEndian.PutUint64(b[dst:], w)
		dst += kept
	}
	_, dst = unescapeBytes(b, src, dst, len(b))
	return b[:dst]
}

// unescapeBytes is unescape for the bytes from src to end, which it moves to
// dst. It returns the next positions. The new src can be end+1.
func unescapeBytes(b []byte, src, dst, end int) (int, int) {
	for src < end {
		c := b[src]
		if src+1 < len(b) && (c == '"' && b[src+1] == '"' || c == '\r' && b[src+1] == '\n') {
			src++
			c = b[src]
		}
		b[dst] = c
		src++
		dst++
	}
	return src, dst
}
