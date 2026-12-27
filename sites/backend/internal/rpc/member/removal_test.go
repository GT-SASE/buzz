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
	// Spring: the class of 2031 graduates this year, and the class of 2030 has left.
	r.svc.now = func() time.Time { return at("2031-04-02T12:00:00Z") }
	r.exec(t, `INSERT INTO buzz_member_profile ("userId", "graduationYear") VALUES ('officer', 2030), ('super', 2031), ('creator', 2032)`)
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
	if olive.GetGraduationYear() != 2030 || !olive.GraduationPassed || olive.GraduatesThisYear || olive.Role != buzzv1.Role_ROLE_ADMIN || olive.Email != "officer@gatech.edu" {
		t.Errorf("the officer = %v, want a 2030 graduate who has left", olive)
	}
	if this, later := before.People[0], before.People[2]; !this.GraduatesThisYear || this.GraduationPassed || later.GraduatesThisYear || later.GraduationPassed {
		t.Errorf("this year's graduate = %v and next year's = %v", this, later)
	}
	if got := olive.LastCheckInAt.AsTime(); !got.Equal(at("2031-03-01T18:05:00Z")) {
		t.Errorf("last check-in %v, want the one at the event that is not archived", got)
	}
	if p := before.People[0]; p.LastCheckInAt != nil || len(p.Seats) != 0 {
		t.Errorf("the super admin = %v, want no check-in and no seat", p)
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
	r.exec(t, `INSERT INTO buzz_event_feedback ("eventId", "userId", rating, comment) VALUES ('past', 'gone', 4, 'mine'), ('past', 'member', 5, NULL)`)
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
		`SELECT count(*) FROM buzz_event_feedback WHERE "userId" = 'gone'`:          0,
		`SELECT count(*) FROM buzz_event_feedback WHERE "userId" = 'member'`:        1,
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

	// The attendance file adds up to the count, with no address for them.
	exported, err := r.svc.q.EventExportRows(t.Context(), buzz.EventExportRowsParams{EventId: "past", Limit: 10})
	if err != nil || len(exported) != 1 || exported[0].Email != "" || exported[0].Name.String != "Former member" {
		t.Errorf("the attendance file = %+v %v, want the one check-in with no address", exported, err)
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

// The seats are those of every published election of the latest school year, the
// newest election deciding each position, so that a special election for one seat
// takes nothing from the rest of the board.
func TestHandoverAcrossASpecialElection(t *testing.T) {
	r := newRig(t)
	r.people(t)
	for _, id := range []string{"old", "new", "other"} {
		r.user(t, id, nil, "MEMBER")
	}
	r.election(t, "before", "2029-2030", "published", "Historian", map[string]int{"old": 1})
	r.election(t, "main", "2030-2031", "published", "President", map[string]int{"officer": 2})
	r.seat(t, "main", "Treasurer", map[string]int{"member": 1})
	r.seat(t, "main", "Secretary", map[string]int{})
	r.seat(t, "main", "Webmaster", map[string]int{"creator": 1, "super": 1})
	// The special election is after July 25, so in the next school year.
	r.election(t, "special", "2031-2032", "published", "Treasurer", map[string]int{"new": 1})
	r.election(t, "running", "2031-2032", "nominating", "President", map[string]int{"other": 0})
	for id, created := range map[string]string{"before": "2030-04-01", "main": "2031-04-01", "special": "2031-09-01", "running": "2031-09-02"} {
		r.exec(t, `UPDATE buzz_election SET "createdAt" = $2 WHERE id = $1`, id, at(created+"T12:00:00Z"))
	}

	res := handover(t, r.super())
	if want := []string{"special (2031-2032)", "main (2030-2031)"}; !slices.Equal(res.Elections, want) {
		t.Errorf("results of %q, want %q", res.Elections, want)
	}
	if !slices.Equal(res.OpenSeats, []string{"Secretary"}) {
		t.Errorf("open seats = %v, want the one nobody stood for", res.OpenSeats)
	}
	seats, tied := map[string][]string{}, map[string][]string{}
	for _, p := range res.People {
		seats[p.Id], tied[p.Id] = p.Seats, p.TiedSeats
	}
	for id, want := range map[string][]string{"officer": {"President"}, "new": {"Treasurer"}, "creator": nil, "super": nil} {
		if !slices.Equal(seats[id], want) {
			t.Errorf("%s's seats = %v, want %v", id, seats[id], want)
		}
	}
	for _, id := range []string{"creator", "super"} {
		if !slices.Equal(tied[id], []string{"Webmaster"}) {
			t.Errorf("%s's tied seats = %v, want Webmaster", id, tied[id])
		}
	}
	for _, id := range []string{"member", "old", "other"} {
		if _, listed := seats[id]; listed {
			t.Errorf("%s is listed, and holds no seat of this year and no access", id)
		}
	}

	// A winner whose account is removed leaves their seat without one.
	if err := remove(t, r.super(), "new"); err != nil {
		t.Fatal(err)
	}
	if got := handover(t, r.super()).OpenSeats; !slices.Equal(got, []string{"Treasurer", "Secretary"}) {
		t.Errorf("open seats = %v, want the removed winner's too", got)
	}

	// The next April election replaces both.
	r.election(t, "next", "2031-2032", "published", "President", map[string]int{"other": 1})
	r.seat(t, "next", "Treasurer", map[string]int{"old": 1})
	r.exec(t, `UPDATE buzz_election SET "createdAt" = $1 WHERE id = 'next'`, at("2032-04-01T12:00:00Z"))
	res = handover(t, r.super())
	if !slices.Equal(res.Elections, []string{"next (2031-2032)"}) || len(res.OpenSeats) != 0 {
		t.Errorf("results of %q with %v open, want the next election alone", res.Elections, res.OpenSeats)
	}
}

// A candidate on the ballot cannot be removed while the voting is open: the
// ballot would show nobody, and a win would leave the seat empty.
func TestRemovalWaitsForVotingToClose(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.user(t, "stands", ptr("Cal Candidate"), "MEMBER")
	r.user(t, "stale", ptr("Sol Stale"), "MEMBER")
	r.svc.now = func() time.Time { return at("2031-10-01T12:00:00Z") }
	// Left in voting when its school year ended: the site cannot close it.
	r.election(t, "forgotten", "2030-2031", "voting", "Historian", map[string]int{"stale": 0})
	r.election(t, "vote", "2031-2032", "voting", "President", map[string]int{"stands": 0, "member": 0})
	r.exec(t, `UPDATE buzz_election_candidate SET status = 'rejected' WHERE "userId" = 'member'`)

	const open = "Voting is open. Try again after it closes."
	rpctest.Refused(t, "Remove of a candidate", remove(t, r.super(), "stands"), connect.CodeFailedPrecondition, open)
	rpctest.Refused(t, "RemoveSelf of a candidate", removeSelf(t, r.as("stands", "MEMBER")), connect.CodeFailedPrecondition, open)
	if n := r.count(t, `SELECT count(*) FROM buzz_user WHERE email LIKE '%@removed.invalid'`) + r.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 0 {
		t.Fatalf("the refused calls wrote %d rows", n)
	}
	if err := remove(t, r.super(), "stale"); err != nil {
		t.Errorf("Remove of a candidate in last year's voting: %v", err)
	}
	// A candidacy that is not on the ballot holds nobody.
	if err := removeSelf(t, r.member()); err != nil {
		t.Fatal(err)
	}
	r.exec(t, `UPDATE buzz_election SET phase = 'closed' WHERE id = 'vote'`)
	if err := removeSelf(t, r.as("stands", "MEMBER")); err != nil {
		t.Fatal(err)
	}
}

// An officer who was demoted cannot take their name off what they did.
func TestRemoveSelfKeepsOfficerHistory(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.user(t, "was", ptr("Fran Former"), "MEMBER")
	r.exec(t, `INSERT INTO buzz_audit_log ("actorId", action, "targetType") VALUES ('was', 'export.roster', 'roster')`)

	history := func(id string) bool {
		res, err := r.as(id, "MEMBER").Profile(t.Context(), connect.NewRequest(&buzzv1.MemberServiceProfileRequest{}))
		return must(t, res, err).OfficerHistory
	}
	if !history("was") || history("member") {
		t.Error("Profile does not say who has officer history")
	}
	rpctest.Refused(t, "RemoveSelf with officer history", removeSelf(t, r.as("was", "MEMBER")), connect.CodeFailedPrecondition,
		"You have officer history. Ask a super admin to remove your account.")
	if n := r.count(t, `SELECT count(*) FROM buzz_user WHERE email LIKE '%@removed.invalid'`); n != 0 {
		t.Fatal("it was removed anyway")
	}
	if err := remove(t, r.super(), "was"); err != nil {
		t.Fatal(err)
	}
}

// A review row is scrubbed by the account it names, so a namesake's rows stay.
// An older row has only the name, and every one with that name is scrubbed.
func TestRemovalScrubsReviewsAndSearches(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.user(t, "gone", ptr("Gina Gone"), "MEMBER")
	r.user(t, "namesake", ptr("Gina Gone"), "MEMBER")
	r.exec(t, `INSERT INTO buzz_audit_log (id, "actorId", action, "targetType", "targetId", after) VALUES
		('theirs', 'officer', 'election.review_candidate', 'election', 'deleted', '{"candidate": "Gina Gone", "candidateUserId": "gone"}'),
		('namesakes', 'officer', 'election.review_candidate', 'election', 'deleted', '{"candidate": "Gina Gone", "candidateUserId": "namesake"}'),
		('old', 'officer', 'election.review_candidate', 'election', 'withdrawn', '{"candidate": "gina gone"}'),
		('search', 'officer', 'export.roster', 'roster', NULL, '{"rows": 1, "search": "Gina Gone"}')`)

	if err := remove(t, r.super(), "gone"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"theirs":    `{"candidate": "Former member", "candidateUserId": "gone"}`,
		"namesakes": `{"candidate": "Gina Gone", "candidateUserId": "namesake"}`,
		"old":       `{"candidate": "Former member"}`,
		"search":    `{"rows": 1, "search": "removed"}`,
	} {
		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log WHERE id = $1 AND after = $2::jsonb`, id, want); n != 1 {
			t.Errorf("%s was not left as %s", id, want)
		}
	}
}

// during runs statements inside the next removal, after the seats are given up
// and before the last delete, as a request that committed just then would have.
func (r rig) during(t *testing.T, statements string) {
	t.Helper()
	r.exec(t, `CREATE FUNCTION during() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN `+statements+`; RETURN NULL; END $$`)
	r.exec(t, `CREATE TRIGGER during AFTER DELETE ON buzz_session FOR EACH STATEMENT EXECUTE FUNCTION during()`)
}

func (r rig) done(t *testing.T) {
	t.Helper()
	r.exec(t, `DROP TRIGGER during ON buzz_session`)
}

// A seat taken while the removal runs is not deleted with the rest, which would
// leave the line where it is: the sweep gives it up as a cancel does.
func TestRemovalLeavesALateSeatToTheSweep(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.user(t, "gone", ptr("Gina Gone"), "MEMBER")
	r.user(t, "waiting", ptr("Wes Waiting"), "MEMBER")
	r.event(t, "full", time.Now().Add(48*time.Hour), false)
	r.exec(t, `UPDATE buzz_event SET "maxCheckIns" = 1 WHERE id = 'full'`)
	r.exec(t, `INSERT INTO buzz_event_waitlist ("eventId", "userId") VALUES ('full', 'waiting')`)
	// A place in line at an event with no cap, which no cancel reaches.
	r.event(t, "uncapped", time.Now().Add(-48*time.Hour), false)
	r.exec(t, `INSERT INTO buzz_event_waitlist ("eventId", "userId") VALUES ('uncapped', 'gone')`)
	r.during(t, `INSERT INTO buzz_event_rsvp ("eventId", "userId") VALUES ('full', 'gone')`)

	if err := remove(t, r.super(), "gone"); err != nil {
		t.Fatal(err)
	}
	r.done(t)
	if n := r.count(t, `SELECT count(*) FROM buzz_event_waitlist WHERE "userId" = 'gone'`); n != 0 {
		t.Errorf("%d places in line left at an event with no cap", n)
	}
	if err := r.svc.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, `SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = 'full' AND "userId" = 'waiting'`); n != 1 {
		t.Error("the member waiting did not get the seat")
	}
	if n := r.count(t, `SELECT count(*) FROM buzz_event_rsvp WHERE "userId" = 'gone'`); n != 0 {
		t.Error("the removed account still holds the seat")
	}
}

// An officer's action under way during a removal can log the name or address
// after the fact. One that commits before the removal ends is scrubbed by it,
// and the sweep scrubs what comes later, by account.
func TestLateAuditRowsAreScrubbed(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.user(t, "gone", ptr("Gina Gone"), "MEMBER")
	r.during(t, `INSERT INTO buzz_audit_log (id, "actorId", action, "targetType", "targetId", after)
		VALUES ('during', 'officer', 'election.review_candidate', 'election', 'e', '{"candidate": "Gina Gone", "candidateUserId": "gone"}')`)
	if err := remove(t, r.super(), "gone"); err != nil {
		t.Fatal(err)
	}
	r.done(t)
	scrubbed := func(id, after, label string) {
		t.Helper()
		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log WHERE id = $1 AND after = $2::jsonb AND coalesce("targetLabel", '') = $3`, id, after, label); n != 1 {
			t.Errorf("row %s was not left as %s with label %q", id, after, label)
		}
	}
	scrubbed("during", `{"candidate": "Former member", "candidateUserId": "gone"}`, "")

	// Each kind alone, so that each one makes the account a leftover by itself.
	for _, late := range []struct{ id, action, targetType, targetID, label, was, want, wantLabel string }{
		{"download", "resume.download", "member", "gone", "gone@gatech.edu", `{"fileName": "gina-gone.pdf"}`, `{"fileName": "removed"}`, "Former member"},
		{"checkin", "event.manual_check_in", "member", "gone", "gone@gatech.edu", `{"eventId": "full"}`, `{"eventId": "full"}`, "Former member"},
		{"review", "election.review_candidate", "election", "e", "", `{"candidate": "Gina Gone", "candidateUserId": "gone"}`, `{"candidate": "Former member", "candidateUserId": "gone"}`, ""},
	} {
		r.exec(t, `INSERT INTO buzz_audit_log (id, "actorId", action, "targetType", "targetId", "targetLabel", after)
			VALUES ($1, 'officer', $2, $3, $4, NULLIF($5, ''), $6::jsonb)`, late.id, late.action, late.targetType, late.targetID, late.label, late.was)
		if err := r.svc.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		scrubbed(late.id, late.want, late.wantLabel)
	}
	// What has been scrubbed, and the removal's own row, make no more work.
	if left, err := r.svc.q.RemovalLeftovers(t.Context()); err != nil || len(left) != 0 {
		t.Errorf("leftovers = %v %v, want none", left, err)
	}
}

// A request that was past its sign-in check can still write after the account
// has gone. The daily sweep takes that off again, and a seat goes to the line.
func TestSweepClearsWhatLandedLate(t *testing.T) {
	r := newRig(t)
	r.people(t)
	r.user(t, "gone", ptr("Gina Gone"), "MEMBER")
	r.user(t, "waiting", ptr("Wes Waiting"), "MEMBER")
	if err := remove(t, r.super(), "gone"); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Sweep(t.Context()); err != nil {
		t.Fatalf("a sweep with nothing to do: %v", err)
	}

	r.event(t, "full", time.Now().Add(48*time.Hour), false)
	r.exec(t, `UPDATE buzz_event SET "maxCheckIns" = 1 WHERE id = 'full'`)
	r.election(t, "open", "2031-2032", "nominating", "President", map[string]int{"gone": 0})
	r.election(t, "done", "2030-2031", "published", "President", map[string]int{"gone": 1})
	for _, q := range []string{
		`INSERT INTO buzz_event_rsvp ("eventId", "userId") VALUES ('full', 'gone')`,
		`INSERT INTO buzz_event_waitlist ("eventId", "userId") VALUES ('full', 'waiting')`,
		`INSERT INTO buzz_event_feedback ("eventId", "userId", rating) VALUES ('full', 'gone', 3)`,
		`INSERT INTO buzz_committee_cycle (id, "closesAt") VALUES ('fall-2031', now())`,
		`INSERT INTO buzz_committee_application ("userId", cycle, "wantsEvents", "discordHandle") VALUES ('gone', 'fall-2031', true, 'gina')`,
		`INSERT INTO buzz_mentorship_enrollment ("userId", role, year, note) VALUES ('gone', 'mentee', '2031-2032', 'call me')`,
		`INSERT INTO buzz_member_profile ("userId", "graduationYear") VALUES ('gone', 2032)`,
	} {
		r.exec(t, q)
	}

	if err := r.svc.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM buzz_event_rsvp WHERE "userId" = 'gone'`:                             0,
		`SELECT count(*) FROM buzz_event_rsvp WHERE "eventId" = 'full' AND "userId" = 'waiting'`:   1,
		`SELECT count(*) FROM buzz_committee_application`:                                          0,
		`SELECT count(*) FROM buzz_mentorship_enrollment`:                                          0,
		`SELECT count(*) FROM buzz_member_profile WHERE "userId" = 'gone'`:                         0,
		`SELECT count(*) FROM buzz_event_feedback`:                                                 0,
		`SELECT count(*) FROM buzz_election_candidate WHERE id = 'open-President-gone'`:            0,
		`SELECT count(*) FROM buzz_election_candidate WHERE "userId" = 'gone' AND statement <> ''`: 0,
		// The row stays anonymous, the others are untouched, and nothing new is logged.
		`SELECT count(*) FROM buzz_user WHERE id = 'gone' AND email LIKE '%@removed.invalid'`: 1,
		`SELECT count(*) FROM buzz_user WHERE id = 'waiting' AND name = 'Wes Waiting'`:        1,
		`SELECT count(*) FROM buzz_audit_log`:                                                 1,
	} {
		if n := r.count(t, query); n != want {
			t.Errorf("%s = %d, want %d", query, n, want)
		}
	}
}
