package nms

import (
	"context"
	"sync"
	"time"
)

// failedFor: hundreds of devices must not wait for a dead controller one by one.
const failedFor = 5 * time.Second

// Cached keeps an answer, or an error, for a while. Those who ask meanwhile wait for the one who fetches.
type Cached[T any] struct {
	Limit time.Duration // for one fetch; 15 s when it is not set

	mu  sync.Mutex
	at  time.Time
	v   T
	err error
}

func (c *Cached[T]) Get(ctx context.Context, keep time.Duration, fetch func(context.Context) (T, error)) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		keep = failedFor
	}
	if !c.at.IsZero() && time.Since(c.at) < keep {
		return c.v, c.err
	}
	if err := ctx.Err(); err != nil {
		return c.v, err
	}
	limit := c.Limit
	if limit == 0 {
		limit = 15 * time.Second
	}
	// The answer is for everyone waiting, so it does not end with the one who asked first.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
	defer cancel()
	v, err := fetch(fctx)
	c.v, c.err, c.at = v, err, time.Now()
	return v, err
}

// Drop: something was changed, the next one asks anew.
func (c *Cached[T]) Drop() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}
