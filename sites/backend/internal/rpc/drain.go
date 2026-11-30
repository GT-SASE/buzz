package rpc

import (
	"context"
	"errors"

	"connectrpc.com/connect"
)

// DrainHeader is set on a response, or in the metadata of an error, to the name
// of what is owed ("election"), when a call left work for the facade to ask for
// after it has answered: today the sending of an election announcement. It names
// no election and carries no count. The facade reads it from the response of a
// call that succeeded and from the headers of one that failed, so a refused vote
// after a flip still asks for the drain.
const DrainHeader = "x-buzz-drain"

type owedKey struct{}

// owed is what the handler of one call says is owed.
type owed struct{ what string }

// Owe says that this call left what owed for a drain. It is read when the call
// ends, whatever the outcome. A context that is not a call's does nothing.
func Owe(ctx context.Context, what string) {
	if o, ok := ctx.Value(owedKey{}).(*owed); ok {
		o.what = what
	}
}

// owing is the outermost interceptor, outside failures: it sees the error the
// client will see, after failures has replaced it, and puts DrainHeader on it.
func owing() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			o := &owed{}
			res, err := next(context.WithValue(ctx, owedKey{}, o), req)
			if o.what == "" {
				return res, err
			}
			if err != nil {
				if ce := new(*connect.Error); errors.As(err, ce) {
					(*ce).Meta().Set(DrainHeader, o.what)
				}
				return res, err
			}
			res.Header().Set(DrainHeader, o.what)
			return res, nil
		}
	}
}
