package log

import (
	"context"
	"fmt"
	"sync"
	"time"

	commonlog "github.com/MosaviOrg/Mosavi-Go-Common/log"
)

// Limiter lets one WARN (or ERROR) line through per interval and writes the others at DEBUG, for lines that a dependency outage
// or a flood of client input could repeat without bound. The next WARN line says how many lines were held back.
type Limiter struct {
	mu       sync.Mutex
	interval time.Duration
	next     time.Time
	held     int
	now      func() time.Time
}

// NewLimiter returns a Limiter that writes at most one WARN line per interval.
func NewLimiter(interval time.Duration) *Limiter {
	return &Limiter{interval: interval, now: time.Now}
}

// allow reports whether a WARN line may be written now and how many lines were held back before it.
func (l *Limiter) allow() (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Before(l.next) {
		l.held++
		return false, 0
	}
	held := l.held
	l.held = 0
	l.next = now.Add(l.interval)
	return true, held
}

// Errorf writes the line at ERROR (with a stacktrace) when the limiter allows it, otherwise at DEBUG; the next ERROR
// line says how many lines were held back. For server faults that a dependency outage repeats per request.
func (l *Limiter) Errorf(cl *ContextLogger, template string, args ...interface{}) {
	inner := commonlog.WithContext(context.Background())
	if cl != nil {
		inner = cl.inner
	}
	ok, held := l.allow()
	if !ok {
		inner.Debugf(template, safeArgs(args)...)
		return
	}
	inner = inner.WithFields(stackField())
	if held > 0 {
		inner.Errorf("%s (%d similar lines at DEBUG since the last one)", fmt.Sprintf(template, safeArgs(args)...), held)
		return
	}
	inner.Errorf(template, safeArgs(args)...)
}

// Warnf writes the line at WARN when the limiter allows it (with the number of lines held back since the previous
// WARN line), otherwise at DEBUG. cl may be nil (no trace fields).
func (l *Limiter) Warnf(cl *ContextLogger, template string, args ...interface{}) {
	inner := commonlog.WithContext(context.Background())
	if cl != nil {
		inner = cl.inner
	}
	ok, held := l.allow()
	if !ok {
		inner.Debugf(template, safeArgs(args)...)
		return
	}
	if held > 0 {
		inner.Warnf("%s (%d similar lines at DEBUG since the last one)", fmt.Sprintf(template, safeArgs(args)...), held)
		return
	}
	inner.Warnf(template, safeArgs(args)...)
}
