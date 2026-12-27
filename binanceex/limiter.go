package binanceex

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Shared IP limiter for every REST client in this process. Demo/mainnet
// request-count caps are per IP, so market, execution, guardian, and dashboard
// reads must share one budget and one 429/418 backoff.
type ipLimiter struct {
	mu             sync.Mutex
	tokens         float64
	last           time.Time
	backoffUntil   time.Time
	consecutive429 int
}

var (
	limitersMu sync.Mutex
	limiters   = map[string]*ipLimiter{}
)

const (
	limiterRatePerSec = 18.0
	limiterBurst      = 30.0
	defaultReadWait   = 8 * time.Second
)

func limiterFor(base string) *ipLimiter {
	limitersMu.Lock()
	defer limitersMu.Unlock()
	if l, ok := limiters[base]; ok {
		return l
	}
	l := &ipLimiter{tokens: limiterBurst, last: time.Now()}
	limiters[base] = l
	return l
}

func (l *ipLimiter) wait(ctx context.Context) error {
	for {
		l.mu.Lock()
		now := time.Now()
		if now.Before(l.backoffUntil) {
			wait := l.backoffUntil.Sub(now)
			l.mu.Unlock()
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
				continue
			}
		}
		elapsed := now.Sub(l.last).Seconds()
		l.tokens += elapsed * limiterRatePerSec
		if l.tokens > limiterBurst {
			l.tokens = limiterBurst
		}
		l.last = now
		if l.tokens >= 1 {
			l.tokens--
			l.mu.Unlock()
			return nil
		}
		need := time.Duration((1-l.tokens)/limiterRatePerSec*1000) * time.Millisecond
		if need < 20*time.Millisecond {
			need = 20 * time.Millisecond
		}
		l.mu.Unlock()
		timer := time.NewTimer(need)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (l *ipLimiter) noteRateLimit(retryAfter time.Duration, ban bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.consecutive429++
	if retryAfter <= 0 {
		retryAfter = time.Duration(l.consecutive429) * time.Second
		if retryAfter > 30*time.Second {
			retryAfter = 30 * time.Second
		}
	}
	if ban && retryAfter < 60*time.Second {
		retryAfter = 60 * time.Second
	}
	until := time.Now().Add(retryAfter)
	if until.After(l.backoffUntil) {
		l.backoffUntil = until
	}
}

func (l *ipLimiter) noteSuccess() {
	l.mu.Lock()
	l.consecutive429 = 0
	l.mu.Unlock()
}

func (l *ipLimiter) BackoffUntil() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.backoffUntil
}

func parseRetryAfter(h http.Header) time.Duration {
	if h == nil {
		return 0
	}
	raw := strings.TrimSpace(h.Get("Retry-After"))
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(raw); err == nil {
		d := time.Until(when)
		if d > 0 {
			return d
		}
	}
	return 0
}

func withDefaultTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}
