package alsoasked

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// cfManualTimer is a timer of the manual clock.
type cfManualTimer struct {
	id   int
	due  time.Duration
	call func()
}

// cfManualClock is the virtual clock of the socket pass: the SDK's clock and
// sleep seams advance it at once, so no scenario waits in real time, while
// the HTTP stack and the mock server run in real time.
type cfManualClock struct {
	mu      sync.Mutex
	start   time.Time
	mono    time.Duration
	overrun time.Duration
	timers  []*cfManualTimer
	nextID  int
}

// cfNewManualClock starts a clock at the scenario's start, with timer slack.
func cfNewManualClock(start time.Time, overrun time.Duration) *cfManualClock {
	return &cfManualClock{start: start, overrun: overrun}
}

// now is the virtual wall clock.
func (c *cfManualClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.start.Add(c.mono)
}

// elapsed is the virtual time since the clock started.
func (c *cfManualClock) elapsed() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mono
}

// afterFunc runs call once the clock passes d from now; stop cancels it.
func (c *cfManualClock) afterFunc(d time.Duration, call func()) (stop func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	timer := &cfManualTimer{id: c.nextID, due: c.mono + max(d, 0), call: call}
	c.timers = append(c.timers, timer)
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for index, other := range c.timers {
			if other.id == timer.id {
				c.timers = append(c.timers[:index], c.timers[index+1:]...)
				return
			}
		}
	}
}

// sleep advances the clock by d, plus the timer slack for a positive sleep.
// A sleep cut by a context that ends at a bound returns at the bound.
func (c *cfManualClock) sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("conformance: %w", err)
	}
	wait := max(d, 0)
	if wait > 0 {
		wait += c.overrun
	}
	c.mu.Lock()
	target := c.mono + wait
	c.mu.Unlock()
	return c.advanceTo(ctx, target)
}

// advanceTo runs the timers due by target in order and moves the clock
// there, stopping at once when ctx ends.
func (c *cfManualClock) advanceTo(ctx context.Context, target time.Duration) error {
	for {
		c.mu.Lock()
		var next *cfManualTimer
		for _, timer := range c.timers {
			if timer.due <= target && (next == nil || timer.due < next.due || (timer.due == next.due && timer.id < next.id)) {
				next = timer
			}
		}
		if next == nil {
			c.mono = max(c.mono, target)
			c.mu.Unlock()
			return cfCtxErr(ctx)
		}
		for index, timer := range c.timers {
			if timer.id == next.id {
				c.timers = append(c.timers[:index], c.timers[index+1:]...)
				break
			}
		}
		c.mono = max(c.mono, next.due)
		c.mu.Unlock()
		next.call()
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("conformance: %w", err)
		}
	}
}

func cfCtxErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("conformance: %w", err)
	}
	return nil
}
