// ports: sites/discord-bot/src/discord/interactions-endpoint.test.ts, "request size"
package lib

import (
	"bytes"
	"fmt"
	"io"
	"testing"
)

func TestIsDeclaredLengthWithin(t *testing.T) {
	for _, tc := range []struct {
		length   string
		present  bool
		expected bool
	}{
		{"", false, true},
		{"10", true, true},
		{"11", true, false},
		{"1e1", true, false},
		{"10, 10", true, false},
		{"", true, false},
		{"-1", true, false},
		{" 10", true, false},
		{"0000000000000010", true, false},
	} {
		t.Run(fmt.Sprintf("reads a declared length of %q (present %t) against 10 as %t", tc.length, tc.present, tc.expected), func(t *testing.T) {
			if got := IsDeclaredLengthWithin(tc.length, tc.present, 10); got != tc.expected {
				t.Errorf("IsDeclaredLengthWithin = %t, want %t", got, tc.expected)
			}
		})
	}
}

// chunks hands out one chunk per Read and counts how many it was asked for.
type chunks struct {
	parts [][]byte
	pulls int
}

func (c *chunks) Read(p []byte) (int, error) {
	if len(c.parts) == 0 {
		return 0, io.EOF
	}
	c.pulls++
	n := copy(p, c.parts[0])
	c.parts = c.parts[1:]
	return n, nil
}

func TestReadBodyWithin(t *testing.T) {
	t.Run("keeps the exact bytes, and stops past the limit", func(t *testing.T) {
		small := &chunks{parts: [][]byte{{0xff, 0x00}, {0x7b}}}
		large := &chunks{}
		for range 100 {
			large.parts = append(large.parts, make([]byte, 4))
		}

		got, ok, err := ReadBodyWithin(small, 10)
		if err != nil || !ok || !bytes.Equal(got, []byte{0xff, 0x00, 0x7b}) {
			t.Errorf("small body = %v, %t, %v", got, ok, err)
		}
		if _, ok, err := ReadBodyWithin(large, 10); ok || err != nil {
			t.Errorf("large body: ok = %t, err = %v", ok, err)
		}
		if large.pulls != 3 {
			t.Errorf("a body past the limit was read %d times, want 3", large.pulls)
		}
	})

	t.Run("accepts a body of exactly the limit and refuses one byte more", func(t *testing.T) {
		if got, ok, _ := ReadBodyWithin(bytes.NewReader(make([]byte, 10)), 10); !ok || len(got) != 10 {
			t.Errorf("a body of the limit: %d bytes, %t", len(got), ok)
		}
		if _, ok, _ := ReadBodyWithin(bytes.NewReader(make([]byte, 11)), 10); ok {
			t.Error("a body one byte over the limit was accepted")
		}
	})

	t.Run("reads no body as an empty one", func(t *testing.T) {
		got, ok, err := ReadBodyWithin(nil, 10)
		if err != nil || !ok || len(got) != 0 {
			t.Errorf("nil body = %v, %t, %v", got, ok, err)
		}
	})
}
