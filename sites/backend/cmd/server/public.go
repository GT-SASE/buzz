package main

import (
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/gin-gonic/gin"

	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/public"
)

// publicTTL is how long the public mount keeps what it read. Anyone on the
// internet can call it, and each uncached call would take one of the five pool
// connections /rpc shares and keep Neon awake, as /healthz/db's dbCacheTTL
// avoids. The cost is that a caller sees an officer's save up to this late.
const publicTTL = 10 * time.Second

// mountPublic serves PublicService under rpc.PublicPrefix, the one RPC mount a
// public rewrite reaches (vercel.toml). Nothing on it asks for the internal
// secret or a session, and the Mux behind it registers a public method only, so
// no other service answers there and PublicService answers nowhere else. POST
// only, and never cached by a proxy: the web caches what it reads, with the tags
// it drops when an officer saves. A server with no database does not mount it,
// and gets no service back. What is returned is the service that is mounted, so
// the image routes can ask it who holds a seat from the board it has already read.
func mountPublic(engine *gin.Engine, live stack, ttl time.Duration) (*public.Service, error) {
	if live.pool == nil {
		slog.Warn("public rpc not mounted: no database")
		return nil, nil
	}
	svc := public.New(live.pool, ttl)
	m := rpc.NewMux(rpc.Config{Public: true, Log: live.cfg.Log})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewPublicServiceHandler(svc, opts...)
	}); err != nil {
		return nil, err
	}
	engine.POST(rpc.PublicPrefix+"/*path", forAnonymous, gin.WrapH(m))
	return svc, nil
}

// forAnonymous readies a request from nobody: the response is no-store, and the
// client's own deadline is dropped. connect-go turns Connect-Timeout-Ms and
// Grpc-Timeout into the context's deadline, and a caller who sends one of a
// millisecond would make every read it starts fail and log as a fault.
func forAnonymous(c *gin.Context) {
	c.Header("Cache-Control", noStore)
	c.Request.Header.Del("Connect-Timeout-Ms")
	c.Request.Header.Del("Grpc-Timeout")
}
