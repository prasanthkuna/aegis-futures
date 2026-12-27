package binanceex

import (
	"context"
	"sync"
	"time"
)

const signedReadTTL = 1500 * time.Millisecond

type inflightCall struct {
	done chan struct{}
	body []byte
	err  error
}

type readCache struct {
	mu       sync.Mutex
	entries  map[string]cacheEntry
	inflight map[string]*inflightCall
}

type cacheEntry struct {
	at   time.Time
	body []byte
}

func newReadCache() *readCache {
	return &readCache{entries: map[string]cacheEntry{}, inflight: map[string]*inflightCall{}}
}

func cacheableSignedGET(path string) bool {
	switch path {
	case "/fapi/v2/positionRisk", "/fapi/v1/openOrders", "/fapi/v1/openAlgoOrders", "/fapi/v2/account", "/fapi/v1/adlQuantile":
		return true
	default:
		return false
	}
}

func (c *readCache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.at) > signedReadTTL {
		return nil, false
	}
	out := make([]byte, len(e.body))
	copy(out, e.body)
	return out, true
}

func (c *readCache) put(key string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := make([]byte, len(body))
	copy(cp, body)
	c.entries[key] = cacheEntry{at: time.Now(), body: cp}
}

func (c *readCache) invalidate() {
	c.mu.Lock()
	c.entries = map[string]cacheEntry{}
	c.mu.Unlock()
}

func waitInflight(ctx context.Context, call *inflightCall) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-call.done:
		if call.err != nil {
			return nil, call.err
		}
		out := make([]byte, len(call.body))
		copy(out, call.body)
		return out, nil
	}
}

func (c *readCache) do(ctx context.Context, key string, fetch func() ([]byte, error)) ([]byte, error) {
	if body, ok := c.get(key); ok {
		return body, nil
	}
	c.mu.Lock()
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		return waitInflight(ctx, call)
	}
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	go func() {
		body, err := fetch()
		call.body, call.err = body, err
		if err == nil {
			c.put(key, body)
		}
		c.mu.Lock()
		delete(c.inflight, key)
		c.mu.Unlock()
		close(call.done)
	}()
	return waitInflight(ctx, call)
}
