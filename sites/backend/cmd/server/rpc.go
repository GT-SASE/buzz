package main

import (
	"net/http"
	"os"

	"connectrpc.com/connect"
	"github.com/gin-gonic/gin"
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
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/member"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/mentorship"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/notification"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/page"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/resume"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/sitecontent"
)

// stack is everything the services run on: who may call them, and the pool they
// read. cfg decides who gets in: without Internal nobody does, and
// without Authenticate every caller is anonymous and refused. The pool is nil
// only when no database is configured, and then no caller gets past access.
type stack struct {
	cfg  rpc.Config
	pool *pgxpool.Pool
	// fromRequest is who a request from the browser is, by its session cookie, for
	// the routes that are not RPCs (portal.go). Nil, like a nil cfg.Authenticate,
	// makes every request anonymous.
	fromRequest authenticateRequest
}

// newCommittee, newEvent and newFlow are committee.New, event.New and flow.New; a test swaps them to
// see what the stack is given.
var (
	newCommittee = committee.New
	newEvent     = event.New
	newFlow      = flow.New
)

// registerServices mounts every service on m. It returns an error when a method
// has no access option, so the server never starts with an unguarded one.
//
// notifier is what the services send with: nil sends nothing, as in a test.
func registerServices(m *rpc.Mux, pool *pgxpool.Pool, notifier *notify.Notifier) error {
	// Members need it too: removing an account gives up its seats as a cancel does.
	events := newEvent(pool, notifier)
	for _, newHandler := range []func(...connect.HandlerOption) (string, http.Handler){
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewAuthServiceHandler(auth.Service{}, opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewCommitteeServiceHandler(newCommittee(pool, notifier), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewMemberServiceHandler(member.New(pool, events), opts...)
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
			return buzzv1connect.NewSiteContentServiceHandler(sitecontent.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewHeadshotServiceHandler(headshot.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewMentorshipServiceHandler(mentorship.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			// The flow sends a phase with the notifier, so a nil one announces and
			// queues nothing.
			return buzzv1connect.NewElectionServiceHandler(election.New(pool, newFlow(pool, flow.NewSender(notifier, pool))), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewEventServiceHandler(events, opts...)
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

// mountRPC serves the Connect services under rpc.Prefix. rpc.Mux is an
// http.Handler that routes by the full path, so Gin hands it the whole subtree.
func mountRPC(engine *gin.Engine, live stack) error {
	m := rpc.NewMux(live.cfg)
	if err := registerServices(m, live.pool, notify.FromEnv(os.Getenv)); err != nil {
		return err
	}
	engine.Any(rpc.Prefix+"/*path", gin.WrapH(m))
	return nil
}
