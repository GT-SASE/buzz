package rpc

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// Caller is the signed-in user behind a request.
type Caller struct {
	ID    string
	Email string
	Name  *string // nil when buzz_user.name is NULL
	Role  string  // MEMBER, ADMIN or SUPER_ADMIN, as in buzz_user.role
}

// CallerFrom is the user behind the request. A handler takes the user from here
// and from nowhere else: a request message never names the member it acts for,
// so a member cannot act as another (TestMemberRequestsCarryNoUserID). Every
// method has an access level, so requireAccess has set it by the time a handler
// runs; an error here means a handler ran outside the Mux.
func CallerFrom(ctx context.Context) (Caller, error) {
	if c, ok := ctx.Value(callerKey{}).(*Caller); ok {
		return *c, nil
	}
	return Caller{}, connect.NewError(connect.CodeInternal, errors.New("rpc: no caller in context"))
}

// Authenticate resolves a request's headers to its caller. It returns nil, nil
// for an anonymous request and an error only when it could not tell.
type Authenticate func(ctx context.Context, h http.Header) (*Caller, error)

// roleAccess is the highest access each role reaches. ACCESS_OFFICER is ADMIN
// and SUPER_ADMIN.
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

type (
	callKey   struct{}
	callerKey struct{}
)

// WithCaller is ctx with c as the user behind the call, for CallerFrom to read.
// requireAccess does it for a Connect call. A route that calls a service
// directly does it after it has resolved the session and passed Require itself:
// the context is then the only thing that says who is calling.
func WithCaller(ctx context.Context, c *Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// Require is nil when c's role reaches need, and else the refusal a method of
// that level answers with ("Officer access required."). Every check of a
// caller's role goes through it, so a route and a Connect method cannot differ.
func Require(c *Caller, need buzzv1.Access) error {
	if roleAccess[c.Role] < need {
		return Refuse(connect.CodePermissionDenied, denied[need])
	}
	return nil
}

// call is what the interceptors share about one request. failures creates it
// so that it can log the caller that access admitted.
type call struct{ caller *Caller }

// requireAccess denies by default: a call runs only when its method names an
// access level and the caller's role reaches it. The messages match trpc.ts. A
// method that is ACCESS_PUBLIC is never run here: it belongs to the anonymous
// mount (requirePublic), and roleAccess has no role that reaches it.
func requireAccess(authenticate Authenticate) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			md, ok := req.Spec().Schema.(protoreflect.MethodDescriptor)
			if !ok || accessOf(md) == buzzv1.Access_ACCESS_UNSPECIFIED || accessOf(md) == buzzv1.Access_ACCESS_PUBLIC {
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
			if err := Require(caller, accessOf(md)); err != nil {
				return nil, err
			}
			return next(WithCaller(ctx, caller), req)
		}
	}
}

// requirePublic is requireAccess of the anonymous mount: a call runs only when
// its method is ACCESS_PUBLIC, and nobody is asked who the caller is, so a
// cookie or a header the request carries changes nothing and no handler has a
// caller (CallerFrom fails).
func requirePublic() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			md, ok := req.Spec().Schema.(protoreflect.MethodDescriptor)
			if !ok || accessOf(md) != buzzv1.Access_ACCESS_PUBLIC {
				return nil, Refuse(connect.CodePermissionDenied, "No access rule for this method.")
			}
			return next(ctx, req)
		}
	}
}
