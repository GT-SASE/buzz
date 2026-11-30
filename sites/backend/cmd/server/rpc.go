package main

import (
	"net/http"
	"os"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/auth"
	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/announcement"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/chapter"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/committee"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/event"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/headshot"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/mentorship"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/notification"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/page"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/resume"
)

// stack is everything one copy of the services runs on: who may call it, and the
// pool it reads. cfg decides who gets in: without Internal nobody does, and
// without Authenticate every caller is anonymous and refused. The pool is nil
// only when no database is configured, and then no caller gets past access.
type stack struct {
	cfg  rpc.Config
	pool *pgxpool.Pool
}

// newCommittee is committee.New; a test swaps it to see what each stack is given.
var newCommittee = committee.New

// registerServices mounts every service on m. It returns an error when a method
// has no access option, so the server never starts with an unguarded one. It
// runs once per stack (see mountRPC), and a service that reads the database must
// be built here from that stack's pool and from no other, or a shadow call could
// reach the live pool.
//
// notifier is what the stack may send with: the live stack's own, and nil on the
// shadow stack, which never sends. Its pool is read only, so no send could follow
// a commit there, and a nil notifier makes that a rule of its own.
func registerServices(m *rpc.Mux, pool *pgxpool.Pool, notifier *notify.Notifier) error {
	for _, newHandler := range []func(...connect.HandlerOption) (string, http.Handler){
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewAuthServiceHandler(auth.Service{}, opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewCommitteeServiceHandler(newCommittee(pool, notifier), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewNotificationServiceHandler(notification.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewResumeServiceHandler(resume.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewPageServiceHandler(page.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewAnnouncementServiceHandler(announcement.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewHeadshotServiceHandler(headshot.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewMentorshipServiceHandler(mentorship.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			// TODO: nothing announces a flip yet, so a nil Announcer and a nil Defer
			// (the notice is sent in place, within a deadline). notify.Notifier takes
			// the announcement over with the election messages; the deferral waits for
			// the deploy that proves the response can go out before the work ends.
			return buzzv1connect.NewElectionServiceHandler(election.New(pool, flow.New(pool, nil), nil), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewEventServiceHandler(event.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewAuditServiceHandler(audit.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewChapterServiceHandler(chapter.New(pool, clock), opts...)
		},
	} {
		if err := m.Register(newHandler); err != nil {
			return err
		}
	}
	return nil
}

// mountRPC serves the Connect services under rpc.Prefix, twice: live, and
// shadow for the calls that carry rpc.ShadowHeader. The shadow stack's pool is
// held read only by Postgres, so a shadow call cannot write. A nil shadow means
// that pool is not available: shadow calls get 503 and nothing runs.
func mountRPC(mux *http.ServeMux, live stack, shadow *stack) error {
	l := rpc.NewMux(live.cfg)
	if err := registerServices(l, live.pool, notify.FromEnv(os.Getenv)); err != nil {
		return err
	}
	var s http.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "shadow stack unavailable", http.StatusServiceUnavailable)
	})
	if shadow != nil {
		m := rpc.NewMux(shadow.cfg)
		if err := registerServices(m, shadow.pool, nil); err != nil {
			return err
		}
		s = m
	}
	mux.Handle(rpc.Prefix+"/", rpc.SplitShadow(l, s))
	return nil
}
