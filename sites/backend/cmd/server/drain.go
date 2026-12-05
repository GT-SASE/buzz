package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
)

// drainPath is where the web asks for the owed election announcements to be
// sent, after it has answered a member whose call left one (the x-buzz-drain
// response header). It is an internal route, not an RPC: the browser proxy only
// forwards /rpc, so no member can reach it, and the project's routing must send
// /internal/* to this service and never to the public.
const drainPath = "/internal/election/announcements/drain"

const (
	// drainTimeout bounds a drain, under the 60 s the web's function may run
	// (maxDuration) and the 55 s of a cron run.
	drainTimeout = 55 * time.Second
	// drainWindow is how long a drain may start new batches. A batch that has
	// started ends within its own timeout, so a drain ends inside drainTimeout.
	drainWindow = 45 * time.Second
)

// drained is what the drain answers: how many announcements it finished and how
// many are still owed. No election, title or address.
type drained struct {
	Finished int `json:"finished"`
	Owed     int `json:"owed"`
}

// mountDrain serves drainPath on engine. A call is POST only, and needs the internal
// secret (`x-buzz-internal`, compared in constant time); with the secret unset or
// too short every call is 401 and nothing runs. flows is nil when no database is
// configured, and a call that gets past the secret then answers 503.
func mountDrain(engine *gin.Engine, flows *flow.Flow, secret string) {
	allowed := auth.Internal(secret)
	engine.POST(drainPath, func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if !allowed(c.Request.Header) {
			http.Error(c.Writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		if flows == nil {
			http.Error(c.Writer, "database is not configured", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), drainTimeout)
		defer cancel()
		out, err := flows.Drain(ctx, time.Now().Add(drainWindow))
		if err != nil {
			slog.ErrorContext(ctx, "election announcement drain failed", "err", err)
			http.Error(c.Writer, "internal error", http.StatusInternalServerError)
			return
		}
		c.Header("Content-Type", "application/json")
		if err := json.NewEncoder(c.Writer).Encode(drained{Finished: out.Finished, Owed: out.Owed}); err != nil && !errors.Is(err, context.Canceled) {
			slog.ErrorContext(ctx, "election announcement drain reply failed", "err", err)
		}
	})
}
