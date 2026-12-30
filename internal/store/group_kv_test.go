package store

import (
	"bytes"
	"testing"
)

func TestPrefixEnd(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want []byte
	}{
		{"the last byte is incremented", []byte("ab"), []byte("ac")},
		{"trailing 0xff bytes are dropped before incrementing", []byte("a\xff"), []byte("b")},
		{"a prefix of only 0xff bytes has no end", []byte("\xff\xff"), nil},
		{"an empty prefix has no end", []byte{}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := prefixEnd(c.in)
			if !bytes.Equal(got, c.want) || (got == nil) != (c.want == nil) {
				t.Fatalf("prefixEnd(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestPrefixEndLeavesItsInputAlone(t *testing.T) {
	in := []byte("ab")
	prefixEnd(in)
	if string(in) != "ab" {
		t.Fatalf("input changed to %q", in)
	}
}
