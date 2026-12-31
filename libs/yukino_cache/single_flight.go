package yukino_cache

import (
	"context"
	"fmt"
	"sync"
)

type call struct {
	done chan struct{}
	val  any
	err  error
}

type SingleFlightGroup struct {
	m sync.Map
}

func (g *SingleFlightGroup) Do(key string, fn func() (any, error)) (any, error) {
	return g.do(context.Background(), key, func(*call) (any, error) { return fn() })
}

func (g *SingleFlightGroup) do(ctx context.Context, key string, fn func(*call) (any, error)) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := &call{done: make(chan struct{})}

	actual, loaded := g.m.LoadOrStore(key, c)
	if loaded {
		existing := actual.(*call)
		select {
		case <-existing.done:
			return existing.val, existing.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	defer g.m.CompareAndDelete(key, c)
	defer close(c.done)

	func() {
		defer func() {
			if r := recover(); r != nil {
				c.val, c.err = nil, fmt.Errorf("singleflight: panic during call: %v", r)
			}
		}()
		c.val, c.err = fn(c)
	}()

	return c.val, c.err
}
