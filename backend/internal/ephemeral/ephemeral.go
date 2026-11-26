// Package ephemeral is a tiny TTL map for short-lived server state
// (confirmation tokens, OAuth state). Single-replica by design.
package ephemeral

import (
	"sync"
	"time"
)

type entry[V any] struct {
	v   V
	exp time.Time
}

type Map[V any] struct {
	mu sync.Mutex
	m  map[string]entry[V]
}

func New[V any]() *Map[V] { return &Map[V]{m: map[string]entry[V]{}} }

func (e *Map[V]) Put(key string, v V, ttl time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	for k, x := range e.m {
		if now.After(x.exp) {
			delete(e.m, k)
		}
	}
	e.m[key] = entry[V]{v: v, exp: now.Add(ttl)}
}

// Get returns the value without consuming it.
func (e *Map[V]) Get(key string) (V, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	x, ok := e.m[key]
	if !ok || time.Now().After(x.exp) {
		delete(e.m, key)
		var zero V
		return zero, false
	}
	return x.v, true
}

// Take returns and removes the value (single use).
func (e *Map[V]) Take(key string) (V, bool) {
	v, ok := e.Get(key)
	if ok {
		e.Delete(key)
	}
	return v, ok
}

func (e *Map[V]) Delete(key string) {
	e.mu.Lock()
	delete(e.m, key)
	e.mu.Unlock()
}
