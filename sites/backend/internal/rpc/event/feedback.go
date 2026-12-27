package event

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
)

// What members say of an event they checked in to. A member writes and reads
// only their own, and officers read totals and comments with nothing of who
// gave them: no response here has a member or the time of an answer.

const (
	// feedbackWindow is how long after its start an event takes feedback.
	feedbackWindow = 14 * 24 * time.Hour
	// feedbackMinAnswers is how many answers it takes before an officer is shown
	// more than the count, so that nobody can be singled out.
	feedbackMinAnswers = 3
	feedbackCommentMax = 500
)

// feedbackRefusal is the one rule of who may rate an event and when: a member
// who checked in, an event that is not archived, from its start until
// feedbackWindow after it. PendingFeedback asks its query for the same events.
func feedbackRefusal(e buzz.EventFeedbackGateRow, now time.Time) error {
	switch {
	case e.ArchivedAt.Valid:
		return notFound()
	case !e.Attended:
		return badRequest("You did not check in to this event.")
	case now.Before(e.StartsAt) || now.After(e.StartsAt.Add(feedbackWindow)):
		return badRequest("Feedback is closed for this event.")
	}
	return nil
}

// PendingFeedback is what the caller can still rate and has not, newest first.
func (s *Service) PendingFeedback(ctx context.Context, _ *connect.Request[buzzv1.EventServicePendingFeedbackRequest]) (*connect.Response[buzzv1.EventServicePendingFeedbackResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	rows, err := s.q.EventFeedbackPending(ctx, buzz.EventFeedbackPendingParams{
		UserID:      c.ID,
		StartedFrom: pgtype.Timestamptz{Time: now.Add(-feedbackWindow), Valid: true},
		StartedTo:   pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		return nil, err
	}
	res := &buzzv1.EventServicePendingFeedbackResponse{}
	for _, r := range rows {
		res.Events = append(res.Events, &buzzv1.EventServicePendingFeedbackResponse_Event{
			Id: r.ID, Title: r.Title, StartsAt: ts(r.StartsAt),
		})
	}
	return connect.NewResponse(res), nil
}

// SubmitFeedback saves the caller's answer for one event, replacing any earlier
// one. The member is the caller, never a request field. It writes no audit row,
// which would name them to officers.
func (s *Service) SubmitFeedback(ctx context.Context, req *connect.Request[buzzv1.EventServiceSubmitFeedbackRequest]) (*connect.Response[buzzv1.EventServiceSubmitFeedbackResponse], error) {
	c, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	var vs []rpc.Violation
	comment := trimmed(req.Msg.Comment, feedbackCommentMax, "comment", &vs)
	if len(vs) > 0 {
		return nil, rpc.Invalid(vs...)
	}
	if comment != nil && *comment == "" {
		comment = nil
	}
	if err := s.limit.Assert(ctx, "feedback:"+c.ID, ratelimit.Feedback); err != nil {
		return nil, err
	}

	gate, err := s.q.EventFeedbackGate(ctx, buzz.EventFeedbackGateParams{EventID: req.Msg.EventId, UserID: c.ID})
	if noRows(err) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	if err := feedbackRefusal(gate, s.now()); err != nil {
		return nil, err
	}
	if err := s.q.EventFeedbackSave(ctx, buzz.EventFeedbackSaveParams{
		EventID: req.Msg.EventId, UserID: c.ID, Rating: req.Msg.Rating, Comment: pgText(comment),
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.EventServiceSubmitFeedbackResponse{}), nil
}

// Feedback is the answers for one event, added up. Under feedbackMinAnswers it
// is the count alone.
func (s *Service) Feedback(ctx context.Context, req *connect.Request[buzzv1.EventServiceFeedbackRequest]) (*connect.Response[buzzv1.EventServiceFeedbackResponse], error) {
	ev, err := s.q.EventTitleByID(ctx, req.Msg.EventId)
	if noRows(err) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	// One read, so the count that unlocks the rest is the count of the rest.
	rows, err := s.q.EventFeedbackAnswers(ctx, ev.ID)
	if err != nil {
		return nil, err
	}
	res := &buzzv1.EventServiceFeedbackResponse{Count: count(len(rows))}
	if len(rows) < feedbackMinAnswers {
		return connect.NewResponse(res), nil
	}
	res.Ratings = make([]int32, 5)
	sum := 0
	for _, r := range rows {
		// The table holds 1 to 5 and nothing else.
		res.Ratings[r.Rating-1]++
		sum += int(r.Rating)
		if r.Comment.Valid {
			res.Comments = append(res.Comments, r.Comment.String)
		}
	}
	average := float64(sum) / float64(len(rows))
	res.Average = &average
	return connect.NewResponse(res), nil
}
