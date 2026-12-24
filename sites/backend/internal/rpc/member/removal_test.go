package member

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/headshot"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func removeSelf(t *testing.T, c buzzv1connect.MemberServiceClient) error {
	t.Helper()
	_, err := c.RemoveSelf(t.Context(), connect.NewRequest(&buzzv1.MemberServiceRemoveSelfRequest{Confirm: "REMOVE"}))
	return err
}

func remove(t *testing.T, c buzzv1connect.MemberServiceClient, id string) error {
	t.Helper()
	_, err := c.Remove(t.Context(), connect.NewRequest(&buzzv1.MemberServiceRemoveRequest{UserId: id, Confirm: "REMOVE"}))
	return err
}

func handover(t *testing.T, c buzzv1connect.MemberServiceClient) *buzzv1.MemberServiceHandoverResponse {
	t.Helper()
	res, err := c.Handover(t.Context(), connect.NewRequest(&buzzv1.MemberServiceHandoverRequest{}))
	return must(t, res, err)
}

// election is an election with one position, whose approved candidates got the
// ballots given.
func (r rig) election(t *testing.T, id, year, phase, position string, ballots map[string]int) {
	t.Helper()
	r.exec(t, `INSERT INTO buzz_election (id, year, title, phase) VALUES ($1, $2, $1, $3)`, id, year, phase)
	r.seat(t, id, position, ballots)
}

// seat adds a position to an election, and its candidates.
func (r rig) seat(t *testing.T, election, position string, ballots map[string]int) {
	t.Helper()
	pos := election + "-" + position
	r.exec(t, `INSERT INTO buzz_election_position (id, "electionId", title, "sortOrder")
		VALUES ($1, $2::varchar, $3, (SELECT count(*) FROM buzz_election_position WHERE "electionId" = $2::varchar))`, pos, election, position)
	for user, n := range ballots {
		candidate := pos + "-" + user
		r.exec(t, `INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status)
			VALUES ($1, $2, $3, 'vote for me', 'approved')`, candidate, pos, user)
		for range n {
			r.exec(t, `INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ($1, $2)`, pos, candidate)
		}
	}
}

func TestHandover(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.svc.now = func() time.Time { return at("2031-09-01T12:00:00Z") }
	// The class of 2031 has left once the school year of fall 2031 starts.
	r.exec(t, `INSERT INTO buzz_member_profile ("userId", "graduationYear") VALUES ('officer', 2031), ('super', 2032)`)
	r.event(t, "kept", at("2031-03-01T18:00:00Z"), false)
	r.event(t, "gone", at("2031-04-01T18:00:00Z"), true)
	r.checkIn(t, "officer", "kept", 10, at("2031-03-01T18:05:00Z"))
	r.checkIn(t, "officer", "gone", 10, at("2031-04-01T18:05:00Z"))

	ids := func(res *buzzv1.MemberServiceHandoverResponse) []string {
		out := make([]string, len(res.People))
		for i, p := range res.People {
			out[i] = p.Id
		}
		return out
	}

	before := handover(t, r.super())
	if got, want := ids(before), []string{"super", "officer", "creator"}; !slices.Equal(got, want) || before.ResultsPublished {
		t.Fatalf("before any election: %v published %v, want %v and false", got, before.ResultsPublished, want)
	}
	olive := before.People[1]
	if olive.GetGraduationYear() != 2031 || !olive.GraduationPassed || olive.Role != buzzv1.Role_ROLE_ADMIN || olive.Email != "officer@gatech.edu" {
		t.Errorf("the officer = %v, want a 2031 graduate who has left", olive)
	}
	if got := olive.LastCheckInAt.AsTime(); !got.Equal(at("2031-03-01T18:05:00Z")) {
		t.Errorf("last check-in %v, want the one at the event that is not archived", got)
	}
	if p := before.People[0]; p.GraduationPassed || p.LastCheckInAt != nil || len(p.Seats) != 0 {
		t.Errorf("the super admin = %v, want nothing to say about them", p)
	}

	r.election(t, "done", "2030-2031", "published", "President", map[string]int{"officer": 2})
	r.seat(t, "done", "Treasurer", map[string]int{"member": 1})
	after := handover(t, r.super())
	if got, want := ids(after), []string{"super", "officer", "creator", "member"}; !slices.Equal(got, want) || !after.ResultsPublished {
		t.Fatalf("after publishing: %v published %v, want %v and true", got, after.ResultsPublished, want)
	}
	if got := after.People[1].Seats; !slices.Equal(got, []string{"President"}) {
		t.Errorf("the officer's seats = %v", got)
	}
	if p := after.People[3]; p.Role != buzzv1.Role_ROLE_MEMBER || !slices.Equal(p.Seats, []string{"Treasurer"}) {
		t.Errorf("the winner without access = %v", p)
	}
	// Reading it changed nobody.
	if r.role(t, "member") != "MEMBER" || r.role(t, "officer") != "ADMIN" || r.count(t, `SELECT count(*) FROM buzz_audit_log`) != 0 {
		t.Error("Handover wrote something")
	}
}

func TestRemovalGates(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.user(t, "target", ptr("Tess Target"), "MEMBER")

	rpctest.Refused(t, "Remove as a member", remove(t, r.member(), "target"), connect.CodePermissionDenied, "Super admin access required.")
	rpctest.Refused(t, "Remove as an officer", remove(t, r.officer(), "target"), connect.CodePermissionDenied, "Super admin access required.")
	rpctest.Refused(t, "Remove signed out", remove(t, r.anonymous(), "target"), connect.CodeUnauthenticated, "UNAUTHORIZED")
	rpctest.Refused(t, "RemoveSelf signed out", removeSelf(t, r.anonymous()), connect.CodeUnauthenticated, "UNAUTHORIZED")
	// A session that still claims the role the row has lost.
	rpctest.Refused(t, "Remove with a stale role", remove(t, r.as("member", "SUPER_ADMIN"), "target"), connect.CodePermissionDenied, "Super admin access required.")

	officers := "Officers are changed to Member before their account can be removed. Ask a super admin."
	rpctest.Refused(t, "RemoveSelf as an officer", removeSelf(t, r.officer()), connect.CodeFailedPrecondition, officers)
	// The only super admin cannot go, by either door.
	rpctest.Refused(t, "RemoveSelf as the last super admin", removeSelf(t, r.super()), connect.CodeFailedPrecondition, officers)
	rpctest.Refused(t, "Remove of oneself as the last super admin", remove(t, r.super(), "super"), connect.CodeFailedPrecondition, officers)
	rpctest.Refused(t, "Remove of an officer", remove(t, r.super(), "officer"), connect.CodeFailedPrecondition, "Change their role to Member first.")
	rpctest.Refused(t, "Remove of nobody", remove(t, r.super(), "nobody"), connect.CodeNotFound, "Member not found.")

	_, err := r.member().RemoveSelf(t.Context(), connect.NewRequest(&buzzv1.MemberServiceRemoveSelfRequest{Confirm: "remove"}))
	violations(t, err)
	_, err = r.super().Remove(t.Context(), connect.NewRequest(&buzzv1.MemberServiceRemoveRequest{UserId: "target"}))
	violations(t, err)

	if n := r.count(t, `SELECT count(*) FROM buzz_user WHERE email LIKE '%@removed.invalid'`) + r.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Fatalf("the refused calls wrote %d rows", n)
	}

	if err := remove(t, r.super(), "target"); err != nil {
		t.Fatal(err)
	}
	rpctest.Refused(t, "Remove twice", remove(t, r.super(), "target"), connect.CodeNotFound, "Member not found.")
	_, err = setRole(t, r.super(), "target", buzzv1.Role_ROLE_ADMIN)
	rpctest.Refused(t, "SetRole of a removed account", err, connect.CodeNotFound, "Member not found.")
	_, err = r.officer().SetGraduationYear(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetGraduationYearRequest{UserId: "target", GraduationYear: ptr(int32(2030))}))
	rpctest.Refused(t, "SetGraduationYear of a removed account", err, connect.CodeNotFound, "Member not found.")
	_, err = r.officer().ById(t.Context(), connect.NewRequest(&buzzv1.MemberServiceByIdRequest{Id: "target"}))
	rpctest.Refused(t, "ById of a removed account", err, connect.CodeNotFound, "Member not found.")
}

func TestRemovalAgainstRoleChanges(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.user(t, "second", nil, "SUPER_ADMIN")
	second := r.as("second", "SUPER_ADMIN")

	both := func(a, b func() error) (errA, errB error) {
		var wg sync.WaitGroup
		wg.Go(func() { errA = a() })
		wg.Go(func() { errB = b() })
		wg.Wait()
		return errA, errB
	}

	for i := range 8 {
		id := r.user(t, fmt.Sprintf("promoted%d", i), nil, "MEMBER")
		// Whichever lands first, no removed account holds access.
		promote, removal := both(
			func() error { _, err := setRole(t, r.super(), id, buzzv1.Role_ROLE_ADMIN); return err },
			func() error { return remove(t, second, id) },
		)
		if (promote == nil) == (removal == nil) {
			t.Fatalf("promotion and removal: %v and %v, want exactly one to do it", promote, removal)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_user WHERE email LIKE '%@removed.invalid' AND role <> 'MEMBER'`); n != 0 {
			t.Fatalf("%d removed accounts hold access", n)
		}
	}
	for i := range 8 {
		id := r.user(t, fmt.Sprintf("twice%d", i), nil, "MEMBER")
		a, b := both(
			func() error { return remove(t, r.super(), id) },
			func() error { return remove(t, second, id) },
		)
		if (a == nil) == (b == nil) {
			t.Fatalf("two removals of one account: %v and %v, want exactly one to do it", a, b)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log WHERE action = 'member.remove' AND "targetId" = $1`, id); n != 1 {
			t.Errorf("%s was logged %d times", id, n)
		}
	}
	// A demotion racing the demoted super admin's own removal of a member.
	for i := range 8 {
		id := r.user(t, fmt.Sprintf("demoted%d", i), nil, "MEMBER")
		r.exec(t, `UPDATE buzz_user SET role = 'SUPER_ADMIN' WHERE id = 'second'`)
		demote, removal := both(
			func() error { _, err := setRole(t, r.super(), "second", buzzv1.Role_ROLE_MEMBER); return err },
			func() error { return remove(t, second, id) },
		)
		if demote != nil {
			t.Fatal(demote)
		}
		if removal != nil {
			rpctest.Refused(t, "the demoted one's removal", removal, connect.CodePermissionDenied, "Super admin access required.")
		}
	}
}

func TestRemoval(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.user(t, "gone", ptr("Gina Gone"), "MEMBER")
	r.user(t, "waiting", ptr("Wes Waiting"), "MEMBER")
	r.exec(t, `UPDATE buzz_user SET image = 'https://example.com/g.png', "emailVerified" = now() WHERE id = 'gone'`)
	for _, q := range []string{
		`INSERT INTO buzz_account ("userId", type, provider, "providerAccountId") VALUES ('gone', 'oidc', 'google', 'g-1')`,
		`INSERT INTO buzz_session ("sessionToken", "userId", expires) VALUES ('t', 'gone', now() + interval '1 day')`,
		`INSERT INTO buzz_verification_token (identifier, token, expires) VALUES ('Gone@gatech.edu', 'v', now())`,
		`INSERT INTO buzz_member_profile ("userId", "graduationYear") VALUES ('gone', 2032)`,
		`INSERT INTO buzz_resume ("userId", "fileName", "mimeType", "byteSize", "fileBytes") VALUES ('gone', 'Gina_Gone.pdf', 'application/pdf', 1, 'x')`,
		`INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ('gone', 'image/jpeg', 1, 'x', 'e')`,
		`INSERT INTO buzz_notification_preference ("userId") VALUES ('gone')`,
		`INSERT INTO buzz_leaderboard_preference ("userId") VALUES ('gone')`,
		`INSERT INTO buzz_committee_cycle (id, "closesAt") VALUES ('fall-2031', now())`,
		`INSERT INTO buzz_committee_application ("userId", cycle, "wantsEvents", "discordHandle") VALUES ('gone', 'fall-2031', true, 'gina')`,
		`INSERT INTO buzz_mentorship_enrollment ("userId", role, year) VALUES ('gone', 'mentee', '2031-2032')`,
		`INSERT INTO buzz_kin_group (id, year, name, semester) VALUES ('kin', '2031-2032', 'Kin', 'fall-2031')`,
		`INSERT INTO buzz_kin_membership ("userId", semester, "groupId") VALUES ('gone', 'fall-2031', 'kin')`,
		`INSERT INTO buzz_audit_log ("actorId", action, "targetType", "targetId", "targetLabel", after) VALUES
			('officer', 'member.set_role', 'member', 'gone', 'gone@gatech.edu', '{"role": "MEMBER"}'),
			('officer', 'resume.download', 'member', 'gone', 'gone@gatech.edu', '{"fileName": "Gina_Gone.pdf"}'),
			('officer', 'committee.set_status', 'application', 'a1', 'gone@gatech.edu', '{"status": "accepted"}'),
			('officer', 'election.review_candidate', 'election', 'done', 'done', '{"candidate": "Gina Gone", "status": "approved"}'),
			('officer', 'export.roster', 'roster', NULL, NULL, '{"rows": 1, "search": "gina gone"}'),
			('officer', 'member.set_role', 'member', 'member', 'member@gatech.edu', '{"role": "MEMBER"}')`,
	} {
		r.exec(t, q)
	}

	// A past check-in, and two full events ahead: one whose seat they hold, one
	// whose line they are in.
	soon := time.Now().Add(48 * time.Hour)
	r.event(t, "past", at("2025-09-01T18:00:00Z"), false)
	r.checkIn(t, "gone", "past", 10, at("2025-09-01T18:05:00Z"))
	r.ledger(t, "gone", "past", "check_in", 10, at("2025-09-01T18:05:00Z"))
	r.event(t, "full", soon, false)
	r.event(t, "later", soon.Add(time.Hour), false)
	r.exec(t, `UPDATE buzz_event SET "maxCheckIns" = 1 WHERE id IN ('full', 'later')`)
	r.exec(t, `INSERT INTO buzz_event_rsvp ("eventId", "userId") VALUES ('full', 'gone'), ('later', 'member')`)
	r.exec(t, `INSERT INTO buzz_event_waitlist ("eventId", "userId") VALUES ('full', 'waiting'), ('later', 'gone')`)

	r.election(t, "done", "2030-2031", "published", "President", map[string]int{"gone": 2, "member": 1})
	r.exec(t, `INSERT INTO buzz_election_roll ("electionId", "userId") VALUES ('done', 'gone'), ('done', 'member')`)
	r.exec(t, `INSERT INTO buzz_election_voter ("electionId", "positionId", "voterId") VALUES ('done', 'done-President', 'gone')`)
	r.election(t, "open", "2031-2032", "nominating", "President", map[string]int{"gone": 0})

	before := r.count(t, `SELECT count(*) FROM buzz_election_ballot`)

	if err := removeSelf(t, r.as("gone", "MEMBER")); err != nil {
		t.Fatal(err)
	}

	for query, want := range map[string]int{
		`SELECT count(*) FROM buzz_user WHERE id = 'gone' AND name = 'Former member' AND email LIKE 'removed-%@removed.invalid'
			AND image IS NULL AND "emailVerified" IS NULL AND role = 'MEMBER'`: 1,
		`SELECT count(*) FROM buzz_account WHERE "userId" = 'gone'`:                 0,
		`SELECT count(*) FROM buzz_session WHERE "userId" = 'gone'`:                 0,
		`SELECT count(*) FROM buzz_verification_token`:                              0,
		`SELECT count(*) FROM buzz_member_profile WHERE "userId" = 'gone'`:          0,
		`SELECT count(*) FROM buzz_resume WHERE "userId" = 'gone'`:                  0,
		`SELECT count(*) FROM buzz_board_photo WHERE "userId" = 'gone'`:             0,
		`SELECT count(*) FROM buzz_notification_preference WHERE "userId" = 'gone'`: 0,
		`SELECT count(*) FROM buzz_leaderboard_preference WHERE "userId" = 'gone'`:  0,
		`SELECT count(*) FROM buzz_committee_application WHERE "userId" = 'gone'`:   0,
		`SELECT count(*) FROM buzz_mentorship_enrollment WHERE "userId" = 'gone'`:   0,
		`SELECT count(*) FROM buzz_kin_membership WHERE "userId" = 'gone'`:          0,
		`SELECT count(*) FROM buzz_event_rsvp WHERE "userId" = 'gone'`:              0,
		`SELECT count(*) FROM buzz_event_waitlist WHERE "userId" = 'gone'`:          0,
		// The freed seat went to the one waiting, and the full event they queued for is as it was.
		`SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = 'full' AND "userId" = 'waiting'`: 1,
		`SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = 'later' AND "userId" = 'member'`: 1,
		// What counts stays.
		`SELECT count(*) FROM buzz_event_check_in WHERE "userId" = 'gone'`:                                 1,
		`SELECT count(*) FROM buzz_points_ledger WHERE "userId" = 'gone'`:                                  1,
		`SELECT count(*) FROM buzz_election_roll WHERE "userId" = 'gone'`:                                  1,
		`SELECT count(*) FROM buzz_election_voter WHERE "voterId" = 'gone'`:                                1,
		`SELECT count(*) FROM buzz_election_candidate WHERE id = 'done-President-gone' AND statement = ''`: 1,
		// A nomination not yet voted on is withdrawn.
		`SELECT count(*) FROM buzz_election_candidate WHERE id = 'open-President-gone'`: 0,
		// The log keeps what happened and not who it happened to.
		`SELECT count(*) FROM buzz_audit_log WHERE concat("targetLabel", before::text, after::text) ~* 'gina|gone@gatech'`: 0,
		`SELECT count(*) FROM buzz_audit_log`: 7,
		`SELECT count(*) FROM buzz_audit_log WHERE action = 'member.remove' AND "actorId" = 'gone' AND "targetId" = 'gone'
			AND "targetLabel" IS NULL AND before IS NULL AND after IS NULL`: 1,
		`SELECT count(*) FROM buzz_audit_log WHERE "targetLabel" = 'member@gatech.edu'`: 1,
	} {
		if n := r.count(t, query); n != want {
			t.Errorf("%s = %d, want %d", query, n, want)
		}
	}
	if n := r.count(t, `SELECT count(*) FROM buzz_election_ballot`); n != before {
		t.Errorf("%d ballots, want the %d there were", n, before)
	}

	// The election they won: the votes stand, the seat is open, the export has no address.
	candidates, err := r.svc.q.ElectionTallyCandidates(t.Context(), "done")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 2 {
		t.Fatalf("%d candidates in the tally, want 2", len(candidates))
	}
	for _, c := range candidates {
		if c.ID == "done-President-gone" && (c.Name.String != "Former member" || c.Email != "") {
			t.Errorf("the tally names %q <%s>", c.Name.String, c.Email)
		}
	}
	seats, published, err := headshot.PublicBoard(t.Context(), r.svc.q)
	if err != nil || !published || len(seats) != 1 || seats[0].Name != "" || seats[0].UserID != "" {
		t.Errorf("the board = %v %v %v, want one open seat", seats, published, err)
	}

	// No list has them.
	list, err := r.officer().List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{}))
	members := must(t, list, err)
	if members.Total != 5 || len(members.Members) != 5 {
		t.Errorf("the roster has %d of %d, want the 5 others", len(members.Members), members.Total)
	}
	export, err := r.officer().ExportRoster(t.Context(), connect.NewRequest(&buzzv1.MemberServiceExportRosterRequest{}))
	if n := len(must(t, export, err).Members); n != 5 {
		t.Errorf("the export has %d, want 5", n)
	}
	if n := r.count(t, `SELECT count(*) FROM buzz_audit_log WHERE action = 'export.roster'`); n != 2 {
		t.Errorf("%d exports logged", n)
	}
	board, err := r.member().Leaderboard(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardRequest{Period: buzzv1.LeaderboardPeriod_LEADERBOARD_PERIOD_ALL}))
	if top := must(t, board, err).Top; len(top) != 0 {
		t.Errorf("the leaderboard lists %v", top)
	}
	roll, err := r.svc.q.ElectionRollRecipients(t.Context(), "done")
	if err != nil || len(roll) != 1 || roll[0].ID != "member" {
		t.Errorf("the voters to mail = %v %v, want the member alone", roll, err)
	}
	rule, err := r.svc.q.ElectionRuleRecipients(t.Context(), buzz.ElectionRuleRecipientsParams{
		FromAt: at("2025-07-25T00:00:00Z"), ToAt: at("2026-07-25T00:00:00Z"), MinCheckIns: 1,
	})
	if err != nil || len(rule) != 0 {
		t.Errorf("the members to mail by the rule = %v %v, want none", rule, err)
	}

	// The same Google account is free to sign up again.
	r.exec(t, `INSERT INTO buzz_user (id, email, role) VALUES ('again', 'gone@gatech.edu', 'MEMBER')`)
	r.exec(t, `INSERT INTO buzz_account ("userId", type, provider, "providerAccountId") VALUES ('again', 'oidc', 'google', 'g-1')`)
}
