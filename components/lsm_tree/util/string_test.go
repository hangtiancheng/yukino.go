package util

import (
	"bytes"
	"testing"
)

func Test_SharedPrefixLen(t *testing.T) {
	if got := SharedPrefixLen([]byte("a"), nil); got != 0 {
		t.Errorf("SharedPrefixLen(a, nil), expect: 0, got: %d", got)
	}
	if got := SharedPrefixLen([]byte("ab"), []byte("abc")); got != 2 {
		t.Errorf("SharedPrefixLen(ab, abc), expect: 2, got: %d", got)
	}
	if got := SharedPrefixLen([]byte("ab"), []byte("c")); got != 0 {
		t.Errorf("SharedPrefixLen(ab, c), expect: 0, got: %d", got)
	}
}

func Test_GetSeparatorBetween(t *testing.T) {
	if got := GetSeparatorBetween(nil, []byte("b")); !bytes.Equal(got, []byte("a")) {
		t.Errorf("GetSeparatorBetween(nil, b), expect: a, got: %s", got)
	}
	if got := GetSeparatorBetween([]byte("abcd"), []byte("abcde")); !bytes.Equal(got, []byte("abcd")) {
		t.Errorf("GetSeparatorBetween(abcd, abcde), expect: abcd, got: %s", got)
	}
	if got := GetSeparatorBetween([]byte("abcd"), []byte("abce")); !bytes.Equal(got, []byte("abcd")) {
		t.Errorf("GetSeparatorBetween(abcd, abce), expect: abcd, got: %s", got)
	}
	if got := GetSeparatorBetween(nil, nil); len(got) != 0 {
		t.Errorf("GetSeparatorBetween(nil, nil), expect empty, got: %s", got)
	}
	if got := GetSeparatorBetween([]byte("a"), nil); len(got) != 0 {
		t.Errorf("GetSeparatorBetween(a, nil), expect empty, got: %s", got)
	}
}

func Test_GetSeparatorBetween_NulLastByte(t *testing.T) {
	// Decrementing a trailing 0x00 would underflow to 0xFF and produce a
	// separator greater than b; the separator must always be < b.
	if got := GetSeparatorBetween(nil, []byte("a\x00")); !bytes.Equal(got, []byte("a")) {
		t.Errorf("GetSeparatorBetween(nil, a\\x00), expect: a, got: %q", got)
	}
	if got := GetSeparatorBetween(nil, []byte{0x00}); len(got) != 0 {
		t.Errorf("GetSeparatorBetween(nil, \\x00), expect empty, got: %q", got)
	}
	if got := GetSeparatorBetween(nil, []byte("ab\x00")); !bytes.Equal(got, []byte("ab")) {
		t.Errorf("GetSeparatorBetween(nil, ab\\x00), expect: ab, got: %q", got)
	}
}
