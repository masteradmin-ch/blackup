package model

import "time"

// AsideSet is a set of ignored files that were in folders deleted or renamed on
// another device. It is kept on this device until Until.
type AsideSet struct {
	PoolID string
	Pool   string
	Folder string // absolute, where the files are now
	// Paths are the folders deleted elsewhere (pool-relative), at most 3, and
	// More is how many there are besides. Where that is not known any more they
	// are the names at the top of the set.
	Paths []string
	More  int
	At    time.Time
	Until time.Time
}
