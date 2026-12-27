// Package capped is a buffer that refuses to grow beyond a limit, for
// answers of a peer that is not trusted (e.g. a hub's JSON).
package capped

import (
	"bytes"
	"errors"
)

// ErrTooLarge is returned by Write once the limit would be passed.
var ErrTooLarge = errors.New("the answer is too large")

// Buffer collects at most max bytes.
type Buffer struct {
	b   bytes.Buffer
	max int
}

func New(max int) *Buffer { return &Buffer{max: max} }

// Write appends p, or nothing and ErrTooLarge if that would pass the limit.
func (c *Buffer) Write(p []byte) (int, error) {
	if c.b.Len()+len(p) > c.max {
		return 0, ErrTooLarge
	}
	return c.b.Write(p)
}

func (c *Buffer) Bytes() []byte { return c.b.Bytes() }
