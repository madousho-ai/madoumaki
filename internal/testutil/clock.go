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
