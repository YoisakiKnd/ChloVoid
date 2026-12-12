package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
)

func (a *API) ready(c echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
	defer cancel()
	if !a.service.Index.Ready(ctx) || !a.service.Vault.Ready() {
		return c.NoContent(503)
	}
	return c.NoContent(204)
}

// Do not include vault paths, queries, IP addresses, bodies or credentials.
func observability(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) (err error) {
		start := time.Now()
		defer func() {
			if recover() != nil && !c.Response().Committed {
				err = echo.NewHTTPError(500, "internal server error")
			}
			if err != nil {
				c.Error(err)
				err = nil
			}
			status := c.Response().Status
			if status >= 400 || time.Since(start) > time.Second {
				route := c.Path()
				if route == "" {
					route = "unknown"
				}
				slog.Warn("http_request", "method", c.Request().Method, "route", route, "status", status, "latency_ms", time.Since(start).Milliseconds())
			}
		}()
		return next(c)
	}
}

func health(c echo.Context) error { return c.NoContent(http.StatusNoContent) }
