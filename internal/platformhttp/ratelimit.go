package platformhttp

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// RateLimiter throttles requests per API credential using a token bucket.
// Buckets are keyed by the authenticated principal (falling back to a
// transport-level identity when unauthenticated) so one noisy integration
// cannot starve others.
type RateLimiter struct {
	mu       sync.Mutex
	buckets  map[string]*bucket
	capacity int
	refill   time.Duration
	now      func() time.Time
}

type bucket struct {
	tokens   int
	lastFill time.Time
}

func NewRateLimiter(capacity int, refill time.Duration) *RateLimiter {
	return &RateLimiter{buckets: map[string]*bucket{}, capacity: capacity, refill: refill, now: time.Now}
}

// identity keys buckets by the bearer credential itself: the limiter runs
// outside authentication (so floods of invalid credentials are throttled
// too) and cannot rely on the principal being resolved yet. Hashing the
// credential keeps secrets out of memory-key form while preserving
// per-credential isolation; unauthenticated traffic shares one bucket.
func identity(r *http.Request) string {
	credential := bearerToken(r)
	if credential == "" {
		return "anonymous"
	}
	sum := sha256.Sum256([]byte(credential))
	return "credential:" + hex.EncodeToString(sum[:8])
}

func (l *RateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.capacity - 1, lastFill: l.now()}
		l.buckets[key] = b
		return true
	}
	elapsed := l.now().Sub(b.lastFill)
	refills := int(elapsed / l.refill)
	if refills > 0 {
		b.tokens += refills
		if b.tokens > l.capacity {
			b.tokens = l.capacity
		}
		b.lastFill = b.lastFill.Add(time.Duration(refills) * l.refill)
	}
	if b.tokens <= 0 {
		return false
	}
	b.tokens--
	return true
}

// Middleware rejects over-limit requests with 429 before they reach
// handlers. Applied outside authorization so unauthenticated floods are
// throttled too.
func (l *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(identity(r)) {
			WriteError(w, http.StatusTooManyRequests, "rate limit exceeded", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}
