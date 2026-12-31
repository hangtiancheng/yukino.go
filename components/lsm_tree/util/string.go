package util

func SharedPrefixLen(a, b []byte) int {
	var i int
	for ; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			break
		}
	}
	return i
}

func GetSeparatorBetween(a, b []byte) []byte {
	if len(b) == 0 {
		return b
	}

	if len(a) == 0 {
		separator := make([]byte, len(b))
		copy(separator, b)
		if separator[len(separator)-1] == 0 {
			// Decrementing would underflow to 0xFF and produce a separator
			// greater than b; a proper prefix of b is strictly smaller.
			return separator[:len(separator)-1]
		}
		separator[len(separator)-1]--
		return separator
	}

	return a
}
