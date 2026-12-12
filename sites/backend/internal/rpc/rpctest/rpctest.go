// Package rpctest serves services behind the real rpc.Mux for a test: the access
// interceptor, protovalidate and the error filter all run, as in the server.
// Who is calling comes from a header the test sets with As, not from a session
// row; internal/auth tests those.
package rpctest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// callerHeader carries a caller as "id|role", for Authenticate to read.
const callerHeader = "x-test-caller"

// lockedWriter serializes writes, so calls that fail at the same moment do not
// race on the Log buffer.
type lockedWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// Server is a Mux behind an httptest server.
type Server struct {
	// URL is where a generated client points: the Mux's prefix included.
	URL string
	// Log holds the rpc.error lines of the calls so far.
	Log *bytes.Buffer
}

// Start mounts each newHandler, a generated NewXServiceHandler call, on a Mux
// and serves it until the test ends.
func Start(t *testing.T, newHandlers ...func(...connect.HandlerOption) (string, http.Handler)) *Server {
	t.Helper()
	log := &bytes.Buffer{}
	m := rpc.NewMux(rpc.Config{
		Log:      &lockedWriter{w: log},
		Internal: func(http.Header) bool { return true },
		Authenticate: func(_ context.Context, h http.Header) (*rpc.Caller, error) {
			id, role, ok := strings.Cut(h.Get(callerHeader), "|")
			if !ok {
				return nil, nil
			}
			return &rpc.Caller{ID: id, Email: id + "@gatech.edu", Role: role}, nil
		},
	})
	for _, h := range newHandlers {
		if err := m.Register(h); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return &Server{URL: srv.URL + rpc.Prefix, Log: log}
}

// As is the client option that sends a call as the user id with role (MEMBER,
// ADMIN or SUPER_ADMIN). A client without it is anonymous.
func As(id, role string) connect.ClientOption {
	return connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set(callerHeader, id+"|"+role)
			return next(ctx, req)
		}
	}))
}

// Reply is what Post got back.
type Reply struct {
	Status int
	Body   map[string]any
}

// Post sends body, JSON text, to procedure (such as
// buzzv1connect.NotificationServiceSaveProcedure) as the user id, or anonymously
// when id is empty. It is for what a generated client cannot say: a field of
// the wrong type, or one the message does not have.
func (s *Server) Post(t *testing.T, procedure, id, role, body string) Reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+procedure, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if id != "" {
		req.Header.Set(callerHeader, id+"|"+role)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := Reply{Status: res.StatusCode, Body: map[string]any{}}
	if err := json.NewDecoder(res.Body).Decode(&out.Body); err != nil {
		t.Fatalf("%s: decode reply: %v", procedure, err)
	}
	return out
}

// User inserts a member with role into pool and returns the id, which the
// email follows ("<id>@gatech.edu", as Start's callers have).
func User(t *testing.T, pool *pgxpool.Pool, id, role string) string {
	t.Helper()
	_, err := pool.Exec(t.Context(),
		`INSERT INTO buzz_user (id, email, role) VALUES ($1, $2, $3)`, id, id+"@gatech.edu", role)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Refused fails the test unless err is the Connect error with code and message.
func Refused(t *testing.T, what string, err error, code connect.Code, message string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != code || ce.Message() != message {
		t.Errorf("%s: got %v, want %s %q", what, err, code, message)
	}
}

// Limiter is a rate limiter whose clock stands still in the middle of the
// current minute. The limiter counts in fixed windows that start on a multiple
// of the interval, a minute for every limit here but ratelimit.MemberInviteMail's
// hour, and keeps one row per key and window, so a test that makes enough calls
// to reach a limit, or reads the count of a key, would see its hits split over
// two rows if a window boundary fell in the middle. A frozen clock is in one
// window of each length for the whole test. It stays within a minute of the
// real one, as every limiter prunes the rows older than an hour before its own
// now.
func Limiter(pool *pgxpool.Pool) *ratelimit.Limiter {
	at := time.Now().Truncate(time.Minute).Add(30 * time.Second)
	return ratelimit.NewAt(pool, func() time.Time { return at })
}
