package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
)

// One vault has one owner. Shared budgets avoid trusting forwarded headers
// and bound memory even when an arbitrary number of client addresses connect.
type bucket struct {
	mu          sync.Mutex
	last        time.Time
	remaining   float64
	burst, rate float64
}

func (b *bucket) allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.remaining = min(b.burst, b.remaining+now.Sub(b.last).Seconds()*b.rate)
	b.last = now
	if b.remaining < 1 {
		return false
	}
	b.remaining--
	return true
}
func limited(c echo.Context) error {
	c.Response().Header().Set("Retry-After", "1")
	return echo.NewHTTPError(http.StatusTooManyRequests, "retry later")
}
func budget() echo.MiddlewareFunc {
	requests := bucket{burst: 256, rate: 64}
	slots := make(chan struct{}, 16)
	writes := make(chan struct{}, 2)
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if !requests.allow(time.Now()) {
				return limited(c)
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				return limited(c)
			}
			if c.Request().Method != http.MethodGet {
				select {
				case writes <- struct{}{}:
					defer func() { <-writes }()
				default:
					return limited(c)
				}
			}
			return next(c)
		}
	}
}
