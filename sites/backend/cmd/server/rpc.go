package main

import (
	"net/http"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// mountRPC serves the Connect services under rpc.Prefix. It returns an error
// when a method has no access option, so the server never starts with an
// unguarded one. cfg decides who gets in: without Internal nobody does, and
// without Authenticate every caller is anonymous and refused.
func mountRPC(mux *http.ServeMux, cfg rpc.Config) error {
	m := rpc.NewMux(cfg)
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewAuthServiceHandler(auth.Service{}, opts...)
	}); err != nil {
		return err
	}
	mux.Handle(rpc.Prefix+"/", m)
	return nil
}
