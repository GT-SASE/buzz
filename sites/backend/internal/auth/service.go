package auth

import (
	"context"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// Service is buzz.v1.AuthService.
type Service struct{}

// Whoami returns the caller the Mux already resolved, so it reads nothing more.
func (Service) Whoami(ctx context.Context, _ *connect.Request[buzzv1.WhoamiRequest]) (*connect.Response[buzzv1.WhoamiResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.WhoamiResponse{
		Id:    c.ID,
		Email: c.Email,
		Name:  c.Name,
		// A role the enum lacks is ROLE_UNSPECIFIED; the column's CHECK keeps it from happening.
		Role: buzzv1.Role(buzzv1.Role_value["ROLE_"+c.Role]),
	}), nil
}
