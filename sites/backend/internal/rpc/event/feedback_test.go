package event

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func submitFeedback(t *testing.T, c buzzv1connect.EventServiceClient, eventID string, rating int32, comment *string) error {
	t.Helper()
	_, err := c.SubmitFeedback(t.Context(), req(&buzzv1.EventServiceSubmitFeedbackRequest{EventId: eventID, Rating: rating, Comment: comment}))
	return err
}

func pendingFeedback(t *testing.T, c buzzv1connect.EventServiceClient) []string {
	t.Helper()
	res, err := c.PendingFeedback(t.Context(), req(&buzzv1.EventServicePendingFeedbackRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return idsOf(res.Msg.Events, func(e *buzzv1.EventServicePendingFeedbackResponse_Event) string { return e.Id })
}

func feedbackOf(t *testing.T, c buzzv1connect.EventServiceClient, eventID string) *buzzv1.EventServiceFeedbackResponse {
	t.Helper()
	res, err := c.Feedback(t.Context(), req(&buzzv1.EventServiceFeedbackRequest{EventId: eventID}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// attendedBy inserts an event that started at startsAt and checks each user in.
func (f *fixture) attendedBy(s spec, users ...string) string {
	f.t.Helper()
	id := f.event(s)
	for _, u := range users {
		f.checkIn(id, u, 10, s.startsAt)
	}
	return id
}

func TestSubmitFeedbackNeedsTheCallersOwnCheckIn(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "gbm", startsAt: clock.Add(-hour)}, "bob")

	err := submitFeedback(t, f.as("ada"), "gbm", 5, nil)

	rpctest.Refused(t, "bob's check-in", err, connect.CodeInvalidArgument, "You did not check in to this event.")
	if n := f.count(`SELECT count(*) FROM buzz_event_feedback`); n != 0 {
		t.Errorf("%d rows", n)
	}
}

func TestFeedbackIsTakenFromTheStartUntilFourteenDaysAfter(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "soon", startsAt: clock.Add(time.Millisecond)}, "ada")
	f.attendedBy(spec{id: "now", startsAt: clock}, "ada")
	f.attendedBy(spec{id: "last", startsAt: clock.Add(-14 * day)}, "ada")
	f.attendedBy(spec{id: "old", startsAt: clock.Add(-14*day - time.Millisecond)}, "ada")
	ada := f.as("ada")

	if got, want := pendingFeedback(t, ada), []string{"now", "last"}; !slices.Equal(got, want) {
		t.Errorf("pending = %v, want %v", got, want)
	}
	for _, id := range []string{"now", "last"} {
		if err := submitFeedback(t, ada, id, 3, nil); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	for _, id := range []string{"soon", "old"} {
		rpctest.Refused(t, id, submitFeedback(t, ada, id, 3, nil), connect.CodeInvalidArgument, "Feedback is closed for this event.")
	}
}

func TestFeedbackForAnArchivedOrMissingEventIsNotFound(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "gone", startsAt: clock.Add(-hour), archived: true}, "ada")

	for _, id := range []string{"gone", "nope"} {
		rpctest.Refused(t, id, submitFeedback(t, f.as("ada"), id, 4, nil), connect.CodeNotFound, "Event not found.")
	}
	if got := pendingFeedback(t, f.as("ada")); len(got) != 0 {
		t.Errorf("pending = %v", got)
	}
}

func TestPendingFeedbackIsTheCallersUnratedEventsNewestFirst(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "older", startsAt: clock.Add(-3 * day)}, "ada")
	f.attendedBy(spec{id: "newer", startsAt: clock.Add(-day)}, "ada")
	f.attendedBy(spec{id: "rated", startsAt: clock.Add(-2 * day)}, "ada", "bob")
	f.attendedBy(spec{id: "theirs", startsAt: clock.Add(-hour)}, "bob")
	f.event(spec{id: "skipped", startsAt: clock.Add(-hour)})
	if err := submitFeedback(t, f.as("ada"), "rated", 2, nil); err != nil {
		t.Fatal(err)
	}

	if got, want := pendingFeedback(t, f.as("ada")), []string{"newer", "older"}; !slices.Equal(got, want) {
		t.Errorf("ada = %v, want %v", got, want)
	}
	// Ada's answer takes nothing off bob's list.
	if got, want := pendingFeedback(t, f.as("bob")), []string{"theirs", "rated"}; !slices.Equal(got, want) {
		t.Errorf("bob = %v, want %v", got, want)
	}
}

func TestSubmitFeedbackAgainReplacesTheAnswer(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "gbm", startsAt: clock.Add(-hour)}, "ada")
	ada := f.as("ada")
	stored := func() (rating int32, comment *string) {
		f.scan(`SELECT rating, comment FROM buzz_event_feedback WHERE "eventId" = 'gbm' AND "userId" = 'ada'`, nil, &rating, &comment)
		return rating, comment
	}

	if err := submitFeedback(t, ada, "gbm", 2, ptr("  Loud room  ")); err != nil {
		t.Fatal(err)
	}
	if rating, comment := stored(); rating != 2 || comment == nil || *comment != "Loud room" {
		t.Errorf("first = %d %v", rating, comment)
	}
	if err := submitFeedback(t, ada, "gbm", 4, ptr(" \n ")); err != nil {
		t.Fatal(err)
	}
	if rating, comment := stored(); rating != 4 || comment != nil {
		t.Errorf("second = %d %v, want 4 and no comment", rating, comment)
	}
	if n := f.count(`SELECT count(*) FROM buzz_event_feedback`); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}

func TestSubmitFeedbackRefusesARatingOrCommentOutOfRange(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "gbm", startsAt: clock.Add(-hour)}, "ada")
	ada := f.as("ada")

	for _, rating := range []int32{0, 6} {
		if code := connect.CodeOf(submitFeedback(t, ada, "gbm", rating, nil)); code != connect.CodeInvalidArgument {
			t.Errorf("rating %d: %v", rating, code)
		}
	}
	if code := connect.CodeOf(submitFeedback(t, ada, "gbm", 3, ptr(strings.Repeat("é", 501)))); code != connect.CodeInvalidArgument {
		t.Errorf("501 characters: %v", code)
	}
	if err := submitFeedback(t, ada, "gbm", 3, ptr(strings.Repeat("é", 500))); err != nil {
		t.Errorf("500 characters: %v", err)
	}
}

func TestSubmitFeedbackTakesTenOfTheCallersTokensAMinute(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "gbm", startsAt: clock.Add(-hour)}, "ada", "bob")
	for range 10 {
		if err := submitFeedback(t, f.as("ada"), "gbm", 3, nil); err != nil {
			t.Fatal(err)
		}
	}

	err := submitFeedback(t, f.as("ada"), "gbm", 3, nil)

	rpctest.Refused(t, "the eleventh", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	if err := submitFeedback(t, f.as("bob"), "gbm", 3, nil); err != nil {
		t.Errorf("another member: %v", err)
	}
}

func TestFeedbackShowsOnlyTheCountUnderThreeAnswers(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "gbm", startsAt: clock.Add(-hour)}, "ada", "bob")
	officer := f.as("officer")

	if got := feedbackOf(t, officer, "gbm"); got.Count != 0 || got.Average != nil || len(got.Ratings) != 0 || len(got.Comments) != 0 {
		t.Errorf("nobody: %v", got)
	}
	for _, id := range []string{"ada", "bob"} {
		if err := submitFeedback(t, f.as(id), "gbm", 5, ptr("Loved it")); err != nil {
			t.Fatal(err)
		}
	}
	if got := feedbackOf(t, officer, "gbm"); got.Count != 2 || got.Average != nil || len(got.Ratings) != 0 || len(got.Comments) != 0 {
		t.Errorf("two: %v", got)
	}
}

func TestFeedbackAddsUpThreeAnswersAndNamesNobody(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "gbm", startsAt: clock.Add(-hour)}, "ada", "bob", "cy")
	// Sent in the reverse of the order they are listed in.
	for _, a := range []struct {
		user    string
		rating  int32
		comment *string
	}{{"ada", 5, ptr("Too long")}, {"bob", 4, ptr("Loved it")}, {"cy", 4, nil}} {
		if err := submitFeedback(t, f.as(a.user), "gbm", a.rating, a.comment); err != nil {
			t.Fatal(err)
		}
	}

	got := feedbackOf(t, f.as("officer"), "gbm")

	if got.Count != 3 || got.GetAverage() != 13.0/3 {
		t.Errorf("count %d, average %v", got.Count, got.GetAverage())
	}
	if want := []int32{0, 0, 0, 2, 1}; !slices.Equal(got.Ratings, want) {
		t.Errorf("ratings = %v, want %v", got.Ratings, want)
	}
	if want := []string{"Loved it", "Too long"}; !slices.Equal(got.Comments, want) {
		t.Errorf("comments = %v, want %v", got.Comments, want)
	}

	// No field could say who or when, and the answer holds nobody.
	var fields []string
	all := got.ProtoReflect().Descriptor().Fields()
	for i := range all.Len() {
		fields = append(fields, string(all.Get(i).Name()))
	}
	if want := []string{"count", "average", "ratings", "comments"}; !slices.Equal(fields, want) {
		t.Errorf("fields = %v, want %v", fields, want)
	}
	sent, err := protojson.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"ada", "bob", "cy", "Lovelace", "gatech"} {
		if strings.Contains(string(sent), who) {
			t.Errorf("the answer holds %q: %s", who, sent)
		}
	}
}

func TestFeedbackIsForOfficersAndSendingItForMembers(t *testing.T) {
	f := setup(t)
	f.attendedBy(spec{id: "gbm", startsAt: clock.Add(-hour)}, "ada")

	_, err := f.as("ada").Feedback(t.Context(), req(&buzzv1.EventServiceFeedbackRequest{EventId: "gbm"}))
	rpctest.Refused(t, "member", err, connect.CodePermissionDenied, "Officer access required.")
	_, err = f.anonymous().PendingFeedback(t.Context(), req(&buzzv1.EventServicePendingFeedbackRequest{}))
	rpctest.Refused(t, "anonymous list", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
	rpctest.Refused(t, "anonymous send", submitFeedback(t, f.anonymous(), "gbm", 5, nil), connect.CodeUnauthenticated, "UNAUTHORIZED")
	_, err = f.as("officer").Feedback(t.Context(), req(&buzzv1.EventServiceFeedbackRequest{EventId: "nope"}))
	rpctest.Refused(t, "no event", err, connect.CodeNotFound, "Event not found.")
}
