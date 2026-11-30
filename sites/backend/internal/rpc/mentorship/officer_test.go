// ports: tests/api/mentorship.test.ts (describes "mentorship.list", "mentorship.setStatus" and "kin group officer procedures"; the awards are in officer_points_test.go)
// ports: tests/integration/kin-carry-forward.integration.test.ts
// ports: tests/integration/kin-groups.integration.test.ts, the officer's calls
// (createGroup, assignGroup, awardGroupPoints, semesters, list, deleteGroup) in
// the flow and in "lets an officer seat someone in an invite-only group",
// "rejects a duplicate group name in the same semester", "keeps groups per
// semester and points per school year", "starts a new school year from
// scratch", "returns deleted group members to signed up" and "deleteGroup
// across semesters".
// tests/integration/points-rules.integration.test.ts is the event router's
// (manualCheckIn, setArchived, the member list and the election's check-in
// count) and has no mentorship case to port.
package mentorship

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	"github.com/GT-SASE/buzz/sites/backend/internal/db"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

const (
	interested = buzzv1.MentorshipStatus_MENTORSHIP_STATUS_INTERESTED
	enrolled   = buzzv1.MentorshipStatus_MENTORSHIP_STATUS_ENROLLED
	withdrawn  = buzzv1.MentorshipStatus_MENTORSHIP_STATUS_WITHDRAWN

	officerRefusal = "Officer access required."
)

// newRigAt is newRig with the officer's clock at now, for a test of the school
// year and semester it falls in. The member's calls read the real clock.
func newRigAt(t *testing.T, now time.Time) rig {
	t.Helper()
	pool, _ := testdb.New(t)
	svc := New(pool)
	svc.now = func() time.Time { return now }
	srv := rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewMentorshipServiceHandler(svc, opts...)
	})
	year, term := when(now)
	return rig{pool, srv, year, term}
}

// as is a client for id calling with role. A call that writes a row naming the
// caller needs the user to exist.
func (r rig) as(id, role string) client {
	return buzzv1connect.NewMentorshipServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id, role))
}

// officer creates the officer id (an ADMIN) and returns a client for them.
func (r rig) officer(t *testing.T, id string) client {
	t.Helper()
	rpctest.User(t, r.pool, id, "ADMIN")
	return r.as(id, "ADMIN")
}

// call sends msg to one method of c and answers its message.
func call[Req, Res any](t *testing.T, method func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) (*Res, error) {
	t.Helper()
	res, err := method(t.Context(), connect.NewRequest(msg))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func createGroup(t *testing.T, c client, name string, description *string, capacity *int32, open bool) (*buzzv1.KinGroupRow, error) {
	t.Helper()
	res, err := call(t, c.CreateGroup, &buzzv1.MentorshipServiceCreateGroupRequest{Name: name, Description: description, Capacity: capacity, IsOpen: proto.Bool(open)})
	if err != nil {
		return nil, err
	}
	return res.Group, nil
}

func updateGroup(t *testing.T, c client, id, name string, description *string, capacity *int32, open bool) (*buzzv1.KinGroupRow, error) {
	t.Helper()
	res, err := call(t, c.UpdateGroup, &buzzv1.MentorshipServiceUpdateGroupRequest{Id: id, Name: name, Description: description, Capacity: capacity, IsOpen: proto.Bool(open)})
	if err != nil {
		return nil, err
	}
	return res.Group, nil
}

func deleteGroup(t *testing.T, c client, id string) error {
	t.Helper()
	_, err := call(t, c.DeleteGroup, &buzzv1.MentorshipServiceDeleteGroupRequest{Id: id})
	return err
}

func assign(t *testing.T, c client, userID string, groupID *string) (*buzzv1.MentorshipSignup, error) {
	t.Helper()
	res, err := call(t, c.AssignGroup, &buzzv1.MentorshipServiceAssignGroupRequest{UserId: userID, GroupId: groupID})
	if err != nil {
		return nil, err
	}
	return res.Signup, nil
}

func setStatus(t *testing.T, c client, userID string, status buzzv1.MentorshipStatus) (*buzzv1.MentorshipSignup, error) {
	t.Helper()
	res, err := call(t, c.SetStatus, &buzzv1.MentorshipServiceSetStatusRequest{UserId: userID, Status: status})
	if err != nil {
		return nil, err
	}
	return res.Signup, nil
}

func roster(t *testing.T, c client, semester *string) []*buzzv1.MentorshipRosterRow {
	t.Helper()
	res, err := call(t, c.List, &buzzv1.MentorshipServiceListRequest{Semester: semester})
	check(t, err)
	return res.Rows
}

func semesters(t *testing.T, c client) []string {
	t.Helper()
	res, err := call(t, c.Semesters, &buzzv1.MentorshipServiceSemestersRequest{})
	check(t, err)
	return res.Semesters
}

func carry(t *testing.T, c client) (*buzzv1.MentorshipServiceCarryForwardGroupsResponse, error) {
	t.Helper()
	return call(t, c.CarryForwardGroups, &buzzv1.MentorshipServiceCarryForwardGroupsRequest{})
}

func str(s string) *string { return &s }

// groupRows is every group of term, by name.
func (r rig) groupRows(t *testing.T, term string) []groupRow {
	t.Helper()
	rows, err := r.pool.Query(t.Context(),
		`SELECT id, year, name, description, capacity, "isOpen", "updatedAt" IS NOT NULL FROM buzz_kin_group WHERE semester = $1 ORDER BY name`, term)
	check(t, err)
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[groupRow])
	check(t, err)
	return out
}

type groupRow struct {
	ID, Year, Name string
	Description    *string
	Capacity       *int32
	IsOpen         bool
	Stamped        bool
}

// fingerprint is what an officer call that was refused must leave alone: every
// table the officer methods write, as counts and sums.
func (r rig) fingerprint(t *testing.T) string {
	t.Helper()
	var s string
	check(t, r.pool.QueryRow(t.Context(), `SELECT concat_ws('/',
		(SELECT count(*) FROM buzz_rate_limit),
		(SELECT count(*) FROM buzz_points_ledger),
		(SELECT count(*) FROM buzz_audit_log),
		(SELECT count(*) FROM buzz_kin_group),
		(SELECT count(*) FROM buzz_kin_membership),
		(SELECT coalesce(sum(points), 0) FROM buzz_kin_membership),
		(SELECT count(*) FROM buzz_mentorship_enrollment),
		(SELECT coalesce(sum(points), 0) FROM buzz_mentorship_enrollment),
		(SELECT count(*) FROM buzz_mentorship_enrollment WHERE status = 'enrolled'))`).Scan(&s))
	return s
}

// officerCalls is every method the officer's side adds, sent with arguments
// that would work for an officer.
func officerCalls(t *testing.T, c client) map[string]func() error {
	t.Helper()
	return map[string]func() error{
		"list":      func() error { _, err := call(t, c.List, &buzzv1.MentorshipServiceListRequest{}); return err },
		"semesters": func() error { _, err := call(t, c.Semesters, &buzzv1.MentorshipServiceSemestersRequest{}); return err },
		"setStatus": func() error { _, err := setStatus(t, c, "ada", enrolled); return err },
		"awardPoints": func() error {
			_, err := call(t, c.AwardPoints, &buzzv1.MentorshipServiceAwardPointsRequest{UserId: "ada", Points: 5})
			return err
		},
		"createGroup": func() error { _, err := createGroup(t, c, "Hive", nil, nil, true); return err },
		"carryForwardGroups": func() error {
			_, err := carry(t, c)
			return err
		},
		"updateGroup": func() error { _, err := updateGroup(t, c, "g1", "Hive", nil, nil, true); return err },
		"deleteGroup": func() error { return deleteGroup(t, c, "g1") },
		"assignGroup": func() error { _, err := assign(t, c, "ada", str("g1")); return err },
		"awardGroupPoints": func() error {
			_, err := call(t, c.AwardGroupPoints, &buzzv1.MentorshipServiceAwardGroupPointsRequest{GroupId: "g1", Points: 5})
			return err
		},
	}
}

func TestOfficerAccess(t *testing.T) {
	setup := func(t *testing.T) (rig, map[string]func() error, map[string]func() error) {
		r := newRig(t)
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 7)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 7)
		r.officer(t, "officer")
		return r, officerCalls(t, r.as("ada", "MEMBER")), officerCalls(t, buzzv1connect.NewMentorshipServiceClient(http.DefaultClient, r.srv.URL))
	}

	// ports: "refuses a MEMBER session before reading" (list), "... before writing" (awardPoints, setStatus),
	// and "<name> refuses a MEMBER session before touching the database".
	t.Run("refuses a MEMBER session on every officer method before touching the database", func(t *testing.T) {
		r, asMember, _ := setup(t)
		before := r.fingerprint(t)
		if len(asMember) != 10 {
			t.Fatalf("the officer's side has %d methods, want 10", len(asMember))
		}
		for name, send := range asMember {
			rpctest.Refused(t, name, send(), connect.CodePermissionDenied, officerRefusal)
		}
		if after := r.fingerprint(t); after != before {
			t.Errorf("a refused member changed the database: %s, was %s", after, before)
		}
	})

	t.Run("refuses a signed-out caller on every officer method before touching the database", func(t *testing.T) {
		r, _, anonymous := setup(t)
		before := r.fingerprint(t)
		for name, send := range anonymous {
			rpctest.Refused(t, name, send(), connect.CodeUnauthenticated, "UNAUTHORIZED")
		}
		if after := r.fingerprint(t); after != before {
			t.Errorf("a signed-out caller changed the database: %s, was %s", after, before)
		}
	})

	t.Run("lets an ADMIN and a SUPER_ADMIN in", func(t *testing.T) {
		r := newRig(t)
		for _, role := range []string{"ADMIN", "SUPER_ADMIN"} {
			rpctest.User(t, r.pool, "boss-"+role, role)
			c := r.as("boss-"+role, role)
			if _, err := call(t, c.List, &buzzv1.MentorshipServiceListRequest{}); err != nil {
				t.Errorf("%s: %v", role, err)
			}
			if _, err := call(t, c.Semesters, &buzzv1.MentorshipServiceSemestersRequest{}); err != nil {
				t.Errorf("%s: %v", role, err)
			}
		}
	})

	t.Run("answers the reads a shadow call makes on a read-only pool, and refuses its writes", func(t *testing.T) {
		pool, url := testdb.New(t)
		year, term := when(time.Now())
		r := rig{pool: pool, year: year, term: term}
		rpctest.User(t, pool, "ada", "MEMBER")
		rpctest.User(t, pool, "boss", "ADMIN")
		r.signedUp(t, "ada", "mentor", "enrolled", 1)
		r.group(t, "g1", "Hive", term, nil, true)
		r.seat(t, "ada", term, "g1", 1)

		ro := readOnlyService(t, url)
		boss := buzzv1connect.NewMentorshipServiceClient(http.DefaultClient, ro.URL, rpctest.As("boss", "ADMIN"))
		if got := roster(t, boss, nil); len(got) != 1 || got[0].GetGroupId() != "g1" {
			t.Errorf("list: got %v", got)
		}
		if got := semesters(t, boss); len(got) == 0 || got[0] != term {
			t.Errorf("semesters: got %v", got)
		}
		// A write on that pool is Postgres's to refuse, so a shadow call cannot make one.
		for name, send := range map[string]func() error{
			"setStatus": func() error { _, err := setStatus(t, boss, "ada", withdrawn); return err },
			"awardPoints": func() error {
				_, err := call(t, boss.AwardPoints, &buzzv1.MentorshipServiceAwardPointsRequest{UserId: "ada", Points: 5})
				return err
			},
			"createGroup": func() error { _, err := createGroup(t, boss, "Comb", nil, nil, true); return err },
		} {
			rpctest.Refused(t, name, send(), connect.CodeInternal, "Internal server error.")
		}
		if got := r.fingerprint(t); !strings.HasPrefix(got, "0/0/0/1/1/1/1/1/1") {
			t.Errorf("a shadow call left %s, want nothing written and the rate limiter untouched", got)
		}
	})
}

// readOnlyService serves the Mentorship service on a read-only pool of url, as
// a shadow call is.
func readOnlyService(t *testing.T, url string) *rpctest.Server {
	t.Helper()
	ro, err := db.ConnectReadOnly(t.Context(), url)
	check(t, err)
	t.Cleanup(ro.Close)
	return rpctest.Start(t, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewMentorshipServiceHandler(New(ro), opts...)
	})
}

func TestMentorshipList(t *testing.T) {
	t.Run("is the school year's signups with the member and that semester's seat, newest change first", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		r.member(t, "ada", "Ada")
		r.member(t, "bea", "")
		r.member(t, "cy", "Cy")
		r.signedUp(t, "ada", "mentor", "enrolled", 9)
		r.signedUp(t, "bea", "mentee", "interested", 0)
		r.signedUp(t, "cy", "mentee", "withdrawn", 2)
		r.exec(t, `UPDATE buzz_mentorship_enrollment SET note = 'CS' WHERE "userId" = 'ada'`)
		r.exec(t, `UPDATE buzz_mentorship_enrollment SET "updatedAt" = now() - interval '3 hours' WHERE "userId" = 'ada'`)
		r.exec(t, `UPDATE buzz_mentorship_enrollment SET "updatedAt" = now() - interval '1 hour' WHERE "userId" = 'bea'`)
		r.exec(t, `UPDATE buzz_mentorship_enrollment SET "updatedAt" = now() - interval '2 hours' WHERE "userId" = 'cy'`)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 9)

		got := roster(t, boss, nil)
		var ids []string
		for _, row := range got {
			ids = append(ids, row.UserId)
		}
		if strings.Join(ids, ",") != "bea,cy,ada" {
			t.Fatalf("order: got %v, want bea,cy,ada (newest change first)", ids)
		}
		bea, cy, ada := got[0], got[1], got[2]
		if ada.Name == nil || *ada.Name != "Ada" || ada.Email != "ada@gatech.edu" || ada.Role != mentor ||
			ada.Status != enrolled || ada.Points != 9 || ada.GetNote() != "CS" || ada.GetGroupId() != "g1" || ada.EnrolledAt == nil || ada.CreatedAt == nil {
			t.Errorf("ada: got %v", ada)
		}
		if bea.Name != nil || bea.GroupId != nil || bea.Note != nil || bea.EnrolledAt != nil || bea.Status != interested {
			t.Errorf("bea (no name, no seat): got %v", bea)
		}
		if cy.Status != withdrawn || cy.Points != 2 {
			t.Errorf("cy: got %v", cy)
		}
	})

	t.Run("names the seat of the semester asked for, in that semester's school year", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentor", "enrolled", 3)
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, points, "updatedAt") VALUES ('ada', '2019-2020', 'mentee', 'enrolled', 40, now())`)
		r.group(t, "now", "Now", r.term, nil, true)
		r.group(t, "old", "Old", "spring-2020", nil, true)
		r.seat(t, "ada", r.term, "now", 3)
		r.seat(t, "ada", "spring-2020", "old", 40)

		past := roster(t, boss, str("spring-2020"))
		if len(past) != 1 || past[0].Points != 40 || past[0].Role != mentee || past[0].GetGroupId() != "old" {
			t.Errorf("spring-2020: got %v, want ada's 2019-2020 signup in the group she sat in", past)
		}
		// The seat of another semester of that year is not the one asked for.
		if fall := roster(t, boss, str("fall-2019")); len(fall) != 1 || fall[0].GroupId != nil || fall[0].Points != 40 {
			t.Errorf("fall-2019: got %v, want the same signup and no seat", fall)
		}
		if now := roster(t, boss, nil); len(now) != 1 || now[0].Points != 3 || now[0].GetGroupId() != "now" {
			t.Errorf("this semester: got %v", now)
		}
	})

	t.Run("is empty for a school year with no signups, and refuses a semester that is not one", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		if got := roster(t, boss, str("fall-2001")); len(got) != 0 {
			t.Errorf("got %v, want an empty list", got)
		}
		_, err := call(t, boss.List, &buzzv1.MentorshipServiceListRequest{Semester: str("winter-2026")})
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("got %v, want invalid_argument", err)
		}
	})
}

func TestMentorshipSemesters(t *testing.T) {
	t.Run("is every semester with a group or a signup, this one too, newest first, each once", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		r.member(t, "ada", "Ada")
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, "updatedAt") VALUES ('ada', '2019-2020', 'mentee', 'enrolled', now())`)
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, "updatedAt") VALUES ('ada', '2022-2023', 'mentee', 'enrolled', now())`)
		r.group(t, "a", "A", "spring-2023", nil, true)
		r.group(t, "b", "B", "spring-2023", nil, true)
		r.group(t, "c", "C", "fall-2020", nil, true)

		// Every seeded semester is long past, so this one leads.
		got := semesters(t, boss)
		want := []string{r.term, "spring-2023", "fall-2022", "fall-2020", "fall-2019"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("is this semester alone when nothing else exists", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		if got := semesters(t, boss); len(got) != 1 || got[0] != r.term {
			t.Errorf("got %v, want [%s]", got, r.term)
		}
	})
}

func TestMentorshipSetStatus(t *testing.T) {
	t.Run("lets an officer enroll someone who signed up", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 4)

		got, err := setStatus(t, boss, "ada", enrolled)
		check(t, err)
		if got.Status != enrolled || got.EnrolledAt == nil || got.Points != 4 {
			t.Errorf("got %v", got)
		}
		row := r.must(t, "ada")
		if row.Status != "enrolled" || row.EnrolledAt == nil || row.UpdatedAt == nil {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("keeps the seat of someone who stays enrolled, and takes this semester's seat from anyone else, points intact", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		for _, id := range []string{"ada", "bea", "cy"} {
			r.member(t, id, id)
			r.signedUp(t, id, "mentee", "enrolled", 5)
		}
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.group(t, "old", "Old", "fall-2019", nil, true)
		for _, id := range []string{"ada", "bea", "cy"} {
			r.seat(t, id, r.term, "g1", 5)
		}
		r.seat(t, "bea", "fall-2019", "old", 1)

		_, err := setStatus(t, boss, "ada", enrolled)
		check(t, err)
		if r.seated(t, "ada") != "g1" {
			t.Error("enrolling took ada's seat")
		}
		for id, status := range map[string]buzzv1.MentorshipStatus{"bea": interested, "cy": withdrawn} {
			got, err := setStatus(t, boss, id, status)
			check(t, err)
			if got.Status != status || got.EnrolledAt != nil || got.Points != 5 {
				t.Errorf("%s: got %v", id, got)
			}
			if seat := r.seated(t, id); seat != "" {
				t.Errorf("%s is still in %s", id, seat)
			}
		}
		// Only this semester's seat goes.
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_membership WHERE "userId" = 'bea' AND semester = 'fall-2019'`); n != 1 {
			t.Errorf("bea's seat of another semester: %d, want 1", n)
		}
	})

	t.Run("refuses someone who has not signed up this school year, and changes nothing", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		r.member(t, "ada", "Ada")
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, "updatedAt") VALUES ('ada', '2019-2020', 'mentee', 'interested', now())`)
		before := r.fingerprint(t)
		_, err := setStatus(t, boss, "ada", enrolled)
		rpctest.Refused(t, "setStatus", err, connect.CodeNotFound, "Signup not found.")
		_, err = setStatus(t, boss, "nobody", enrolled)
		rpctest.Refused(t, "setStatus nobody", err, connect.CodeNotFound, "Signup not found.")
		if after := r.fingerprint(t); after != before {
			t.Errorf("changed the database: %s, was %s", after, before)
		}
	})

	t.Run("refuses a status that is not one, and no user id", func(t *testing.T) {
		r := newRig(t)
		r.officer(t, "boss")
		for name, body := range map[string]string{
			"unspecified": `{"userId": "ada", "status": "MENTORSHIP_STATUS_UNSPECIFIED"}`,
			"unknown":     `{"userId": "ada", "status": "MENTORSHIP_STATUS_BANNED"}`,
			"no user":     `{"userId": "", "status": "MENTORSHIP_STATUS_ENROLLED"}`,
		} {
			if got := r.srv.Post(t, buzzv1connect.MentorshipServiceSetStatusProcedure, "boss", "ADMIN", body); got.Status != http.StatusBadRequest {
				t.Errorf("%s: got %d %v, want 400", name, got.Status, got.Body)
			}
		}
	})
}

func TestMentorshipAssignGroup(t *testing.T) {
	t.Run("seats a signed-up member in an invite-only or full group, and enrolls them", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		r.member(t, "ada", "Ada")
		r.member(t, "bea", "Bea")
		r.signedUp(t, "ada", "mentee", "interested", 6)
		r.signedUp(t, "bea", "mentee", "enrolled", 0)
		r.group(t, "closed", "Closed", r.term, i32(1), false)
		r.seat(t, "bea", r.term, "closed", 0)

		got, err := assign(t, boss, "ada", str("closed"))
		check(t, err)
		if got.Status != enrolled || got.EnrolledAt == nil || got.Points != 6 {
			t.Errorf("got %v", got)
		}
		if seat := r.seated(t, "ada"); seat != "closed" {
			t.Errorf("ada sits in %q, want closed (invite-only and full)", seat)
		}
	})

	t.Run("moves the seat's points with the member, and never twice into one semester", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 12)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.group(t, "g2", "Comb", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 12)

		_, err := assign(t, boss, "ada", str("g2"))
		check(t, err)
		if r.seated(t, "ada") != "g2" || r.count(t, `SELECT points FROM buzz_kin_membership WHERE "userId" = 'ada' AND semester = $1`, r.term) != 12 {
			t.Error("the move lost the seat's points or the seat")
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_membership WHERE "userId" = 'ada'`); n != 1 {
			t.Errorf("%d seats, want 1", n)
		}
		// The same group again is a seat that stays.
		_, err = assign(t, boss, "ada", str("g2"))
		check(t, err)
		if r.seated(t, "ada") != "g2" {
			t.Error("assigning to the same group lost the seat")
		}
	})

	t.Run("takes the member out of their group with no group named, back to signed up, points kept", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 12)
		r.group(t, "g1", "Hive", r.term, nil, true)
		r.seat(t, "ada", r.term, "g1", 12)

		got, err := assign(t, boss, "ada", nil)
		check(t, err)
		if got.Status != interested || got.EnrolledAt != nil || got.Points != 12 || r.seated(t, "ada") != "" {
			t.Errorf("got %v, seat %q", got, r.seated(t, "ada"))
		}
		// And a member who had no seat is signed up all the same.
		if _, err := assign(t, boss, "ada", nil); err != nil {
			t.Errorf("no seat to take: %v", err)
		}
	})

	t.Run("refuses someone with no signup this year, a group that does not exist and one of another semester", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "interested", 0)
		r.member(t, "bea", "Bea")
		r.group(t, "old", "Old", "fall-2019", nil, true)
		r.group(t, "g1", "Hive", r.term, nil, true)
		before := r.fingerprint(t)

		_, err := assign(t, boss, "bea", str("g1"))
		rpctest.Refused(t, "no signup", err, connect.CodeNotFound, "Signup not found.")
		_, err = assign(t, boss, "ada", str("nope"))
		rpctest.Refused(t, "no group", err, connect.CodeNotFound, "Kin group not found.")
		_, err = assign(t, boss, "ada", str("old"))
		rpctest.Refused(t, "another semester", err, connect.CodeNotFound, "Kin group not found.")
		_, err = assign(t, boss, "ada", str(""))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("an empty group id: got %v, want invalid_argument", err)
		}
		if after := r.fingerprint(t); after != before {
			t.Errorf("changed the database: %s, was %s", after, before)
		}
	})
}

func TestMentorshipKinGroups(t *testing.T) {
	t.Run("makes a group of this semester, trimmed, with a blank description stored as none", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		got, err := createGroup(t, boss, "  Honeycomb \n", str("   "), i32(2), true)
		check(t, err)
		if got.Name != "Honeycomb" || got.Year != r.year || got.Semester != r.term || got.Description != nil ||
			got.GetCapacity() != 2 || !got.IsOpen || got.CreatedAt == nil || got.UpdatedAt == nil || got.Id == "" {
			t.Errorf("got %v", got)
		}
		open, err := createGroup(t, boss, "Open", str(" Fridays at 5 "), nil, false)
		check(t, err)
		if open.GetDescription() != "Fridays at 5" || open.Capacity != nil || open.IsOpen {
			t.Errorf("got %v", open)
		}
		rows := r.groupRows(t, r.term)
		if len(rows) != 2 || !rows[0].Stamped || !rows[1].Stamped {
			t.Errorf("rows %+v, want 2 with updatedAt stamped", rows)
		}
	})

	t.Run("limits a name to 1 to 80, a description to 600 and a size to 1 to 100, in code points once trimmed", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		// A request the generated client cannot make mistakes in is sent as JSON, so
		// the violation can be read: it names the field.
		invalid := func(what string, group map[string]any, field string) {
			t.Helper()
			group["isOpen"] = true
			body, err := json.Marshal(group)
			check(t, err)
			for _, procedure := range []string{buzzv1connect.MentorshipServiceCreateGroupProcedure, buzzv1connect.MentorshipServiceUpdateGroupProcedure} {
				if procedure == buzzv1connect.MentorshipServiceUpdateGroupProcedure {
					group["id"] = "g1"
					body, err = json.Marshal(group)
					check(t, err)
				}
				got := r.srv.Post(t, procedure, "boss", "ADMIN", string(body))
				if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" || !strings.Contains(fmt.Sprint(got.Body["details"]), field) {
					t.Errorf("%s (%s): got %d %v, want invalid_argument naming %s", what, procedure, got.Status, got.Body, field)
				}
			}
		}
		r.group(t, "g1", "Existing", r.term, nil, true)
		invalid("a blank name", map[string]any{"name": " 	  "}, "name")
		invalid("81 characters", map[string]any{"name": strings.Repeat("x", 81)}, "name")
		invalid("81 emoji", map[string]any{"name": strings.Repeat("😀", 81)}, "name")
		invalid("a 601 character description", map[string]any{"name": "x", "description": strings.Repeat("y", 601)}, "description")
		invalid("601 emoji in a description", map[string]any{"name": "x", "description": strings.Repeat("😀", 601)}, "description")
		invalid("no seats", map[string]any{"name": "x", "capacity": 0}, "capacity")
		invalid("101 seats", map[string]any{"name": "x", "capacity": 101}, "capacity")
		if n := len(r.groupRows(t, r.term)); n != 1 {
			t.Fatalf("a refused group was made or changed: %d rows", n)
		}

		for name, group := range map[string]struct {
			name string
			desc *string
			cap  *int32
		}{
			"80 characters":   {strings.Repeat("x", 80), nil, nil},
			"80 emoji":        {strings.Repeat("😀", 80), nil, nil},
			"600 description": {"d", str(" " + strings.Repeat("y", 600) + " "), i32(100)},
			"600 emoji":       {"e", str(strings.Repeat("😀", 600)), nil},
			"one seat":        {"s", nil, i32(1)},
		} {
			if _, err := createGroup(t, boss, group.name, group.desc, group.cap, true); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	})

	t.Run("refuses a request that leaves out whether the group is open", func(t *testing.T) {
		r := newRig(t)
		r.officer(t, "boss")
		for name, tc := range map[string]struct{ procedure, body string }{
			"createGroup": {buzzv1connect.MentorshipServiceCreateGroupProcedure, `{"name": "Hive"}`},
			"updateGroup": {buzzv1connect.MentorshipServiceUpdateGroupProcedure, `{"id": "g1", "name": "Hive"}`},
		} {
			if got := r.srv.Post(t, tc.procedure, "boss", "ADMIN", tc.body); got.Status != http.StatusBadRequest {
				t.Errorf("%s: got %d %v, want 400", name, got.Status, got.Body)
			}
		}
		if n := len(r.groupRows(t, r.term)); n != 0 {
			t.Errorf("%d groups were made", n)
		}
	})

	t.Run("rejects a duplicate group name in the same semester, in any letter case", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		_, err := createGroup(t, boss, "Honeycomb", nil, i32(2), true)
		check(t, err)
		_, err = createGroup(t, boss, "honeycomb", nil, nil, true)
		rpctest.Refused(t, "createGroup", err, connect.CodeAlreadyExists, "A kin group already has that name this semester.")
		// Another semester may reuse the name.
		r.group(t, "past", "Other term", "fall-2019", nil, true)
		if _, err := createGroup(t, boss, "Other term", nil, nil, true); err != nil {
			t.Errorf("a name of another semester: %v", err)
		}
		if n := len(r.groupRows(t, r.term)); n != 2 {
			t.Errorf("%d groups, want 2", n)
		}
	})

	t.Run("changes a group of any semester, keeps its year and semester, and answers the new row", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		first, err := createGroup(t, boss, "Hive", str("old"), i32(5), true)
		check(t, err)
		r.group(t, "past", "Past", "fall-2019", nil, true)
		r.group(t, "untouched", "Untouched", r.term, nil, true)
		r.exec(t, `UPDATE buzz_kin_group SET "updatedAt" = now() - interval '1 day'`)

		got, err := updateGroup(t, boss, first.Id, " Hive 2 ", str(""), nil, false)
		check(t, err)
		if got.Name != "Hive 2" || got.Description != nil || got.Capacity != nil || got.IsOpen || got.Year != r.year || got.Semester != r.term ||
			!got.CreatedAt.AsTime().Equal(first.CreatedAt.AsTime()) || time.Since(got.UpdatedAt.AsTime()) > time.Minute {
			t.Errorf("got %v", got)
		}
		old, err := updateGroup(t, boss, "past", "Past 2", nil, i32(3), true)
		check(t, err)
		if old.Semester != "fall-2019" || old.Name != "Past 2" || old.GetCapacity() != 3 {
			t.Errorf("an old semester's group: got %v", old)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_group WHERE "updatedAt" > now() - interval '1 hour'`); n != 2 {
			t.Errorf("%d groups were stamped, want the 2 that changed", n)
		}
	})

	t.Run("refuses a rename to another group's name, keeps its own, and says when the group is not there", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		hive, err := createGroup(t, boss, "Hive", nil, nil, true)
		check(t, err)
		_, err = createGroup(t, boss, "Comb", nil, nil, true)
		check(t, err)

		_, err = updateGroup(t, boss, hive.Id, "COMB", nil, nil, true)
		rpctest.Refused(t, "rename onto another", err, connect.CodeAlreadyExists, "A kin group already has that name this semester.")
		if _, err := updateGroup(t, boss, hive.Id, "HIVE", nil, nil, true); err != nil {
			t.Errorf("a change of letter case on its own name: %v", err)
		}
		_, err = updateGroup(t, boss, "nope", "Nope", nil, nil, true)
		rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Kin group not found.")
	})

	t.Run("deleteGroup says when the group is not there", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "boss")
		rpctest.Refused(t, "deleteGroup", deleteGroup(t, boss, "nope"), connect.CodeNotFound, "Kin group not found.")
	})
}

func TestKinGroupFlow(t *testing.T) {
	r := newRig(t)
	boss := r.officer(t, "officer")
	mentorC := r.member(t, "mentor", "mentor")
	aC := r.member(t, "mentee-a", "mentee-a")
	bC := r.member(t, "mentee-b", "mentee-b")
	var honeycomb string

	t.Run("runs signup, join, capacity, standings, group award, and leave", func(t *testing.T) {
		created, err := createGroup(t, boss, "Honeycomb", str(""), i32(2), true)
		check(t, err)
		honeycomb = created.Id
		if created.Year != r.year || created.Semester != r.term || created.Description != nil {
			t.Errorf("created %v, want this year and semester and no description", created)
		}

		_, err = join(t, aC, honeycomb)
		rpctest.Refused(t, "join before signup", err, connect.CodeInvalidArgument, "Sign up as a mentor or mentee first.")
		for _, s := range []struct {
			c    client
			role buzzv1.MentorshipRole
		}{{mentorC, mentor}, {aC, mentee}, {bC, mentee}} {
			_, err := express(t, s.c, s.role, nil)
			check(t, err)
		}
		_, err = join(t, mentorC, honeycomb)
		check(t, err)
		_, err = join(t, aC, honeycomb)
		check(t, err)
		_, err = join(t, bC, honeycomb)
		rpctest.Refused(t, "join a full group", err, connect.CodeInvalidArgument, "That group is full.")

		var ids []string
		for _, m := range myGroup(t, aC).Members {
			ids = append(ids, m.UserId)
		}
		if strings.Join(ids, ",") != "mentor,mentee-a" {
			t.Errorf("the group's members are %v", ids)
		}

		award, err := call(t, boss.AwardGroupPoints, &buzzv1.MentorshipServiceAwardGroupPointsRequest{GroupId: honeycomb, Points: 5})
		check(t, err)
		if award.Awarded != 2 {
			t.Errorf("awarded %d, want 2", award.Awarded)
		}

		var listed *buzzv1.KinGroupSummary
		for _, g := range groups(t, bC, nil) {
			if g.Id == honeycomb {
				listed = g
			}
		}
		if listed == nil || listed.MemberCount != 2 || listed.Points != 10 || strings.Join(listed.Mentors, ",") != "mentor" {
			t.Errorf("standings: got %v, want 2 members, 10 points, mentor", listed)
		}

		_, err = leave(t, aC)
		check(t, err)
		after := mine(t, aC)
		if after.Status != interested || after.GroupId != nil || after.Points != 5 {
			t.Errorf("after leaving: got %v, want interested, no group, 5 points", after)
		}
		if _, err := join(t, bC, honeycomb); err != nil {
			t.Errorf("the seat that opened: %v", err)
		}
	})

	t.Run("lets an officer seat someone in an invite-only group", func(t *testing.T) {
		closed, err := createGroup(t, boss, "Invite", nil, nil, false)
		check(t, err)
		_, err = join(t, aC, closed.Id)
		rpctest.Refused(t, "join invite-only", err, connect.CodeInvalidArgument, "That group is invite-only. Ask an officer to place you.")

		_, err = assign(t, boss, "mentee-a", &closed.Id)
		check(t, err)
		got := mine(t, aC)
		if got.GetGroupId() != closed.Id || got.Status != enrolled {
			t.Errorf("got %v, want seated in the invite-only group and enrolled", got)
		}
	})

	t.Run("rejects a duplicate group name in the same semester", func(t *testing.T) {
		_, err := createGroup(t, boss, "honeycomb", nil, nil, true)
		rpctest.Refused(t, "createGroup", err, connect.CodeAlreadyExists, "A kin group already has that name this semester.")
	})

	t.Run("keeps groups per semester and points per school year", func(t *testing.T) {
		otherTerm := "fall-" + r.year[:4]
		if strings.HasPrefix(r.term, "fall") {
			otherTerm = "spring-" + r.year[5:]
		}
		r.group(t, "past", "Other term", otherTerm, nil, true)
		r.seat(t, "officer", otherTerm, "past", 0)

		for _, g := range groups(t, boss, nil) {
			if g.Id == "past" {
				t.Error("this semester's list holds another semester's group")
			}
		}
		found := false
		for _, g := range groups(t, boss, &otherTerm) {
			found = found || g.Id == "past"
		}
		if !found {
			t.Error("the other semester's list has not got its group")
		}
		if !strings.Contains(strings.Join(semesters(t, boss), ","), otherTerm) {
			t.Errorf("semesters %v lack %s", semesters(t, boss), otherTerm)
		}
		before := mine(t, mentorC)
		if before.Year != r.year || before.Points <= 0 {
			t.Errorf("got %v, want this year's signup with points", before)
		}
	})

	t.Run("starts a new school year from scratch", func(t *testing.T) {
		r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, points, "updatedAt") VALUES ('mentor', '2019-2020', 'mentor', 'enrolled', 40, now())`)
		var points int32 = -1
		for _, row := range roster(t, boss, str("spring-2020")) {
			if row.UserId == "mentor" {
				points = row.Points
			}
		}
		if points != 40 {
			t.Errorf("history shows %d points, want 40", points)
		}
		if got := mine(t, mentorC); got.Year != r.year {
			t.Errorf("this year's signup is %s, want %s", got.Year, r.year)
		}
	})

	t.Run("returns deleted group members to signed up", func(t *testing.T) {
		check(t, deleteGroup(t, boss, honeycomb))
		got := mine(t, bC)
		if got.Status != interested || got.GroupId != nil {
			t.Errorf("got %v, want interested and no group", got)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_group WHERE id = $1`, honeycomb); n != 0 {
			t.Error("the group is still there")
		}
		if got.Points != 0 {
			t.Errorf("points %d, want the year's total kept (0 here)", got.Points)
		}
	})
}

func TestDeleteGroupAcrossSemesters(t *testing.T) {
	// ports: "deleteGroup across semesters"
	t.Run("keeps enrollment for someone still seated in another semester of the year, and resets the rest", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "officer")
		const year = "2031-2032"
		for _, id := range []string{"both", "fall-only"} {
			r.member(t, id, id)
			r.exec(t, `INSERT INTO buzz_mentorship_enrollment ("userId", year, role, status, points, "enrolledAt", "updatedAt") VALUES ($1, $2, 'mentee', 'enrolled', 8, now(), now())`, id, year)
		}
		r.group(t, "fall", "Del fall", "fall-2031", nil, true)
		r.group(t, "spring", "Del spring", "spring-2032", nil, true)
		r.seat(t, "both", "fall-2031", "fall", 3)
		r.seat(t, "both", "spring-2032", "spring", 4)
		r.seat(t, "fall-only", "fall-2031", "fall", 5)

		check(t, deleteGroup(t, boss, "fall"))
		status := func(id string) (string, bool, int) {
			var s string
			var cleared bool
			var points int
			check(t, r.pool.QueryRow(t.Context(),
				`SELECT status, "enrolledAt" IS NULL, points FROM buzz_mentorship_enrollment WHERE "userId" = $1 AND year = $2`, id, year).Scan(&s, &cleared, &points))
			return s, cleared, points
		}
		if s, cleared, p := status("both"); s != "enrolled" || cleared || p != 8 {
			t.Errorf("both: %s, enrolledAt cleared %v, %d points; want enrolled, kept, 8", s, cleared, p)
		}
		if s, cleared, p := status("fall-only"); s != "interested" || !cleared || p != 8 {
			t.Errorf("fall-only: %s, enrolledAt cleared %v, %d points; want interested, cleared, 8", s, cleared, p)
		}
		// The spring group and both's seat in it are untouched, and the fall seats are gone.
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_membership`); n != 1 {
			t.Errorf("%d seats left, want both's spring seat", n)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_group`); n != 1 {
			t.Errorf("%d groups left, want the spring one", n)
		}
	})

	t.Run("answers the group's id, and changes nothing for a group nobody sits in", func(t *testing.T) {
		r := newRig(t)
		boss := r.officer(t, "officer")
		r.member(t, "ada", "Ada")
		r.signedUp(t, "ada", "mentee", "enrolled", 2)
		r.group(t, "empty", "Empty", r.term, nil, true)
		r.group(t, "other", "Other", r.term, nil, true)
		r.seat(t, "ada", r.term, "other", 2)

		res, err := call(t, boss.DeleteGroup, &buzzv1.MentorshipServiceDeleteGroupRequest{Id: "empty"})
		check(t, err)
		if res.Id != "empty" {
			t.Errorf("answered %q", res.Id)
		}
		if row := r.must(t, "ada"); row.Status != "enrolled" || r.seated(t, "ada") != "other" {
			t.Errorf("ada %+v seated in %q", row, r.seated(t, "ada"))
		}
	})
}

func TestCarryForwardGroups(t *testing.T) {
	// Fall 2031 asks for spring 2031.
	now := time.Date(2031, 10, 15, 16, 0, 0, 0, time.UTC)
	const from, to = "spring-2031", "fall-2031"

	seedLastSemester := func(t *testing.T, r rig) {
		t.Helper()
		r.group(t, "alpha", "Alpha", from, i32(8), false)
		r.exec(t, `UPDATE buzz_kin_group SET description = 'Meets Tuesdays' WHERE id = 'alpha'`)
		r.group(t, "beta", "Beta", from, nil, true)
	}
	carryRows := func(t *testing.T, r rig) []auditRow { return r.audit(t, "kin_group.carry_forward") }

	t.Run("copies name, description, seats and openness, and seats nobody", func(t *testing.T) {
		r := newRigAt(t, now)
		boss := r.officer(t, "officer")
		r.member(t, "member", "member")
		seedLastSemester(t, r)
		r.seat(t, "member", from, "alpha", 0)

		got, err := carry(t, boss)
		check(t, err)
		if got.From != from || got.To != to || got.Created != 2 || got.Skipped != 0 {
			t.Errorf("got %v, want spring-2031 to fall-2031, 2 created, 0 skipped", got)
		}
		copied := r.groupRows(t, to)
		if len(copied) != 2 {
			t.Fatalf("%d groups copied, want 2", len(copied))
		}
		alpha, beta := copied[0], copied[1]
		if alpha.Name != "Alpha" || alpha.GetDescription() != "Meets Tuesdays" || alpha.GetCapacity() != 8 || alpha.IsOpen || alpha.Year != "2031-2032" || !alpha.Stamped {
			t.Errorf("alpha: %+v", alpha)
		}
		if beta.Name != "Beta" || beta.Description != nil || beta.Capacity != nil || !beta.IsOpen || beta.Year != "2031-2032" || !beta.Stamped {
			t.Errorf("beta: %+v", beta)
		}
		// Members are not moved: nobody sits in a copied group.
		if n := r.count(t, `SELECT count(*) FROM buzz_kin_membership WHERE "groupId" = ANY($1)`, []string{alpha.ID, beta.ID}); n != 0 {
			t.Errorf("%d seats in the copies, want none", n)
		}
		// Last semester is left as history.
		if n := len(r.groupRows(t, from)); n != 2 || r.count(t, `SELECT count(*) FROM buzz_kin_membership WHERE semester = $1`, from) != 1 {
			t.Errorf("last semester has %d groups, want 2 with the seat", n)
		}
		rows := carryRows(t, r)
		if len(rows) != 1 {
			t.Fatalf("%d audit rows, want 1", len(rows))
		}
		wantAfter := map[string]any{"from": from, "to": to, "created": float64(2), "skipped": float64(0)}
		a := rows[0]
		if a.ActorID != "officer" || a.TargetType != "kin_group" || a.TargetID != nil || a.TargetLabel == nil || *a.TargetLabel != to || a.Before != nil || !equalJSON(a.After, wantAfter) {
			t.Errorf("audit row %+v, want officer, kin_group, label %s, after %v", a, to, wantAfter)
		}
	})

	t.Run("does nothing the second time, and says what it skipped", func(t *testing.T) {
		r := newRigAt(t, now)
		boss := r.officer(t, "officer")
		seedLastSemester(t, r)
		first, err := carry(t, boss)
		check(t, err)
		second, err := carry(t, boss)
		check(t, err)
		if first.Created != 2 {
			t.Errorf("first: %v", first)
		}
		if second.From != from || second.To != to || second.Created != 0 || second.Skipped != 2 {
			t.Errorf("second: got %v, want 0 created, 2 skipped", second)
		}
		if n := len(r.groupRows(t, to)); n != 2 {
			t.Errorf("%d groups, want 2", n)
		}
		// Only the call that created something is in the log.
		if n := len(carryRows(t, r)); n != 1 {
			t.Errorf("%d audit rows, want 1", n)
		}
	})

	t.Run("leaves a group alone when its name is already here, in any letter case", func(t *testing.T) {
		r := newRigAt(t, now)
		boss := r.officer(t, "officer")
		seedLastSemester(t, r)
		r.group(t, "mine", "ALPHA", to, i32(3), true)
		r.exec(t, `UPDATE buzz_kin_group SET description = 'Made by hand' WHERE id = 'mine'`)

		got, err := carry(t, boss)
		check(t, err)
		if got.Created != 1 || got.Skipped != 1 {
			t.Errorf("got %v, want 1 created, 1 skipped", got)
		}
		rows := r.groupRows(t, to)
		if len(rows) != 2 {
			t.Fatalf("%d groups, want 2", len(rows))
		}
		for _, g := range rows {
			if g.ID == "mine" && (g.GetDescription() != "Made by hand" || g.GetCapacity() != 3 || g.Name != "ALPHA") {
				t.Errorf("the group made by hand was changed: %+v", g)
			}
		}
	})

	t.Run("survives a double submit: two simultaneous calls create each group once", func(t *testing.T) {
		r := newRigAt(t, now)
		boss := r.officer(t, "officer")
		seedLastSemester(t, r)

		var wg sync.WaitGroup
		results := make([]*buzzv1.MentorshipServiceCarryForwardGroupsResponse, 2)
		errs := make([]error, 2)
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i], errs[i] = call(t, boss.CarryForwardGroups, &buzzv1.MentorshipServiceCarryForwardGroupsRequest{})
			}()
		}
		wg.Wait()
		check(t, errs[0])
		check(t, errs[1])
		one, two := results[0], results[1]
		if one.Created+two.Created != 2 || one.Created+one.Skipped != 2 || two.Created+two.Skipped != 2 {
			t.Errorf("got %v and %v, want 2 created between them and 2 considered by each", one, two)
		}
		var names []string
		for _, g := range r.groupRows(t, to) {
			names = append(names, g.Name)
		}
		if strings.Join(names, ",") != "Alpha,Beta" {
			t.Errorf("groups %v, want Alpha and Beta once each", names)
		}
		if n := len(carryRows(t, r)); n != 1 {
			t.Errorf("%d audit rows, want 1", n)
		}
	})

	// The rows go in by lower(name), the unique index's key, so calls at once take
	// the keys in one order. Names that sort one way by their letters and another
	// by their case are the ones an order by name could have put apart.
	t.Run("copies names of mixed letter case once each, whichever of several calls at once gets them", func(t *testing.T) {
		r := newRigAt(t, now)
		boss := r.officer(t, "officer")
		for i, name := range []string{"Zeta", "alpha", "Mid", "beta", "Omega"} {
			r.group(t, fmt.Sprintf("src-%d", i), name, from, nil, true)
		}
		const calls = 6
		var wg sync.WaitGroup
		results := make([]*buzzv1.MentorshipServiceCarryForwardGroupsResponse, calls)
		errs := make([]error, calls)
		for i := range calls {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i], errs[i] = call(t, boss.CarryForwardGroups, &buzzv1.MentorshipServiceCarryForwardGroupsRequest{})
			}()
		}
		wg.Wait()
		created := int32(0)
		for i := range calls {
			check(t, errs[i])
			created += results[i].Created
			if results[i].Created+results[i].Skipped != 5 {
				t.Errorf("call %d considered %d groups, want 5", i, results[i].Created+results[i].Skipped)
			}
		}
		if created != 5 || len(r.groupRows(t, to)) != 5 || len(carryRows(t, r)) != 1 {
			t.Errorf("%d created, %d groups, %d audit rows; want 5, 5, 1", created, len(r.groupRows(t, to)), len(carryRows(t, r)))
		}
		if log := r.srv.Log.String(); strings.Contains(log, "deadlock") {
			t.Errorf("a call deadlocked:\n%s", log)
		}
	})

	t.Run("has nothing to copy when last semester had no groups", func(t *testing.T) {
		r := newRigAt(t, now)
		boss := r.officer(t, "officer")
		got, err := carry(t, boss)
		check(t, err)
		if got.From != from || got.To != to || got.Created != 0 || got.Skipped != 0 {
			t.Errorf("got %v", got)
		}
		if n := len(carryRows(t, r)); n != 0 {
			t.Errorf("%d audit rows, want none", n)
		}
	})

	t.Run("is for officers only", func(t *testing.T) {
		r := newRigAt(t, now)
		seedLastSemester(t, r)
		member := r.member(t, "member", "member")
		_, err := carry(t, member)
		rpctest.Refused(t, "member", err, connect.CodePermissionDenied, officerRefusal)
		anonymous := buzzv1connect.NewMentorshipServiceClient(http.DefaultClient, r.srv.URL)
		_, err = carry(t, anonymous)
		rpctest.Refused(t, "signed out", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		if n := len(r.groupRows(t, to)); n != 0 {
			t.Errorf("%d groups were made", n)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log`); n != 0 {
			t.Errorf("%d audit rows", n)
		}
	})
}

func (g groupRow) GetDescription() string {
	if g.Description == nil {
		return ""
	}
	return *g.Description
}

func (g groupRow) GetCapacity() int32 {
	if g.Capacity == nil {
		return 0
	}
	return *g.Capacity
}
