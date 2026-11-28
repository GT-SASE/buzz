package main

import (
	"net/http"
	"os"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// mountRPC serves the Connect services under rpc.Prefix. It returns an error
// when a method has no access option, so the server never starts with an
// unguarded one. With no Authenticate every caller is anonymous and refused,
// so nothing answers until the session work lands.
func mountRPC(mux *http.ServeMux) error {
	m := rpc.NewMux(rpc.Config{Log: os.Stdout})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewAuthServiceHandler(buzzv1connect.UnimplementedAuthServiceHandler{}, opts...)
	}); err != nil {
		return err
	}
	mux.Handle(rpc.Prefix+"/", m)
	return nil
}
