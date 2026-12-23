package discovery

import (
	"context"
	"sync"
	"time"

	"github.com/hashicorp/golang-lru/v2/simplelru"
)

// Cache shares a fetch only while there are readers. Values are immutable
// source data. Local subscription state is applied after each lookup.
type Cache[T any] struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries *simplelru.LRU[string, entry[T]]
	pending map[string]*fetch[T]
}

type entry[T any] struct {
	value   T
	expires time.Time
}

type fetch[T any] struct {
	done    chan struct{}
	cancel  context.CancelFunc
	readers int
	value   T
	err     error
}

func NewCache[T any](capacity int, ttl time.Duration) *Cache[T] {
	entries, err := simplelru.NewLRU[string, entry[T]](capacity, nil)
	if err != nil {
		panic(err)
	}
	return &Cache[T]{ttl: ttl, entries: entries, pending: make(map[string]*fetch[T])}
}

func (c *Cache[T]) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries.Purge()
	// In-flight requests may still serve their readers, but cannot repopulate the cache.
	clear(c.pending)
}

func (c *Cache[T]) Get(key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.get(key)
}

func (c *Cache[T]) get(key string) (T, bool) {
	item, ok := c.entries.Get(key)
	if ok && time.Now().Before(item.expires) {
		return item.value, true
	}
	var zero T
	return zero, false
}

func (c *Cache[T]) Load(ctx context.Context, key string, refresh bool, load func(context.Context) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	c.mu.Lock()
	if !refresh {
		if value, ok := c.get(key); ok {
			c.mu.Unlock()
			return value, nil
		}
	}
	call := c.pending[key]
	if call == nil {
		shared, cancel := context.WithCancel(context.WithoutCancel(ctx))
		call = &fetch[T]{done: make(chan struct{}), cancel: cancel}
		c.pending[key] = call
		go func() {
			defer cancel()
			call.value, call.err = load(shared)
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.pending[key] == call {
				delete(c.pending, key)
				if call.err == nil {
					c.entries.Add(key, entry[T]{call.value, time.Now().Add(c.ttl)})
				}
			}
			close(call.done)
		}()
	}
	call.readers++
	c.mu.Unlock()

	select {
	case <-call.done:
		return call.value, call.err
	case <-ctx.Done():
		c.mu.Lock()
		call.readers--
		if call.readers == 0 {
			if c.pending[key] == call {
				delete(c.pending, key)
			}
			call.cancel()
		}
		c.mu.Unlock()
		return zero, ctx.Err()
	}
}
