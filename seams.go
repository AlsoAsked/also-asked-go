package alsoasked

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	mrand "math/rand/v2"
	"net/http"
	"time"
)

// seams are the internal hooks tests replace; none is public API.
type seams struct {
	// now is the wall clock.
	now func() time.Time
	// sleep waits d and returns nil, or returns ctx's error as soon as ctx ends
	// first. A call with ctx already ended returns its error without waiting.
	sleep func(ctx context.Context, d time.Duration) error
	// random is a uniform value in [0, 1).
	random func() float64
	// newKey returns a new idempotency key.
	newKey func() string
	// bodyInactivityLimit is the longest gap without body bytes after the
	// response headers arrive.
	bodyInactivityLimit time.Duration
	// onAttempt, when not nil, is called with the request and each attempt's
	// total timeout before the attempt is sent.
	onAttempt func(req *http.Request, attemptTimeout time.Duration)
}

// realSeams returns the seams of a production client: the wall clock, a timer
// that ctx can cut, math/rand/v2 and a UUID v4 from the operating system's
// random source.
func realSeams() seams {
	return seams{
		now:                 time.Now,
		sleep:               sleepCtx,
		random:              mrand.Float64,
		newKey:              newUUIDv4,
		bodyInactivityLimit: bodyInactivityLimit,
	}
}

// sleepCtx waits d, or until ctx ends, whichever comes first.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err //nolint:wrapcheck // The caller turns it into the call's error.
	}
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err() //nolint:wrapcheck // The caller turns it into the call's error.
	}
}

// newUUIDv4 returns a random UUID with the version and variant bits set.
func newUUIDv4() string {
	var b [16]byte
	// crypto/rand.Read never returns an error since Go 1.24: it crashes the
	// program if the operating system's source fails.
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}
