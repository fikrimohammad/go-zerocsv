package zerocsv

// The functions in this file handle eight bytes at a time, loaded into a
// uint64 with the first byte in the lowest bits.

const lowBits = 0x7f7f7f7f7f7f7f7f

// repeatByte returns a word in which every byte is c.
func repeatByte(c byte) uint64 {
	return uint64(c) * 0x0101010101010101
}

// zeroBytes returns a word with the highest bit set in each byte that is zero
// in x, and every other bit clear. To find a byte c in a word w, pass
// w^repeatByte(c).
func zeroBytes(x uint64) uint64 {
	return ^((x&lowBits + lowBits) | x | lowBits)
}

// loadString returns the eight bytes of s that start at i.
func loadString(s string, i int) uint64 {
	_ = s[i+7]
	return uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
		uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
}
