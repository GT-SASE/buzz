package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
)

// expected are the codes a caller can cause: a refusal, not a fault. They log
// as warn and everything else as error, the split the web's tRPC route made
// with its EXPECTED_CODES before the web moved onto Connect.
var expected = map[connect.Code]bool{
	connect.CodeInvalidArgument:    true, // BAD_REQUEST
	connect.CodeAlreadyExists:      true, // CONFLICT
	connect.CodeAborted:            true, // CONFLICT
	connect.CodePermissionDenied:   true, // FORBIDDEN
	connect.CodeNotFound:           true,
	connect.CodeFailedPrecondition: true, // PRECONDITION_FAILED
	connect.CodeResourceExhausted:  true, // TOO_MANY_REQUESTS
	connect.CodeUnauthenticated:    true, // UNAUTHORIZED
}

// errorLine is the one JSON line a failed call writes, with the fields of the
// `trpc.error` line. Stack is set for a panic only, because a Go error carries
// none.
type errorLine struct {
	Level   string  `json:"level"`
	Event   string  `json:"event"`
	Path    string  `json:"path"`
	Code    string  `json:"code"`
	Message string  `json:"message"`
	UserID  *string `json:"userId"`
	Role    *string `json:"role"`
	Stack   string  `json:"stack,omitempty"`
}

// logLine writes line as JSON on its own line. A nil log discards it.
func logLine(log io.Writer, line errorLine) {
	if log != nil {
		_ = json.NewEncoder(log).Encode(line)
	}
}

type panicError struct {
	value any
	stack []byte
}

func (p *panicError) Error() string { return fmt.Sprintf("panic: %v", p.value) }

// failures is the outermost interceptor. It turns a panic into an error, logs
// every error as an `rpc.error` line, and replaces whatever the client may not
// see with a bare Internal. The line is warn for a refusal, info for a caller
// that went away early in the call, and error for anything else.
func failures(log io.Writer) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			start := time.Now()
			c := &call{}
			res, err := recovered(context.WithValue(ctx, callKey{}, c), req, next)
			if err == nil {
				return res, nil
			}
			shown := public(err)
			line := errorLine{
				Level:   "error",
				Event:   "rpc.error",
				Path:    strings.TrimPrefix(req.Spec().Procedure, "/"),
				Code:    shown.Code().String(),
				Message: err.Error(),
			}
			if ce := new(*connect.Error); errors.As(err, ce) {
				line.Message = (*ce).Message()
			}
			switch {
			case expected[shown.Code()]:
				line.Level = "warn"
			case gone(ctx, shown, time.Since(start)):
				line.Level = "info"
			}
			if c.caller != nil {
				line.UserID, line.Role = &c.caller.ID, &c.caller.Role
			}
			var p *panicError
			if errors.As(err, &p) {
				line.Stack = string(p.stack)
			}
			logLine(log, line)
			return nil, shown
		}
	}
}

// goneWithin is how long into a call a cancellation still reads as the caller
// leaving. A member who navigates away does so within moments of the page asking.
// A cancellation after that is slow work the caller gave up on: the web stops
// waiting at 15 s, and its timer starts before Go's own, so it fires first and Go
// sees Canceled and not DeadlineExceeded. A var so a test can shrink it.
var goneWithin = 5 * time.Second

// gone reports whether a failed call is its caller leaving: a browser that
// navigated away, or the web's proxy giving up on it, which cancels the
// request's own context and leaves the handler returning that cancellation.
// ran is how long the call had been running. That is no fault of ours, and React
// Query makes a pair of them on every navigation, so they log as info.
//
// Three failures stay errors, and each shows slow or broken work. A Canceled
// error while the caller still waits is a handler's own bug. A cancellation
// after goneWithin is a call that ran too long, which is what an operator reads
// these lines to find, and the line has the method and the member. And
// DeadlineExceeded is never gone: it is the 15 s the web sends as
// Connect-Timeout-Ms, or the memo's own query timeout.
func gone(ctx context.Context, shown *connect.Error, ran time.Duration) bool {
	return shown.Code() == connect.CodeCanceled && errors.Is(ctx.Err(), context.Canceled) && ran < goneWithin
}

// Gone is gone for a route that does not run through the Mux: whether err, which
// ended a request that had run for ran, is its caller leaving. The same rule
// decides, so such a route logs a caller that left at the level the Mux does.
func Gone(ctx context.Context, err error, ran time.Duration) bool {
	return gone(ctx, public(err), ran)
}

// recovered calls next and returns a panic in it as an error.
func recovered(ctx context.Context, req connect.AnyRequest, next connect.UnaryFunc) (res connect.AnyResponse, err error) {
	defer func() {
		if v := recover(); v != nil {
			if e, ok := v.(error); ok && errors.Is(e, http.ErrAbortHandler) {
				panic(v) // net/http's way to abort a response; not a fault
			}
			res, err = nil, &panicError{value: v, stack: debug.Stack()}
		}
	}()
	return next(ctx, req)
}

// public is what the client sees. A message reaches the client only when it
// was written for the client: built by Refuse, or protovalidate's violations.
// Every other connect error keeps its code and loses its message, because
// handlers wrap driver errors in codes such as NotFound, and the message would
// carry the SQL. Internal, Unknown and DataLoss, and any error that is not a
// connect error, become a bare Internal. The log line has the detail.
func public(err error) *connect.Error {
	var ce *connect.Error
	if errors.As(err, &ce) && meantForClient(ce) {
		return ce
	}
	switch {
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, context.DeadlineExceeded)
	case ce != nil && ce.Code() != connect.CodeInternal && ce.Code() != connect.CodeUnknown && ce.Code() != connect.CodeDataLoss:
		return Refuse(ce.Code(), "Request failed.")
	}
	return Refuse(connect.CodeInternal, "Internal server error.")
}

// Public is public for a route that calls a service without the Mux: what its
// caller may be told of err, with the code the Connect client would have seen.
func Public(err error) *connect.Error { return public(err) }

// meantForClient reports whether ce carries a message written for the client.
func meantForClient(ce *connect.Error) bool {
	var s *shown
	var v *protovalidate.ValidationError
	return errors.As(ce, &s) || errors.As(ce, &v)
}

// shown marks the cause of an error built by Refuse.
type shown struct{ message string }

func (s *shown) Error() string { return s.message }

// Refuse builds an error whose message the client sees as written. A handler
// uses it for what a caller may read, such as "No such event."; any other
// error it returns keeps its code and loses its message.
func Refuse(code connect.Code, message string) *connect.Error {
	return connect.NewError(code, &shown{message})
}
