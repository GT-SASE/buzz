// ports: tests/api/mentorship.test.ts (describe "mentorship.expressInterest")
// ports: tests/integration/mentorship-interest.integration.test.ts
// ports: tests/integration/kin-groups.integration.test.ts, the member's side:
// the flow in "runs signup, join, capacity, standings, group award, and leave"
// and the member's calls in "lets an officer seat someone in an invite-only
// group", "keeps groups per semester and points per school year" and "starts a
// new school year from scratch". The officer's calls in those cases
// (createGroup, assignGroup, awardGroupPoints, semesters, list) and the cases
// "rejects a duplicate group name", "returns deleted group members to signed
// up" and "deleteGroup across semesters" are the officer service's: here the
// groups, seats and points they leave are written with SQL.
package mentorship

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

const (
	mentor = buzzv1.MentorshipRole_MENTORSHIP_ROLE_MENTOR
	mentee = buzzv1.MentorshipRole_MENTORSHIP_ROLE_MENTEE
)

type client = buzzv1connect.MentorshipServiceClient

type rig struct {
	pool       *pgxpool.Pool
	srv        *rpctest.Server
	year, term string // this school year and semester
}

func newRig(t *testing.T) rig {
	t.Helper()
	pool, _ := testdb.New(t)
	srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewMentorshipServiceHandler(New(pool), opts...)
	})
	year, term := when(time.Now())
	return rig{pool, srv, year, term}
}

func (r rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (r rig) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// client is a client for the member id, who exists.
func (r rig) client(id string) client {
	return buzzv1connect.NewMentorshipServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id, "MEMBER"))
}

// member creates the member id, named name (none when ""), and returns a client
// for them.
func (r rig) member(t *testing.T, id, name string) client {
	t.Helper()
	rpctest.User(t, r.pool, id, "MEMBER")
	if name != "" {
		r.exec(t, `UPDATE buzz_user SET name = $2 WHERE id = $1`, id, name)
	}
	return r.client(id)
}

// signedUp writes a signup for this school year, as another backend or an
// officer would have left it.
func (r rig) signedUp(t *testing.T, id, role, status string, points int) {
	t.Helper()
	var enrolledAt *time.Time
	if status == "enrolled" {
		now := time.Now()
		enrolledAt = &now
	}
	r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, points, "enrolledAt", "updatedAt")
		VALUES ($1, $2, $3, $4, $5, $6, now())`, id, r.year, role, status, points, enrolledAt)
}

// group writes a group of term. A nil capacity has no limit.
func (r rig) group(t *testing.T, id, name, term string, capacity *int32, open bool) {
	t.Helper()
	r.exec(t, `INSERT INTO buzz_kin_group (id, year, semester, name, capacity, "isOpen", "updatedAt")
		VALUES ($1, $2, $3, $4, $5, $6, now())`, id, terms.SchoolYearOfSemester(term), term, name, capacity, open)
}

// seat writes a seat of term.
func (r rig) seat(t *testing.T, userID, term, groupID string, points int) {
	t.Helper()
	r.exec(t, `INSERT INTO buzz_kin_membership ("userId", semester, "groupId", points) VALUES ($1, $2, $3, $4)`,
		userID, term, groupID, points)
}

type signupRow struct {
	Year, Role, Status string
	Note               *string
	Points             int
	EnrolledAt         *time.Time
	UpdatedAt          *time.Time
}

// row is the member's signup for the year, or ok false.
func (r rig) row(t *testing.T, id, year string) (row signupRow, ok bool) {
	t.Helper()
	rows, err := r.pool.Query(t.Context(),
		`SELECT year, role, status, note, points, "enrolledAt", "updatedAt" FROM buzz_mentorship_enrollment WHERE "userId" = $1 AND year = $2`, id, year)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		return row, false
	}
	if err := rows.Scan(&row.Year, &row.Role, &row.Status, &row.Note, &row.Points, &row.EnrolledAt, &row.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	return row, true
}

func (r rig) must(t *testing.T, id string) signupRow {
	t.Helper()
	row, ok := r.row(t, id, r.year)
	if !ok {
		t.Fatalf("%s has no signup for %s", id, r.year)
	}
	return row
}

// seated is the group id the member sits in this semester, or "".
func (r rig) seated(t *testing.T, id string) string {
	t.Helper()
	var group string
	err := r.pool.QueryRow(t.Context(),
		`SELECT coalesce((SELECT "groupId" FROM buzz_kin_membership WHERE "userId" = $1 AND semester = $2), '')`, id, r.term).Scan(&group)
	if err != nil {
		t.Fatal(err)
	}
	return group
}

func i32(n int32) *int32 { return &n }

func express(t *testing.T, c client, role buzzv1.MentorshipRole, note *string) (*buzzv1.MentorshipSignup, error) {
	res, err := c.ExpressInterest(t.Context(), connect.NewRequest(&buzzv1.MentorshipServiceExpressInterestRequest{Role: role, Note: note}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Signup, nil
}

func join(t *testing.T, c client, groupID string) (*buzzv1.MentorshipSignup, error) {
	res, err := c.JoinGroup(t.Context(), connect.NewRequest(&buzzv1.MentorshipServiceJoinGroupRequest{GroupId: groupID}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Signup, nil
}

func leave(t *testing.T, c client) (*buzzv1.MentorshipSignup, error) {
	res, err := c.LeaveGroup(t.Context(), connect.NewRequest(&buzzv1.MentorshipServiceLeaveGroupRequest{}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Signup, nil
}

func withdraw(t *testing.T, c client) (*buzzv1.MentorshipSignup, error) {
	res, err := c.Withdraw(t.Context(), connect.NewRequest(&buzzv1.MentorshipServiceWithdrawRequest{}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Signup, nil
}

func mine(t *testing.T, c client) *buzzv1.MentorshipSeat {
	t.Helper()
	res, err := c.Mine(t.Context(), connect.NewRequest(&buzzv1.MentorshipServiceMineRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Signup
}

func groups(t *testing.T, c client, semester *string) []*buzzv1.KinGroupSummary {
	t.Helper()
	res, err := c.Groups(t.Context(), connect.NewRequest(&buzzv1.MentorshipServiceGroupsRequest{Semester: semester}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Groups
}

func myGroup(t *testing.T, c client) *buzzv1.KinGroup {
	t.Helper()
	res, err := c.MyGroup(t.Context(), connect.NewRequest(&buzzv1.MentorshipServiceMyGroupRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Group
}

func TestMentorshipMine(t *testing.T) {
	t.Run("is nothing for a member who has not signed up, whoever else has", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.member(t, "bea", "Bea")
		r.signedUp(t, "bea", "mentee", "interested", 3)

		if got := mine(t, ada); got != nil {
			t.Errorf("got %v, want nothing", got)
		}
	})

	t.Run("is this school year's signup, with the group of this semester when there is one", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentor", "interested", 4)

		got := mine(t, ada)
		if got.UserId != "ada" || got.Year != r.year || got.Role != mentor || got.Status != buzzv1.MentorshipStatus_MENTORSHIP_STATUS_INTERESTED ||
			got.Points != 4 || got.Note != nil || got.GroupId != nil || got.EnrolledAt != nil || got.CreatedAt == nil || got.UpdatedAt == nil {
			t.Errorf("signed up, no group: got %v", got)
		}

		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 0)
		if got := mine(t, ada); got.GroupId == nil || *got.GroupId != "g1" {
			t.Errorf("seated: got %v, want group g1", got)
		}
	})

	t.Run("starts a new school year from scratch, and does not carry last semester's group over", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, points)
			VALUES ('ada', '2019-2020', 'mentor', 'enrolled', 40)`)
		if got := mine(t, ada); got != nil {
			t.Errorf("last year's signup: got %v, want nothing", got)
		}

		r.signedUp(t, "ada", "mentor", "interested", 0)
		other := "fall-2019"
		r.group(t, "old", "Old hive", other, nil, true)
		r.seat(t, "ada", other, "old", 0)
		got := mine(t, ada)
		if got.Year != r.year || got.Points != 0 || got.GroupId != nil {
			t.Errorf("got %v, want this year's signup with no group", got)
		}
	})
}

func TestMentorshipExpressInterest(t *testing.T) {
	t.Run("writes an interested mentee for a first-time signup", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")

		got, err := express(t, ada, mentee, proto.String("CS, first year"))
		if err != nil {
			t.Fatal(err)
		}
		if got.UserId != "ada" || got.Year != r.year || got.Role != mentee || got.Status != buzzv1.MentorshipStatus_MENTORSHIP_STATUS_INTERESTED ||
			got.GetNote() != "CS, first year" || got.Points != 0 || got.EnrolledAt != nil || got.CreatedAt == nil || got.UpdatedAt == nil {
			t.Errorf("got %v", got)
		}
		row := r.must(t, "ada")
		// Drizzle's $onUpdate stamps updatedAt on the insert too.
		if row.Role != "mentee" || row.Status != "interested" || row.UpdatedAt == nil {
			t.Errorf("row %+v: want a mentee, interested, with updatedAt set", row)
		}
	})

	t.Run("refuses to change role while in a group this semester", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 0)

		_, err := express(t, ada, mentor, nil)
		rpctest.Refused(t, "expressInterest", err, connect.CodeInvalidArgument, "You are in a kin group this semester. Leave it first.")
		if row := r.must(t, "ada"); row.Role != "mentee" {
			t.Errorf("role became %s", row.Role)
		}
	})

	t.Run("answers a double click with the same signup, not a server error", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")

		var wg sync.WaitGroup
		errs := make([]error, 6)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = express(t, ada, mentee, proto.String("first year"))
			}()
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Errorf("a click was refused: %v", err)
			}
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_mentorship_enrollment WHERE "userId" = 'ada'`); n != 1 {
			t.Fatalf("%d rows, want 1", n)
		}
		row := r.must(t, "ada")
		if row.Role != "mentee" || row.Status != "interested" || row.Note == nil || *row.Note != "first year" {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("lets a signup change role and keeps an enrolled member enrolled", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		if _, err := express(t, ada, mentee, nil); err != nil {
			t.Fatal(err)
		}
		r.exec(t, `UPDATE buzz_mentorship_enrollment SET status = 'enrolled', "enrolledAt" = now() WHERE "userId" = 'ada'`)

		got, err := express(t, ada, mentor, proto.String("switching"))
		if err != nil {
			t.Fatal(err)
		}
		if got.Role != mentor || got.Status != buzzv1.MentorshipStatus_MENTORSHIP_STATUS_ENROLLED || got.GetNote() != "switching" || got.EnrolledAt == nil {
			t.Errorf("got %v, want a mentor, still enrolled, noted", got)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_mentorship_enrollment WHERE "userId" = 'ada'`); n != 1 {
			t.Errorf("%d rows, want 1", n)
		}
	})

	t.Run("brings a withdrawn signup back to interested", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "withdrawn", 6)

		got, err := express(t, ada, mentee, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != buzzv1.MentorshipStatus_MENTORSHIP_STATUS_INTERESTED || got.Points != 6 {
			t.Errorf("got %v, want interested with the points kept", got)
		}
	})

	t.Run("stores a call with no note as no note, and trims one that has", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		for _, c := range []struct {
			note *string
			want *string
		}{
			{proto.String("  CS major \n"), proto.String("CS major")},
			{proto.String(" \t "), proto.String("")},
			{nil, nil},
		} {
			if _, err := express(t, ada, mentee, c.note); err != nil {
				t.Fatal(err)
			}
			got := r.must(t, "ada").Note
			if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
				t.Errorf("note %v stored as %v, want %v", c.note, got, c.want)
			}
		}
	})

	t.Run("limits a note to 400 code points once trimmed, and counts nothing for a refused one", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		for _, c := range []struct {
			name string
			note string
			ok   bool
		}{
			{"400 characters", strings.Repeat("x", 400), true},
			{"400 characters between spaces", "   " + strings.Repeat("x", 400) + "\n", true},
			{"401 characters", strings.Repeat("x", 401), false},
			// An emoji is one code point, as zod counts, and two UTF-16 units.
			{"400 emoji", strings.Repeat("😀", 400), true},
			{"401 emoji", strings.Repeat("😀", 401), false},
		} {
			before := r.count(t, `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit`)
			_, err := express(t, ada, mentee, proto.String(c.note))
			if c.ok != (err == nil) {
				t.Errorf("%s: got %v, want ok %v", c.name, err, c.ok)
			}
			counted := r.count(t, `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit`) - before
			if want := map[bool]int{true: 1, false: 0}[c.ok]; counted != want {
				t.Errorf("%s: counted %d hits, want %d (zod refuses before the limiter)", c.name, counted, want)
			}
		}
	})

	t.Run("names the note as the field a note over the limit breaks", func(t *testing.T) {
		r := newRig(t)
		r.member(t, "ada", "Ada")
		body := `{"role": "MENTORSHIP_ROLE_MENTEE", "note": "` + strings.Repeat("x", 401) + `"}`
		got := r.srv.Post(t, buzzv1connect.MentorshipServiceExpressInterestProcedure, "ada", "MEMBER", body)
		if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
			t.Fatalf("got %d %v", got.Status, got.Body)
		}
		if !strings.Contains(fmt.Sprint(got.Body["details"]), "note") {
			t.Errorf("the violation does not name the note: %v", got.Body)
		}
	})

	t.Run("refuses a role that is neither mentor nor mentee", func(t *testing.T) {
		r := newRig(t)
		r.member(t, "ada", "Ada")
		for _, body := range []string{`{}`, `{"role": "MENTORSHIP_ROLE_UNSPECIFIED"}`, `{"role": 7}`} {
			got := r.srv.Post(t, buzzv1connect.MentorshipServiceExpressInterestProcedure, "ada", "MEMBER", body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", body, got.Status, got.Body)
			}
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_mentorship_enrollment`); n != 0 {
			t.Errorf("a refused call left %d rows", n)
		}
	})
}

func TestMentorshipWithdraw(t *testing.T) {
	t.Run("marks the signup withdrawn and clears when it was enrolled", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 5)

		got, err := withdraw(t, ada)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != buzzv1.MentorshipStatus_MENTORSHIP_STATUS_WITHDRAWN || got.EnrolledAt != nil || got.Points != 5 {
			t.Errorf("got %v, want withdrawn, not enrolled, points kept", got)
		}
		if row := r.must(t, "ada"); row.Status != "withdrawn" || row.EnrolledAt != nil || row.UpdatedAt == nil {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("refuses someone with no signup this school year", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status) VALUES ('ada', '2019-2020', 'mentor', 'enrolled')`)

		_, err := withdraw(t, ada)
		rpctest.Refused(t, "withdraw", err, connect.CodeNotFound, "Signup not found.")
		if row, _ := r.row(t, "ada", "2019-2020"); row.Status != "enrolled" {
			t.Errorf("last year's row became %s", row.Status)
		}
	})

	t.Run("refuses a member in a group this semester", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 0)

		_, err := withdraw(t, ada)
		rpctest.Refused(t, "withdraw", err, connect.CodeInvalidArgument, "You are in a kin group this semester. Leave it first.")
		if row := r.must(t, "ada"); row.Status != "enrolled" {
			t.Errorf("status became %s", row.Status)
		}
	})
}

func TestMentorshipGroups(t *testing.T) {
	t.Run("lists this semester's groups by name with headcount, points and mentor names", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.member(t, "mia", "Mia")
		r.member(t, "max", "Max")
		r.member(t, "ned", "Ned")
		r.group(t, "g-b", "Beehive", r.term, i32(5), false)
		r.group(t, "g-a", "Apiary", r.term, nil, true)
		r.exec(t, `UPDATE buzz_kin_group SET description = 'Fridays' WHERE id = 'g-a'`)
		for _, s := range []struct{ id, role string }{{"mia", "mentor"}, {"max", "mentor"}, {"ned", "mentee"}} {
			r.signedUp(t, s.id, s.role, "enrolled", 0)
		}
		r.seat(t, "mia", r.term, "g-a", 3)
		r.seat(t, "ned", r.term, "g-a", 4)
		r.seat(t, "max", r.term, "g-b", 0)

		got := groups(t, ada, nil)
		if len(got) != 2 {
			t.Fatalf("got %d groups, want 2: %v", len(got), got)
		}
		a, b := got[0], got[1]
		if a.Id != "g-a" || a.Name != "Apiary" || a.Semester != r.term || a.GetDescription() != "Fridays" || a.Capacity != nil || !a.IsOpen ||
			a.MemberCount != 2 || a.Points != 7 || strings.Join(a.Mentors, ",") != "Mia" {
			t.Errorf("Apiary: got %v", a)
		}
		if b.Id != "g-b" || b.Description != nil || b.Capacity == nil || *b.Capacity != 5 || b.IsOpen ||
			b.MemberCount != 1 || b.Points != 0 || strings.Join(b.Mentors, ",") != "Max" {
			t.Errorf("Beehive: got %v", b)
		}
	})

	t.Run("names a mentor with no name Mentor, and never names a mentee", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.member(t, "mia", "")
		r.member(t, "ned", "Ned Mentee")
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.signedUp(t, "mia", "mentor", "enrolled", 0)
		r.signedUp(t, "ned", "mentee", "enrolled", 0)
		r.seat(t, "mia", r.term, "g1", 0)
		r.seat(t, "ned", r.term, "g1", 0)

		got := groups(t, ada, nil)
		if len(got) != 1 || strings.Join(got[0].Mentors, ",") != "Mentor" {
			t.Fatalf("got %v, want one group with the mentor Mentor", got)
		}
		if strings.Contains(got[0].String(), "Ned") || strings.Contains(got[0].String(), "ned@") {
			t.Errorf("a mentee is named: %v", got[0])
		}
	})

	t.Run("leaves a seat with no signup for the year out of the count", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.member(t, "ned", "Ned")
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ned", r.term, "g1", 9)

		got := groups(t, ada, nil)
		if len(got) != 1 || got[0].MemberCount != 0 || got[0].Points != 0 || len(got[0].Mentors) != 0 {
			t.Errorf("got %v, want an empty group", got)
		}
	})

	t.Run("keeps groups per semester", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		other := "fall-2019"
		if r.term == other {
			other = "spring-2020"
		}
		r.group(t, "now", "This term", r.term, nil, true)
		r.group(t, "then", "Other term", other, nil, true)

		current := groups(t, ada, nil)
		if len(current) != 1 || current[0].Id != "now" {
			t.Errorf("this semester: got %v", current)
		}
		past := groups(t, ada, &other)
		if len(past) != 1 || past[0].Id != "then" || past[0].Semester != other {
			t.Errorf("%s: got %v", other, past)
		}
		none := "fall-2001"
		if got := groups(t, ada, &none); len(got) != 0 {
			t.Errorf("a semester with no groups: got %v", got)
		}
	})

	t.Run("counts a past semester's points against the school year it falls in", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.member(t, "mia", "Mia")
		other := "spring-2020"
		r.group(t, "then", "Other term", other, nil, true)
		// Signed up in 2019-2020, the year spring 2020 belongs to, and not in this one.
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status) VALUES ('mia', '2019-2020', 'mentor', 'enrolled')`)
		r.seat(t, "mia", other, "then", 2)

		got := groups(t, ada, &other)
		if len(got) != 1 || got[0].MemberCount != 1 || got[0].Points != 2 || strings.Join(got[0].Mentors, ",") != "Mia" {
			t.Errorf("got %v", got)
		}
	})

	t.Run("refuses a semester that is not fall or spring and four digits", func(t *testing.T) {
		r := newRig(t)
		r.member(t, "ada", "Ada")
		for _, semester := range []string{"", "winter-2026", "fall-26", "fall-20266", "Fall-2026", "fall-2026\\n", " fall-2026"} {
			got := r.srv.Post(t, buzzv1connect.MentorshipServiceGroupsProcedure, "ada", "MEMBER", `{"semester": "`+semester+`"}`)
			if got.Status != http.StatusBadRequest {
				t.Errorf("%q: got %d %v, want 400", semester, got.Status, got.Body)
			}
		}
		for _, body := range []string{`{}`, `{"semester": "spring-2027"}`} {
			if got := r.srv.Post(t, buzzv1connect.MentorshipServiceGroupsProcedure, "ada", "MEMBER", body); got.Status != http.StatusOK {
				t.Errorf("%s: got %d %v, want 200", body, got.Status, got.Body)
			}
		}
	})
}

func TestMentorshipMyGroup(t *testing.T) {
	t.Run("is nothing for a member in no group", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 0)
		r.group(t, "g1", "Hive", r.term, nil, true)

		if got := myGroup(t, ada); got != nil {
			t.Errorf("got %v, want nothing", got)
		}
	})

	t.Run("lists everyone in the group, mentors first and then by name, with their emails", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.member(t, "zed", "Zed")
		r.member(t, "mia", "Mia")
		r.member(t, "kai", "")
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.exec(t, `UPDATE buzz_kin_group SET description = 'Fridays' WHERE id = 'g1'`)
		for _, s := range []struct{ id, role string }{{"ada", "mentee"}, {"zed", "mentor"}, {"mia", "mentor"}, {"kai", "mentee"}} {
			r.signedUp(t, s.id, s.role, "enrolled", 1)
			r.seat(t, s.id, r.term, "g1", 2)
		}

		got := myGroup(t, ada)
		if got == nil || got.Id != "g1" || got.Name != "Hive" || got.GetDescription() != "Fridays" {
			t.Fatalf("got %v", got)
		}
		var order []string
		for _, m := range got.Members {
			order = append(order, m.UserId)
			if m.Email != m.UserId+"@gatech.edu" || m.Points != 2 {
				t.Errorf("member %v: want the email and 2 points", m)
			}
		}
		// Mentors (mentor sorts after mentee, and the order is descending), then
		// by name, with an unnamed member last.
		if want := "mia,zed,ada,kai"; strings.Join(order, ",") != want {
			t.Errorf("order %v, want %s", order, want)
		}
		if m := got.Members[3]; m.Name != nil || m.Role != mentee {
			t.Errorf("an unnamed member: got %v", m)
		}
	})

	t.Run("leaves out a seat with no signup that year", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.member(t, "ned", "Ned")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 0)
		r.seat(t, "ned", r.term, "g1", 0)

		got := myGroup(t, ada)
		if got == nil || len(got.Members) != 1 || got.Members[0].UserId != "ada" {
			t.Errorf("got %v, want only ada", got)
		}
	})

	t.Run("is the caller's group of this semester, not last semester's", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)
		other := "fall-2019"
		r.group(t, "old", "Old hive", other, nil, true)
		r.seat(t, "ada", other, "old", 0)

		if got := myGroup(t, ada); got != nil {
			t.Errorf("got %v, want nothing", got)
		}
	})
}

func TestMentorshipJoinGroup(t *testing.T) {
	refused := func(t *testing.T, c client, groupID string, code connect.Code, message string) {
		t.Helper()
		_, err := join(t, c, groupID)
		rpctest.Refused(t, "joinGroup "+groupID, err, code, message)
	}

	t.Run("refuses someone who has not signed up, and someone who withdrew", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		bea := r.member(t, "bea", "Bea")
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.signedUp(t, "bea", "mentee", "withdrawn", 0)

		refused(t, ada, "g1", connect.CodeInvalidArgument, "Sign up as a mentor or mentee first.")
		refused(t, bea, "g1", connect.CodeInvalidArgument, "Sign up as a mentor or mentee first.")
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_membership`); n != 0 {
			t.Errorf("a refused call left %d seats", n)
		}
	})

	t.Run("refuses a group that does not exist, and one of another semester", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 0)
		r.group(t, "old", "Old hive", "fall-2019", nil, true)

		refused(t, ada, "nope", connect.CodeNotFound, "Kin group not found.")
		refused(t, ada, "old", connect.CodeNotFound, "Kin group not found.")
	})

	t.Run("refuses a group with no id", func(t *testing.T) {
		r := newRig(t)
		r.member(t, "ada", "Ada")
		got := r.srv.Post(t, buzzv1connect.MentorshipServiceJoinGroupProcedure, "ada", "MEMBER", `{"groupId": ""}`)
		if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
			t.Errorf("got %d %v, want 400 invalid_argument", got.Status, got.Body)
		}
	})

	t.Run("refuses an invite-only group", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 0)
		r.group(t, "closed", "Invite", r.term, nil, false)

		refused(t, ada, "closed", connect.CodeInvalidArgument, "That group is invite-only. Ask an officer to place you.")
		if got := r.seated(t, "ada"); got != "" {
			t.Errorf("seated in %s", got)
		}
	})

	t.Run("refuses a member who already has a seat this semester", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 0)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.group(t, "g2", "Comb", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 0)

		refused(t, ada, "g2", connect.CodeInvalidArgument, "You are already in a kin group. Leave it first.")
		if got := r.seated(t, "ada"); got != "g1" {
			t.Errorf("seat moved to %s", got)
		}
	})

	t.Run("seats a signed-up member, enrolls them and keeps their points", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 5)
		r.group(t, "g1", "Hive", r.term, i32(3), true)

		got, err := join(t, ada, "g1")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != buzzv1.MentorshipStatus_MENTORSHIP_STATUS_ENROLLED || got.EnrolledAt == nil || got.Points != 5 {
			t.Errorf("got %v, want enrolled, dated, with 5 points", got)
		}
		if seat := r.seated(t, "ada"); seat != "g1" {
			t.Errorf("seated in %q, want g1", seat)
		}
		if n := r.count(t, `SELECT points FROM buzz_kin_membership WHERE "userId" = 'ada'`); n != 0 {
			t.Errorf("the seat starts with %d points, want 0", n)
		}
		if row := r.must(t, "ada"); row.Status != "enrolled" || row.EnrolledAt == nil || row.UpdatedAt == nil {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("runs signup, join, capacity, standings, group award, and leave", func(t *testing.T) {
		r := newRig(t)
		mentorC := r.member(t, "mentor", "mentor")
		aC := r.member(t, "mentee-a", "mentee-a")
		bC := r.member(t, "mentee-b", "mentee-b")
		r.group(t, "honeycomb", "Honeycomb", r.term, i32(2), true)

		refused(t, aC, "honeycomb", connect.CodeInvalidArgument, "Sign up as a mentor or mentee first.")
		for _, s := range []struct {
			c    client
			role buzzv1.MentorshipRole
		}{{mentorC, mentor}, {aC, mentee}, {bC, mentee}} {
			if _, err := express(t, s.c, s.role, nil); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := join(t, mentorC, "honeycomb"); err != nil {
			t.Fatal(err)
		}
		if _, err := join(t, aC, "honeycomb"); err != nil {
			t.Fatal(err)
		}
		refused(t, bC, "honeycomb", connect.CodeInvalidArgument, "That group is full.")

		var ids []string
		for _, m := range myGroup(t, aC).Members {
			ids = append(ids, m.UserId)
		}
		if strings.Join(ids, ",") != "mentor,mentee-a" {
			t.Errorf("the group's members are %v", ids)
		}

		// What the officer's awardGroupPoints leaves: 5 on each seat and each year's total.
		r.exec(t, `UPDATE buzz_kin_membership SET points = points + 5 WHERE "groupId" = 'honeycomb'`)
		r.exec(t, `UPDATE buzz_mentorship_enrollment SET points = points + 5 WHERE "userId" IN ('mentor', 'mentee-a')`)

		listed := groups(t, bC, nil)
		if len(listed) != 1 || listed[0].MemberCount != 2 || listed[0].Points != 10 || strings.Join(listed[0].Mentors, ",") != "mentor" {
			t.Errorf("standings: got %v, want 2 members, 10 points, mentor", listed)
		}

		if _, err := leave(t, aC); err != nil {
			t.Fatal(err)
		}
		after := mine(t, aC)
		if after.Status != buzzv1.MentorshipStatus_MENTORSHIP_STATUS_INTERESTED || after.GroupId != nil || after.Points != 5 {
			t.Errorf("after leaving: got %v, want interested, no group, 5 points", after)
		}
		if _, err := join(t, bC, "honeycomb"); err != nil {
			t.Errorf("the seat that opened: %v", err)
		}
	})

	t.Run("seats a member in an invite-only group only when an officer places them", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 0)
		r.group(t, "closed", "Invite", r.term, nil, false)

		refused(t, ada, "closed", connect.CodeInvalidArgument, "That group is invite-only. Ask an officer to place you.")

		// What the officer's assignGroup leaves.
		r.seat(t, "ada", r.term, "closed", 0)
		r.exec(t, `UPDATE buzz_mentorship_enrollment SET status = 'enrolled', "enrolledAt" = now() WHERE "userId" = 'ada'`)
		got := mine(t, ada)
		if got.GroupId == nil || *got.GroupId != "closed" || got.Status != buzzv1.MentorshipStatus_MENTORSHIP_STATUS_ENROLLED {
			t.Errorf("got %v, want enrolled in closed", got)
		}
	})

	t.Run("gives the last seat to one of the members racing for it", func(t *testing.T) {
		r := newRig(t)
		r.group(t, "g1", "Hive", r.term, i32(1), true)
		const racers = 8
		clients := make([]client, racers)
		for i := range clients {
			id := "m" + string(rune('a'+i))
			clients[i] = r.member(t, id, id)
			r.signedUp(t, id, "mentee", "interested", 0)
		}

		var wg sync.WaitGroup
		errs := make([]error, racers)
		for i := range clients {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = join(t, clients[i], "g1")
			}()
		}
		wg.Wait()

		won := 0
		for _, err := range errs {
			if err == nil {
				won++
				continue
			}
			rpctest.Refused(t, "a loser", err, connect.CodeInvalidArgument, "That group is full.")
		}
		if won != 1 {
			t.Errorf("%d members took the one seat", won)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_membership WHERE "groupId" = 'g1'`); n != 1 {
			t.Errorf("%d seats taken, want 1", n)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_mentorship_enrollment WHERE status = 'enrolled'`); n != 1 {
			t.Errorf("%d members enrolled, want 1", n)
		}
	})

	t.Run("seats a member who joins two groups at once in one of them", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 0)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.group(t, "g2", "Comb", r.term, nil, true)

		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, id := range []string{"g1", "g2"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = join(t, ada, id)
			}()
		}
		wg.Wait()

		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("got %v and %v, want exactly one to win", errs[0], errs[1])
		}
		for _, err := range errs {
			if err != nil {
				rpctest.Refused(t, "the second", err, connect.CodeInvalidArgument, "You are already in a kin group. Leave it first.")
			}
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_membership WHERE "userId" = 'ada'`); n != 1 {
			t.Errorf("%d seats, want 1", n)
		}
	})
}

func TestMentorshipLeaveGroup(t *testing.T) {
	t.Run("takes the member out of the group, back to signed up, with the points kept", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 5)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 5)

		got, err := leave(t, ada)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != buzzv1.MentorshipStatus_MENTORSHIP_STATUS_INTERESTED || got.EnrolledAt != nil || got.Points != 5 {
			t.Errorf("got %v", got)
		}
		if seat := r.seated(t, "ada"); seat != "" {
			t.Errorf("still seated in %s", seat)
		}
		if row := r.must(t, "ada"); row.Status != "interested" || row.EnrolledAt != nil || row.UpdatedAt == nil {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("refuses a member who is in no group", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 0)

		_, err := leave(t, ada)
		rpctest.Refused(t, "leaveGroup", err, connect.CodeInvalidArgument, "You are not in a kin group.")
	})

	t.Run("leaves another semester's seat alone", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 0)
		r.group(t, "old", "Old hive", "fall-2019", nil, true)
		r.seat(t, "ada", "fall-2019", "old", 0)

		_, err := leave(t, ada)
		rpctest.Refused(t, "leaveGroup", err, connect.CodeInvalidArgument, "You are not in a kin group.")
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_membership`); n != 1 {
			t.Errorf("%d seats, want the old one kept", n)
		}
	})

	t.Run("answers an empty reply when the seat had no signup to return", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 0)

		got, err := leave(t, ada)
		if err != nil || got != nil {
			t.Errorf("got %v, %v, want an empty reply", got, err)
		}
		if seat := r.seated(t, "ada"); seat != "" {
			t.Errorf("still seated in %s", seat)
		}
	})
}

func TestMentorshipRateLimit(t *testing.T) {
	t.Run("signup, withdraw, join and leave share one limit of 10 a minute per member, under the TypeScript key", func(t *testing.T) {
		r := newRig(t)
		rpctest.FreshMinute(t)
		ada := r.member(t, "ada", "Ada")
		bea := r.member(t, "bea", "Bea")
		calls := map[string]func() error{
			"expressInterest": func() error { _, err := express(t, ada, mentee, nil); return err },
			"withdraw":        func() error { _, err := withdraw(t, ada); return err },
			"joinGroup":       func() error { _, err := join(t, ada, "nope"); return err },
			"leaveGroup":      func() error { _, err := leave(t, ada); return err },
		}
		// Whatever each call answers, it counts: one hit apiece under the key the
		// TypeScript router counts into.
		for _, name := range []string{"expressInterest", "withdraw", "joinGroup", "leaveGroup"} {
			_ = calls[name]()
		}
		if n := r.count(t, `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = 'mentorship-enroll:ada'`); n != 4 {
			t.Fatalf("counted %d hits under mentorship-enroll:ada, want 4", n)
		}
		// The limit is 10 a minute: put the window at it instead of spending 6 calls.
		r.exec(t, `UPDATE buzz_rate_limit SET count = 10 WHERE key = 'mentorship-enroll:ada'`)
		for name, call := range calls {
			rpctest.Refused(t, name, call(), connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		}

		// Another member and the reads are not held back.
		if _, err := express(t, bea, mentor, nil); err != nil {
			t.Errorf("another member: %v", err)
		}
		mine(t, ada)
		groups(t, ada, nil)
		myGroup(t, ada)
	})
}

func TestMentorshipMemberScope(t *testing.T) {
	t.Run("refuses a signed-out caller before reading or writing", func(t *testing.T) {
		r := newRig(t)
		anonymous := buzzv1connect.NewMentorshipServiceClient(http.DefaultClient, r.srv.URL)
		rpctest.User(t, r.pool, "ada", "MEMBER")
		r.signedUp(t, "ada", "mentee", "interested", 0)

		c := t.Context()
		for name, err := range map[string]error{
			"mine":            errOf(anonymous.Mine(c, connect.NewRequest(&buzzv1.MentorshipServiceMineRequest{}))),
			"expressInterest": errOf(anonymous.ExpressInterest(c, connect.NewRequest(&buzzv1.MentorshipServiceExpressInterestRequest{Role: mentee}))),
			"withdraw":        errOf(anonymous.Withdraw(c, connect.NewRequest(&buzzv1.MentorshipServiceWithdrawRequest{}))),
			"groups":          errOf(anonymous.Groups(c, connect.NewRequest(&buzzv1.MentorshipServiceGroupsRequest{}))),
			"myGroup":         errOf(anonymous.MyGroup(c, connect.NewRequest(&buzzv1.MentorshipServiceMyGroupRequest{}))),
			"joinGroup":       errOf(anonymous.JoinGroup(c, connect.NewRequest(&buzzv1.MentorshipServiceJoinGroupRequest{GroupId: "g1"}))),
			"leaveGroup":      errOf(anonymous.LeaveGroup(c, connect.NewRequest(&buzzv1.MentorshipServiceLeaveGroupRequest{}))),
		} {
			rpctest.Refused(t, name, err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
			t.Errorf("a refused call counted %d hits", n)
		}
		if row := r.must(t, "ada"); row.Status != "interested" {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("never shows a member another member's signup, group or notes", func(t *testing.T) {
		r := newRig(t)
		ada := r.member(t, "ada", "Ada")
		bea := r.member(t, "bea", "Bea")
		r.member(t, "cy", "Cy Mentor")
		r.member(t, "eve", "Eve")
		r.member(t, "dan", "Dan Mentor")
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.group(t, "g2", "Comb", r.term, nil, true)
		r.signedUp(t, "ada", "mentee", "interested", 0)
		r.signedUp(t, "bea", "mentee", "enrolled", 7)
		r.signedUp(t, "cy", "mentor", "enrolled", 0)
		r.signedUp(t, "eve", "mentee", "enrolled", 0)
		r.signedUp(t, "dan", "mentor", "enrolled", 0)
		r.exec(t, `UPDATE buzz_mentorship_enrollment SET note = 'private note' WHERE "userId" IN ('bea', 'eve')`)
		r.seat(t, "bea", r.term, "g1", 0)
		r.seat(t, "cy", r.term, "g1", 0)
		r.seat(t, "eve", r.term, "g2", 0)
		r.seat(t, "dan", r.term, "g2", 0)

		// Ada has a signup and no group: she reads her own row and nobody's roster.
		if got := mine(t, ada); got.UserId != "ada" || got.Points != 0 || got.Note != nil || got.GroupId != nil {
			t.Errorf("ada's signup: got %v", got)
		}
		if got := myGroup(t, ada); got != nil {
			t.Errorf("ada's group: got %v, want nothing", got)
		}
		// What the lists show of every group is the mentors' names and counts.
		for _, g := range groups(t, ada, nil) {
			shown := g.String()
			for _, secret := range []string{"Bea", "Eve", "bea", "eve", "private note", "@gatech.edu"} {
				if strings.Contains(shown, secret) {
					t.Errorf("group %s shows %q: %s", g.Id, secret, shown)
				}
			}
		}
		// Bea reads her own group, and no member of the other one.
		got := myGroup(t, bea)
		var ids []string
		for _, m := range got.Members {
			ids = append(ids, m.UserId)
		}
		if got.Id != "g1" || strings.Join(ids, ",") != "cy,bea" {
			t.Errorf("bea's group: got %s with %v, want g1 with cy,bea", got.Id, ids)
		}
		if signup := mine(t, bea); signup.UserId != "bea" || signup.GetNote() != "private note" {
			t.Errorf("bea's signup: got %v", signup)
		}
	})

	t.Run("acts for the caller whatever the body names", func(t *testing.T) {
		r := newRig(t)
		r.member(t, "ada", "Ada")
		r.member(t, "bea", "Bea")
		r.signedUp(t, "ada", "mentee", "interested", 0)
		r.signedUp(t, "bea", "mentee", "interested", 0)
		r.group(t, "g1", "Hive", r.term, nil, true)

		got := r.srv.Post(t, buzzv1connect.MentorshipServiceJoinGroupProcedure, "ada", "MEMBER", `{"groupId": "g1", "userId": "bea"}`)
		if got.Status != http.StatusOK {
			t.Fatalf("got %d %v", got.Status, got.Body)
		}
		if seat := r.seated(t, "ada"); seat != "g1" {
			t.Errorf("ada seated in %q, want g1", seat)
		}
		if seat := r.seated(t, "bea"); seat != "" {
			t.Errorf("bea was seated in %q by ada's call", seat)
		}
		got = r.srv.Post(t, buzzv1connect.MentorshipServiceExpressInterestProcedure, "bea", "MEMBER", `{"role": "MENTORSHIP_ROLE_MENTOR", "userId": "ada"}`)
		if got.Status != http.StatusOK {
			t.Fatalf("got %d %v", got.Status, got.Body)
		}
		if row := r.must(t, "ada"); row.Role != "mentee" {
			t.Errorf("ada's role became %s through bea's call", row.Role)
		}
	})

	t.Run("answers the reads a shadow call makes on a read-only pool", func(t *testing.T) {
		pool, url := testdb.New(t)
		year, term := when(time.Now())
		r := rig{pool: pool, year: year, term: term}
		rpctest.User(t, pool, "ada", "MEMBER")
		r.signedUp(t, "ada", "mentor", "enrolled", 1)
		r.group(t, "g1", "Hive", term, nil, true)
		r.seat(t, "ada", term, "g1", 1)

		ro, err := db.ConnectReadOnly(t.Context(), url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(ro.Close)
		srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
			return buzzv1connect.NewMentorshipServiceHandler(New(ro), opts...)
		})
		c := buzzv1connect.NewMentorshipServiceClient(http.DefaultClient, srv.URL, rpctest.As("ada", "MEMBER"))

		if got := mine(t, c); got == nil || got.GetGroupId() != "g1" {
			t.Errorf("mine: got %v", got)
		}
		if got := groups(t, c, nil); len(got) != 1 || got[0].MemberCount != 1 {
			t.Errorf("groups: got %v", got)
		}
		if got := myGroup(t, c); got == nil || len(got.Members) != 1 {
			t.Errorf("myGroup: got %v", got)
		}
		// A write on that pool is Postgres's to refuse, so a shadow call cannot make one.
		_, err = express(t, c, mentee, nil)
		rpctest.Refused(t, "expressInterest", err, connect.CodeInternal, "Internal server error.")
	})
}

func errOf[T any](_ T, err error) error { return err }
