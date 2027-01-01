package testutil

import (
	"sync"
	"time"
)

// Clock is the fake clock AppOptions.Clock hands to every service. It follows real time plus an
// offset, so code that waits for time to pass still progresses; Advance and Set only move the offset.
type Clock struct {
	mu     sync.Mutex
	offset time.Duration
}

func NewClock() *Clock { return &Clock{} }

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.offset).UTC()
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.offset += d
	c.mu.Unlock()
}

// Set moves the clock so Now returns about at.
func (c *Clock) Set(at time.Time) {
	c.mu.Lock()
	c.offset = time.Until(at)
	c.mu.Unlock()
}

// FrozenClock stands still until the test moves it, so times a service writes are known exactly;
// Clock follows real time and cannot give that. Hand its Now to a service's Options.Clock.
type FrozenClock struct {
	mu  sync.Mutex
	now time.Time
}

func NewFrozenClock(at time.Time) *FrozenClock { return &FrozenClock{now: at} }

func (c *FrozenClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *FrozenClock) Set(at time.Time) {
	c.mu.Lock()
	c.now = at
	c.mu.Unlock()
}
