package model

import (
	"context"
	"slices"
	"sync"
)

// Notes collect hints that do not fail a request but that the user should
// see, e.g. that the hub was not reachable while the alarm history was
// listed. The API carries them as response headers, the CLI prints them on
// stderr.
type Notes struct {
	mu   sync.Mutex
	list []string
}

type notesKey struct{}

// WithNotes returns a context that collects the notes added below it.
func WithNotes(ctx context.Context) (context.Context, *Notes) {
	n := &Notes{}
	return context.WithValue(ctx, notesKey{}, n), n
}

// AddNote records a note in ctx's collector; without one it is dropped.
func AddNote(ctx context.Context, note string) {
	if n, ok := ctx.Value(notesKey{}).(*Notes); ok {
		n.mu.Lock()
		n.list = append(n.list, note)
		n.mu.Unlock()
	}
}

// List returns the notes so far.
func (n *Notes) List() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.list)
}

type releaseKey struct{}

// WithRelease attaches release to ctx: code that is about to wait for a
// long time (an export waiting for the borg slot) calls Release, so that the
// caller's place among the few concurrent remote requests is free
// meanwhile. release must be safe to call more than once.
func WithRelease(ctx context.Context, release func()) context.Context {
	return context.WithValue(ctx, releaseKey{}, release)
}

// Release calls the release function attached to ctx, if any.
func Release(ctx context.Context) {
	if f, ok := ctx.Value(releaseKey{}).(func()); ok {
		f()
	}
}
