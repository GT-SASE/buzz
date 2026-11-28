package rpc

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// Caller is the signed-in user behind a request.
type Caller struct {
	ID   string
	Role string // MEMBER, ADMIN or SUPER_ADMIN, as in buzz_user.role
}

// Authenticate resolves a request's headers to its caller. It returns nil, nil
// for an anonymous request and an error only when it could not tell.
type Authenticate func(ctx context.Context, h http.Header) (*Caller, error)

// roleAccess is the highest access each role reaches. ACCESS_OFFICER is ADMIN
// and SUPER_ADMIN, as isOfficerRole in packages/db is.
var roleAccess = map[string]buzzv1.Access{
	"MEMBER":      buzzv1.Access_ACCESS_MEMBER,
	"ADMIN":       buzzv1.Access_ACCESS_OFFICER,
	"SUPER_ADMIN": buzzv1.Access_ACCESS_SUPER_ADMIN,
}

// denied is the message for a caller below each level. The officer and super
// admin texts are the ones trpc.ts sends.
var denied = map[buzzv1.Access]string{
	buzzv1.Access_ACCESS_MEMBER:      "Member access required.",
	buzzv1.Access_ACCESS_OFFICER:     "Officer access required.",
	buzzv1.Access_ACCESS_SUPER_ADMIN: "Super admin access required.",
}

type callKey struct{}

// call is what the interceptors share about one request. failures creates it
// so that it can log the caller that access admitted.
type call struct{ caller *Caller }

// requireAccess denies by default: a call runs only when its method names an
// access level and the caller's role reaches it. The messages match trpc.ts.
func requireAccess(authenticate Authenticate) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			md, ok := req.Spec().Schema.(protoreflect.MethodDescriptor)
			if !ok || accessOf(md) == buzzv1.Access_ACCESS_UNSPECIFIED {
				return nil, Refuse(connect.CodePermissionDenied, "No access rule for this method.")
			}
			var caller *Caller
			if authenticate != nil {
				var err error
				if caller, err = authenticate(ctx, req.Header()); err != nil {
					return nil, err
				}
			}
			if caller == nil {
				return nil, Refuse(connect.CodeUnauthenticated, "UNAUTHORIZED")
			}
			// Set before the role check, so a refusal is logged with who was refused.
			if c, ok := ctx.Value(callKey{}).(*call); ok {
				c.caller = caller
			}
			if need := accessOf(md); roleAccess[caller.Role] < need {
				return nil, Refuse(connect.CodePermissionDenied, denied[need])
			}
			return next(ctx, req)
		}
	}
}
