package main

import (
	"net/http"

	"connectrpc.com/connect"
	"github.com/gin-gonic/gin"

	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/public"
)

// mountPublic serves PublicService under rpc.PublicPrefix, the one RPC mount a
// public rewrite reaches (vercel.toml). Nothing on it asks for the internal
// secret or a session, and the Mux behind it registers a public method only, so
// no other service answers there and PublicService answers nowhere else. POST
// only, and never cached: the web caches what it reads, with the tags it drops
// when an officer saves.
func mountPublic(engine *gin.Engine, live stack) error {
	m := rpc.NewMux(rpc.Config{Public: true, Log: live.cfg.Log})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewPublicServiceHandler(public.New(live.pool), opts...)
	}); err != nil {
		return err
	}
	engine.POST(rpc.PublicPrefix+"/*path", keepOutOfCaches, gin.WrapH(m))
	return nil
}

// keepOutOfCaches marks a response no-store, the platform's cache included.
func keepOutOfCaches(c *gin.Context) {
	c.Header("Cache-Control", noStore)
}
