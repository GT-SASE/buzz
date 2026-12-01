// ports: tests/api/mentorship.test.ts (describes "mentorship.awardPoints", "mentorship.awardPoints writes" and "mentorship.awardGroupPoints writes")
// The TypeScript cases read a fake database that answers in the order the router
// asks; these run the real SQL, so they also hold what the fake could not: the
// ledger and audit rows exactly, the seat, the other semesters, atomicity, and
// two awards at once.
package mentorship

import (
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

type ledgerRow struct {
	UserID           string
	Delta            int32
	Reason, Source   string
	EventID, ActedBy *string
}

func (r rig) ledger(t *testing.T) []ledgerRow {
	t.Helper()
	rows, err := r.pool.Query(t.Context(),
		`SELECT "userId", delta, reason, source, "eventId", "actedByUserId" FROM buzz_points_ledger ORDER BY "userId", reason, delta`)
	check(t, err)
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ledgerRow])
	check(t, err)
	return out
}

type auditRow struct {
	ActorID, Action, TargetType string
	TargetID, TargetLabel       *string
	Before, After               map[string]any
}

func (r rig) audit(t *testing.T, action string) []auditRow {
	t.Helper()
	rows, err := r.pool.Query(t.Context(),
		`SELECT "actorId", action, "targetType", "targetId", "targetLabel", before, after FROM buzz_audit_log WHERE action = $1 ORDER BY at, id`, action)
	check(t, err)
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[auditRow])
	check(t, err)
	return out
}

func equalJSON(got, want map[string]any) bool { return reflect.DeepEqual(got, want) }

// total is a member's points for this school year, and seat their points in a
// semester's group.
func (r rig) total(t *testing.T, id string) int {
	t.Helper()
	return r.count(t, `SELECT points FROM buzz_mentorship_enrollment WHERE "userId" = $1 AND year = $2`, id, r.year)
}

func (r rig) seatPoints(t *testing.T, id, term string) int {
	t.Helper()
	return r.count(t, `SELECT points FROM buzz_kin_membership WHERE "userId" = $1 AND semester = $2`, id, term)
}

func awardPoints(t *testing.T, c client, userID string, points int32) (*buzzv1.MentorshipSignup, error) {
	t.Helper()
	res, err := call(t, c.AwardPoints, &buzzv1.MentorshipServiceAwardPointsRequest{UserId: userID, Points: points})
	if err != nil {
		return nil, err
	}
	return res.Signup, nil
}

func awardGroup(t *testing.T, c client, groupID string, points int32) (int32, error) {
	t.Helper()
	res, err := call(t, c.AwardGroupPoints, &buzzv1.MentorshipServiceAwardGroupPointsRequest{GroupId: groupID, Points: points})
	if err != nil {
		return 0, err
	}
	return res.Awarded, nil
}

func TestAwardPoints(t *testing.T) {
	t.Run("adds the points to the ledger and logs the total before and after", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "officer-1")
		r.member(t, "member-2", "")
		r.signedUp(t, "member-2", "mentee", "enrolled", 12)

		got, err := awardPoints(t, boss, "member-2", 5)
		check(t, err)
		if got.Points != 17 || got.UserId != "member-2" {
			t.Errorf("answered %v, want the signup with 17 points", got)
		}
		wantLedger := []ledgerRow{{UserID: "member-2", Delta: 5, Reason: "KIN points awarded by an officer", Source: "kin_award", ActedBy: str("officer-1")}}
		if got := r.ledger(t); !reflect.DeepEqual(got, wantLedger) {
			t.Errorf("ledger %+v, want %+v", got, wantLedger)
		}
		wantAudit := []auditRow{{
			ActorID: "officer-1", Action: "mentorship.award_points", TargetType: "member",
			TargetID: str("member-2"), TargetLabel: str("member-2@gatech.edu"),
			Before: map[string]any{"points": float64(12)}, After: map[string]any{"points": float64(17)},
		}}
		if got := r.audit(t, "mentorship.award_points"); !reflect.DeepEqual(got, wantAudit) {
			t.Errorf("audit %+v, want %+v", got, wantAudit)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 1 {
			t.Errorf("%d audit rows in all, want 1", n)
		}
	})

	t.Run("adds to this semester's seat too, and to no other semester's", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "officer-1")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 12)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.group(t, "old", "Old", "fall-2019", nil, true)
		r.seat(t, "ada", r.term, "g1", 4)
		r.seat(t, "ada", "fall-2019", "old", 30)

		_, err := awardPoints(t, boss, "ada", 5)
		check(t, err)
		if r.total(t, "ada") != 17 || r.seatPoints(t, "ada", r.term) != 9 || r.seatPoints(t, "ada", "fall-2019") != 30 {
			t.Errorf("total %d, seat %d, old seat %d; want 17, 9, 30", r.total(t, "ada"), r.seatPoints(t, "ada", r.term), r.seatPoints(t, "ada", "fall-2019"))
		}
	})

	t.Run("writes nothing for someone who has not signed up this school year", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "officer-1")
		r.member(t, "nobody", "")
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, points, "updatedAt") VALUES ('nobody', '2019-2020', 'mentee', 'enrolled', 9, now())`)

		for _, id := range []string{"nobody", "ghost"} {
			_, err := awardPoints(t, boss, id, 5)
			rpctest.Refused(t, id, err, connect.CodeNotFound, "Signup not found.")
		}
		if n := len(r.ledger(t)); n != 0 {
			t.Errorf("%d ledger rows, want none", n)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 0 {
			t.Errorf("%d audit rows, want none", n)
		}
		if n := r.count(t, `SELECT points FROM buzz_mentorship_enrollment WHERE "userId" = 'nobody'`); n != 9 {
			t.Errorf("last year's total moved to %d", n)
		}
	})

	t.Run("takes 1 to 50 points, and refuses the rest before counting or writing anything", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "officer-1")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)

		for _, points := range []int32{0, -1, -5, 51, 1000} {
			_, err := awardPoints(t, boss, "ada", points)
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("%d points: got %v, want invalid_argument", points, err)
			}
		}
		for _, body := range []string{`{"userId": "ada"}`, `{"userId": "ada", "points": 1.5}`, `{"userId": "", "points": 5}`, `{"points": 5}`} {
			if got := r.srv.Post(t, buzzv1connect.MentorshipServiceAwardPointsProcedure, "officer-1", "ADMIN", body); got.Status != 400 {
				t.Errorf("%s: got %d %v, want 400", body, got.Status, got.Body)
			}
		}
		if got := r.fingerprint(t); got != "0/0/0/0/0/0/1/0/1" {
			t.Errorf("a refused award left %s, want nothing counted or written", got)
		}
		for _, points := range []int32{1, 50} {
			if _, err := awardPoints(t, boss, "ada", points); err != nil {
				t.Errorf("%d points: %v", points, err)
			}
		}
		if r.total(t, "ada") != 51 {
			t.Errorf("total %d, want 51", r.total(t, "ada"))
		}
		for _, row := range r.ledger(t) {
			if row.Delta <= 0 {
				t.Errorf("a ledger row of %d", row.Delta)
			}
		}
	})

	t.Run("is not idempotent: sending an award twice awards it twice, as the TypeScript does", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "officer-1")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)
		for range 2 {
			_, err := awardPoints(t, boss, "ada", 5)
			check(t, err)
		}
		if r.total(t, "ada") != 10 || len(r.ledger(t)) != 2 || len(r.audit(t, "mentorship.award_points")) != 2 {
			t.Errorf("total %d, %d ledger rows, %d audit rows; want 10, 2, 2", r.total(t, "ada"), len(r.ledger(t)), len(r.audit(t, "mentorship.award_points")))
		}
	})

	t.Run("writes the total, the seat, the ledger row and the audit row together, or none of them", func(t *testing.T) {
		r := newRig(t)
		// An officer who is no user: the ledger names them, and its foreign key
		// refuses the row after the totals were already moved.
		ghost := r.as("ghost-officer", "ADMIN")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 12)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 4)

		_, err := awardPoints(t, ghost, "ada", 5)
		if connect.CodeOf(err) != connect.CodeInternal {
			t.Fatalf("got %v, want an internal error from the ledger's foreign key", err)
		}
		if r.total(t, "ada") != 12 || r.seatPoints(t, "ada", r.term) != 4 {
			t.Errorf("total %d, seat %d; want 12 and 4, the rollback", r.total(t, "ada"), r.seatPoints(t, "ada", r.term))
		}
		if n := len(r.ledger(t)) + r.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 0 {
			t.Errorf("%d ledger and audit rows were left", n)
		}
	})

	t.Run("adds every award when officers award at once, each reading the total the one before left", func(t *testing.T) {
		r := newRig(t)
		bosses := []client{r.officer(t, "officer-a"), r.officer(t, "officer-b")}
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 0)

		const n, each = 20, 3
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = awardPoints(t, bosses[i%2], "ada", each)
			}()
		}
		wg.Wait()
		for _, err := range errs {
			check(t, err)
		}
		if r.total(t, "ada") != n*each || r.seatPoints(t, "ada", r.term) != n*each {
			t.Errorf("total %d, seat %d, want %d each: an award was lost", r.total(t, "ada"), r.seatPoints(t, "ada", r.term), n*each)
		}
		if got := r.ledger(t); len(got) != n {
			t.Errorf("%d ledger rows, want %d", len(got), n)
		}
		// The rows are one chain: each award saw the total the one before left.
		var befores []int
		for _, row := range r.audit(t, "mentorship.award_points") {
			before, after := row.Before["points"].(float64), row.After["points"].(float64)
			if after-before != each {
				t.Errorf("an audit row moved %v to %v", before, after)
			}
			befores = append(befores, int(before))
		}
		slices.Sort(befores)
		for i, before := range befores {
			if before != i*each {
				t.Fatalf("totals before each award: %v, want 0, 3, 6, ...", befores)
			}
		}
	})
}

func TestAwardGroupPoints(t *testing.T) {
	hive := func(t *testing.T) rig {
		r := newRig(t)
		r.officer(t, "officer-1")
		r.member(t, "member-1", "One")
		r.member(t, "member-2", "Two")
		r.group(t, "group-1", "Hive", r.term, nil, true)
		r.signedUp(t, "member-1", "mentor", "enrolled", 0)
		r.signedUp(t, "member-2", "mentee", "enrolled", 4)
		r.seat(t, "member-1", r.term, "group-1", 0)
		r.seat(t, "member-2", r.term, "group-1", 4)
		return r
	}
	boss := func(r rig) client { return r.as("officer-1", "ADMIN") }

	t.Run("gives every member of the group a ledger row and logs one entry for the group", func(t *testing.T) {
		r := hive(t)
		got, err := awardGroup(t, boss(r), "group-1", 3)
		check(t, err)
		if got != 2 {
			t.Errorf("awarded %d, want 2", got)
		}
		var want []ledgerRow
		for _, id := range []string{"member-1", "member-2"} {
			want = append(want, ledgerRow{UserID: id, Delta: 3, Reason: "KIN group points: Hive", Source: "kin_group_award", ActedBy: str("officer-1")})
		}
		if got := r.ledger(t); !reflect.DeepEqual(got, want) {
			t.Errorf("ledger %+v, want %+v", got, want)
		}
		wantAudit := []auditRow{{
			ActorID: "officer-1", Action: "mentorship.award_group_points", TargetType: "kin_group",
			TargetID: str("group-1"), TargetLabel: str("Hive"),
			After: map[string]any{"points": float64(3), "members": float64(2)},
		}}
		if got := r.audit(t, "mentorship.award_group_points"); !reflect.DeepEqual(got, wantAudit) {
			t.Errorf("audit %+v, want %+v", got, wantAudit)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 1 {
			t.Errorf("%d audit rows in all, want 1 for the group", n)
		}
		if r.total(t, "member-1") != 3 || r.total(t, "member-2") != 7 || r.seatPoints(t, "member-1", r.term) != 3 || r.seatPoints(t, "member-2", r.term) != 7 {
			t.Errorf("totals %d, %d and seats %d, %d; want 3, 7, 3, 7", r.total(t, "member-1"), r.total(t, "member-2"), r.seatPoints(t, "member-1", r.term), r.seatPoints(t, "member-2", r.term))
		}
	})

	t.Run("counts only the members whose yearly total moved when a seat has no signup for the year", func(t *testing.T) {
		r := hive(t)
		r.exec(t, `DELETE FROM buzz_mentorship_enrollment WHERE "userId" = 'member-2'`)

		got, err := awardGroup(t, boss(r), "group-1", 3)
		check(t, err)
		if got != 2 {
			t.Errorf("awarded %d, want 2: the answer counts seats", got)
		}
		ledger := r.ledger(t)
		if len(ledger) != 1 || ledger[0].UserID != "member-1" {
			t.Errorf("ledger %+v, want one row for member-1", ledger)
		}
		audit := r.audit(t, "mentorship.award_group_points")
		if len(audit) != 1 || !equalJSON(audit[0].After, map[string]any{"points": float64(3), "members": float64(1)}) {
			t.Errorf("audit %+v, want one entry of 3 points for 1 member", audit)
		}
		// The seat is paid all the same, as in the TypeScript.
		if r.seatPoints(t, "member-2", r.term) != 7 {
			t.Errorf("member-2's seat has %d, want 7", r.seatPoints(t, "member-2", r.term))
		}
	})

	t.Run("writes nothing for an empty group", func(t *testing.T) {
		r := hive(t)
		r.group(t, "empty", "Empty", r.term, nil, true)
		before := r.fingerprint(t)
		_, err := awardGroup(t, boss(r), "empty", 3)
		rpctest.Refused(t, "awardGroupPoints", err, connect.CodeInvalidArgument, "Nobody is in that group yet.")
		if len(r.ledger(t)) != 0 || r.count(t, `SELECT count(*) FROM buzz_audit_log`) != 0 {
			t.Error("an empty group left a ledger or audit row")
		}
		// Only the limiter counted, as for any call that got past zod.
		if after := r.fingerprint(t); after != "1"+before[1:] {
			t.Errorf("got %s, want the same as %s with one rate-limit row", after, before)
		}
	})

	t.Run("refuses a group that is not there", func(t *testing.T) {
		r := hive(t)
		_, err := awardGroup(t, boss(r), "nope", 3)
		rpctest.Refused(t, "awardGroupPoints", err, connect.CodeNotFound, "Kin group not found.")
		if len(r.ledger(t)) != 0 || r.total(t, "member-1") != 0 {
			t.Error("a missing group paid someone")
		}
	})

	t.Run("pays the group's seats and the group's school year, and nobody else", func(t *testing.T) {
		r := hive(t)
		r.member(t, "outsider", "Out")
		r.signedUp(t, "outsider", "mentee", "enrolled", 1)
		r.group(t, "other", "Comb", r.term, nil, true)
		r.seat(t, "outsider", r.term, "other", 1)
		// A group of a past semester pays that school year's signups, not this year's.
		r.group(t, "old", "Old", "fall-2019", nil, true)
		r.seat(t, "member-1", "fall-2019", "old", 0)
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, points, "updatedAt") VALUES ('member-1', '2019-2020', 'mentor', 'enrolled', 20, now())`)

		_, err := awardGroup(t, boss(r), "old", 6)
		check(t, err)
		if n := r.count(t, `SELECT points FROM buzz_mentorship_enrollment WHERE "userId" = 'member-1' AND year = '2019-2020'`); n != 26 {
			t.Errorf("2019-2020 total %d, want 26", n)
		}
		if r.total(t, "member-1") != 0 || r.seatPoints(t, "member-1", r.term) != 0 || r.seatPoints(t, "member-1", "fall-2019") != 6 {
			t.Errorf("this year's total %d, this semester's seat %d; want 0 and 0", r.total(t, "member-1"), r.seatPoints(t, "member-1", r.term))
		}

		_, err = awardGroup(t, boss(r), "group-1", 3)
		check(t, err)
		if r.total(t, "outsider") != 1 || r.seatPoints(t, "outsider", r.term) != 1 {
			t.Errorf("a member of another group was paid: total %d, seat %d", r.total(t, "outsider"), r.seatPoints(t, "outsider", r.term))
		}
		for _, row := range r.ledger(t) {
			if row.UserID == "outsider" {
				t.Errorf("the ledger names a member outside the group: %+v", row)
			}
		}
	})

	t.Run("takes 1 to 50 points, and refuses the rest before counting anything", func(t *testing.T) {
		r := hive(t)
		for _, points := range []int32{0, -3, 51} {
			_, err := awardGroup(t, boss(r), "group-1", points)
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("%d points: got %v, want invalid_argument", points, err)
			}
		}
		_, err := call(t, boss(r).AwardGroupPoints, &buzzv1.MentorshipServiceAwardGroupPointsRequest{Points: 5})
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("no group: got %v, want invalid_argument", err)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
			t.Errorf("a refused call counted %d hits", n)
		}
		for _, points := range []int32{1, 50} {
			if _, err := awardGroup(t, boss(r), "group-1", points); err != nil {
				t.Errorf("%d points: %v", points, err)
			}
		}
	})

	t.Run("writes the totals, the seats and the rows together, or none of them", func(t *testing.T) {
		r := hive(t)
		ghost := r.as("ghost-officer", "ADMIN")
		_, err := awardGroup(t, ghost, "group-1", 3)
		if connect.CodeOf(err) != connect.CodeInternal {
			t.Fatalf("got %v, want an internal error from the ledger's foreign key", err)
		}
		if r.total(t, "member-1") != 0 || r.total(t, "member-2") != 4 || r.seatPoints(t, "member-1", r.term) != 0 || r.seatPoints(t, "member-2", r.term) != 4 {
			t.Error("a failed award left points moved")
		}
		if len(r.ledger(t)) != 0 || r.count(t, `SELECT count(*) FROM buzz_audit_log`) != 0 {
			t.Error("a failed award left a ledger or audit row")
		}
	})

	t.Run("adds every award when officers award at once, once to each member", func(t *testing.T) {
		r := hive(t)
		other := r.officer(t, "officer-2")
		bosses := []client{boss(r), other}
		const n, each = 10, 2
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = awardGroup(t, bosses[i%2], "group-1", each)
			}()
		}
		wg.Wait()
		for _, err := range errs {
			check(t, err)
		}
		if r.total(t, "member-1") != n*each || r.total(t, "member-2") != 4+n*each || r.seatPoints(t, "member-1", r.term) != n*each || r.seatPoints(t, "member-2", r.term) != 4+n*each {
			t.Errorf("totals %d, %d and seats %d, %d; an award was lost or doubled", r.total(t, "member-1"), r.total(t, "member-2"), r.seatPoints(t, "member-1", r.term), r.seatPoints(t, "member-2", r.term))
		}
		if got := len(r.ledger(t)); got != 2*n {
			t.Errorf("%d ledger rows, want %d (one for each member for each award)", got, 2*n)
		}
		if got := len(r.audit(t, "mentorship.award_group_points")); got != n {
			t.Errorf("%d audit rows, want %d", got, n)
		}
	})
}

func TestAwardRateLimit(t *testing.T) {
	t.Run("awardPoints and awardGroupPoints share one limit of 30 a minute per officer, under the TypeScript key, and a call that finds nobody still counts", func(t *testing.T) {
		r := newRig(t)
		rpctest.FreshMinute(t)
		boss := r.officer(t, "officer-1")
		bea := r.officer(t, "officer-2")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)

		_, err := awardPoints(t, boss, "nobody", 5)
		rpctest.Refused(t, "awardPoints", err, connect.CodeNotFound, "Signup not found.")
		_, err = awardGroup(t, boss, "nope", 5)
		rpctest.Refused(t, "awardGroupPoints", err, connect.CodeNotFound, "Kin group not found.")
		if n := r.count(t, `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = 'mentorship-award:officer-1'`); n != 2 {
			t.Fatalf("counted %d hits under mentorship-award:officer-1, want 2", n)
		}
		// The limit is 30 a minute: put the window at it instead of spending 28 calls.
		r.exec(t, `UPDATE buzz_rate_limit SET count = 30 WHERE key = 'mentorship-award:officer-1'`)
		_, err = awardPoints(t, boss, "ada", 5)
		rpctest.Refused(t, "awardPoints", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		_, err = awardGroup(t, boss, "nope", 5)
		rpctest.Refused(t, "awardGroupPoints", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		if r.total(t, "ada") != 0 || len(r.ledger(t)) != 0 {
			t.Error("a refused award was paid")
		}

		// Another officer, the reads and the calls the limiter never covered are not held back.
		if _, err := awardPoints(t, bea, "ada", 5); err != nil {
			t.Errorf("another officer: %v", err)
		}
		if _, err := setStatus(t, boss, "ada", interested); err != nil {
			t.Errorf("setStatus: %v", err)
		}
		roster(t, boss, nil)
		semesters(t, boss)
		// The 30 are windows of a minute and keyed to the officer: a member's own limit is another key.
		if n := r.count(t, `SELECT count(*) FROM buzz_rate_limit WHERE key = 'mentorship-enroll:officer-1'`); n != 0 {
			t.Error("an award counted against the member limit")
		}
	})

	t.Run("counts under the key the TypeScript router counts under", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "officer-1")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)
		for range 3 {
			_, err := awardPoints(t, boss, "ada", 1)
			check(t, err)
		}
		var keys []string
		rows, err := r.pool.Query(t.Context(), `SELECT key || '=' || count FROM buzz_rate_limit`)
		check(t, err)
		keys, err = pgx.CollectRows(rows, pgx.RowTo[string])
		check(t, err)
		if want := []string{"mentorship-award:officer-1=" + strconv.Itoa(3)}; !slices.Equal(keys, want) {
			t.Errorf("rate-limit rows %v, want %v", keys, want)
		}
	})
}
