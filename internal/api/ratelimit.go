package api

import (
	"sync"
	"time"
)

// maxRequestsPerMinute is the number of pings one address may send in a minute.
const maxRequestsPerMinute = 30

// rateLimiter is an in-memory fixed window of one minute. All the entries are
// dropped when the minute ends.
type rateLimiter struct {
	mu     sync.Mutex
	minute int64
	counts map[string]int
}

// allow counts one request for key and reports whether it is within the limit.
func (l *rateLimiter) allow(key string, now time.Time) bool {
	minute := now.Unix() / 60

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.counts == nil || minute != l.minute {
		l.minute = minute
		l.counts = make(map[string]int)
	}

	l.counts[key]++

	return l.counts[key] <= maxRequestsPerMinute
}
