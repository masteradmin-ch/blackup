package capped

import (
	"errors"
	"testing"
)

func TestBufferRefusesToGrowBeyondItsLimit(t *testing.T) {
	c := New(4)
	if n, err := c.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := c.Write([]byte("de")); n != 0 || !errors.Is(err, ErrTooLarge) || string(c.Bytes()) != "abc" {
		t.Fatal(n, err, string(c.Bytes()))
	}
	if _, err := c.Write([]byte("d")); err != nil || string(c.Bytes()) != "abcd" {
		t.Fatal(err)
	}
}
