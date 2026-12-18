package ratelimit

import (
	"sync"
	"time"
)

type entry struct { count int; reset int64 }
type Limiter struct { mu sync.Mutex; m map[string]entry }
func New() *Limiter { return &Limiter{m: map[string]entry{}} }
func (l *Limiter) Hit(key string, limit int, window time.Duration) (bool, int) {
	l.mu.Lock(); defer l.mu.Unlock()
	now := time.Now().UnixMilli()
	e, ok := l.m[key]
	if !ok || e.reset <= now { e = entry{count:0, reset: now + window.Milliseconds()}; }
	e.count++
	l.m[key]=e
	if len(l.m) > 5000 {
		for k,v := range l.m { if v.reset <= now { delete(l.m,k) } }
	}
	retry := int((e.reset-now+999)/1000); if retry<1 { retry=1 }
	return e.count <= limit, retry
}
