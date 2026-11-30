// ports: tests/api/admin-actions.test.ts (describe "member.revokeSessions",
// "member.setRole")
// ports: tests/integration/member-profile.integration.test.ts (the officer
// cases of "member profile")
package member

import (
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

// session gives a user an unexpired session with the token.
func (r rig) session(t *testing.T, user, token string) {
	t.Helper()
	r.exec(t, `INSERT INTO buzz_session ("sessionToken", "userId", expires) VALUES ($1, $2, now() + interval '1 day')`, token, user)
}

func revoke(c buzzv1connect.MemberServiceClient, t *testing.T, id string) (*buzzv1.MemberServiceRevokeSessionsResponse, error) {
	t.Helper()
	res, err := c.RevokeSessions(t.Context(), connect.NewRequest(&buzzv1.MemberServiceRevokeSessionsRequest{UserId: id}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestMemberRevokeSessions(t *testing.T) {
	t.Run("reports how many sessions it actually dropped", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.user(t, "target", nil, "MEMBER")
		r.session(t, "target", "a")
		r.session(t, "target", "b")
		r.session(t, "member", "keep")

		res, err := revoke(r.officer(), t, "target")
		if err != nil || !res.Success || res.Revoked != 2 {
			t.Fatalf("got %v, %v, want success and 2 revoked", res, err)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_session WHERE "userId" = 'target'`); n != 0 {
			t.Errorf("%d sessions of the target are left", n)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_session WHERE "userId" = 'member'`); n != 1 {
			t.Errorf("another member's sessions: %d, want the 1 they had", n)
		}
	})

	t.Run("succeeds with a zero count when there was nothing to revoke", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "target", nil, "MEMBER")
		for _, id := range []string{"target", "nobody-at-all"} {
			res, err := revoke(r.officer(), t, id)
			if err != nil || !res.Success || res.Revoked != 0 {
				t.Errorf("revoke %s = %v, %v, want success and 0", id, res, err)
			}
		}
	})

	t.Run("refuses a MEMBER session before deleting anything", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.session(t, "officer", "o")
		_, err := revoke(r.member(), t, "officer")
		rpctest.Refused(t, "revoke", err, connect.CodePermissionDenied, "Officer access required.")
		_, err = revoke(r.anonymous(), t, "officer")
		rpctest.Refused(t, "revoke, signed out", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		if n := r.count(t, `SELECT count(*) FROM buzz_session`); n != 1 {
			t.Errorf("%d sessions left, want the 1 there was", n)
		}
	})

	t.Run("lets a super admin revoke sessions", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.session(t, "member", "a")
		res, err := revoke(r.super(), t, "member")
		if err != nil || res.Revoked != 1 {
			t.Errorf("got %v, %v, want 1 revoked", res, err)
		}
	})

	t.Run("lets an officer revoke a member's sessions and another officer's", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.user(t, "officer-2", nil, "ADMIN")
		r.session(t, "member", "a")
		r.session(t, "officer-2", "b")
		for _, id := range []string{"member", "officer-2"} {
			if res, err := revoke(r.officer(), t, id); err != nil || res.Revoked != 1 {
				t.Errorf("revoke %s = %v, %v, want 1 revoked", id, res, err)
			}
		}
	})

	t.Run("refuses an officer who tries to edit a super admin", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.session(t, "super", "s1")
		r.session(t, "super", "s2")
		_, err := revoke(r.officer(), t, "super")
		rpctest.Refused(t, "revoke", err, connect.CodePermissionDenied, "Only a super admin can edit a super admin.")
		if n := r.count(t, `SELECT count(*) FROM buzz_session WHERE "userId" = 'super'`); n != 2 {
			t.Errorf("the super admin has %d sessions, want the 2 they had", n)
		}
	})

	t.Run("lets a super admin revoke another super admin", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.user(t, "super-2", nil, "SUPER_ADMIN")
		r.session(t, "super-2", "a")
		if res, err := revoke(r.super(), t, "super-2"); err != nil || res.Revoked != 1 {
			t.Errorf("got %v, %v, want 1 revoked", res, err)
		}
	})

	t.Run("logs the revoke with how many sessions it dropped", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.session(t, "member", "a")
		r.session(t, "member", "b")
		if _, err := revoke(r.officer(), t, "member"); err != nil {
			t.Fatal(err)
		}
		got := r.audits(t)
		if len(got) != 1 {
			t.Fatalf("%d audit rows, want 1", len(got))
		}
		x := got[0]
		if x.actor != "officer" || x.action != "member.revoke_sessions" || x.targetType != "member" || x.targetID != "member" || x.targetLabel != "member@gatech.edu" {
			t.Errorf("row = %+v, want officer's member.revoke_sessions of member, labelled with their email", x)
		}
		if x.before != nil || fmt.Sprint(x.after) != "map[sessions:2]" {
			t.Errorf("before %v after %v, want no before and 2 sessions", x.before, x.after)
		}
	})

	t.Run("logs a revoke that dropped nothing from a member, and nothing for an id that matches no one", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		if _, err := revoke(r.officer(), t, "member"); err != nil {
			t.Fatal(err)
		}
		if _, err := revoke(r.officer(), t, "nobody-at-all"); err != nil {
			t.Fatal(err)
		}
		got := r.audits(t)
		if len(got) != 1 || got[0].targetID != "member" || fmt.Sprint(got[0].after) != "map[sessions:0]" {
			t.Errorf("audit rows = %+v, want the one for member with 0 sessions", got)
		}
	})

	t.Run("logs nothing for a refused revoke", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.session(t, "super", "s")
		_, _ = revoke(r.officer(), t, "super")
		_, _ = revoke(r.member(), t, "member")
		_, _ = revoke(r.anonymous(), t, "member")
		if got := r.audits(t); len(got) != 0 {
			t.Errorf("audit rows = %+v, want none", got)
		}
	})

	// The row and the revoke commit or roll back together: a revoke that cannot be
	// logged drops nothing.
	t.Run("drops no session when the audit row cannot be written", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.session(t, "member", "a")
		r.exec(t, `ALTER TABLE buzz_audit_log RENAME TO buzz_audit_log_away`)
		if _, err := revoke(r.officer(), t, "member"); err == nil {
			t.Fatal("the revoke succeeded with nowhere to log it")
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_session WHERE "userId" = 'member'`); n != 1 {
			t.Errorf("%d sessions left, want the 1 there was: the revoke was not rolled back", n)
		}
	})

	t.Run("refuses an empty user id", func(t *testing.T) {
		r := newRig(t)
		got := r.srv.Post(t, buzzv1connect.MemberServiceRevokeSessionsProcedure, "officer", "ADMIN", `{"userId": ""}`)
		if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
			t.Errorf("got %d %v, want 400 invalid_argument", got.Status, got.Body)
		}
	})
}

type auditRow struct {
	actor, action, targetType, targetID, targetLabel string
	before, after                                    map[string]any
}

// audits is every audit row in the order it was written.
func (r rig) audits(t *testing.T) []auditRow {
	t.Helper()
	rows, err := r.pool.Query(t.Context(), `SELECT "actorId", action, "targetType", coalesce("targetId", ''), coalesce("targetLabel", ''), before, after
		FROM buzz_audit_log ORDER BY at, id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var x auditRow
		if err := rows.Scan(&x.actor, &x.action, &x.targetType, &x.targetID, &x.targetLabel, &x.before, &x.after); err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	return out
}

func (r rig) role(t *testing.T, id string) string {
	t.Helper()
	var role string
	if err := r.pool.QueryRow(t.Context(), `SELECT role FROM buzz_user WHERE id = $1`, id).Scan(&role); err != nil {
		t.Fatal(err)
	}
	return role
}

func setRole(t *testing.T, c buzzv1connect.MemberServiceClient, id string, role buzzv1.Role) (*buzzv1.MemberServiceSetRoleResponse, error) {
	t.Helper()
	res, err := c.SetRole(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetRoleRequest{UserId: id, Role: role}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestMemberSetRole(t *testing.T) {
	t.Run("promotes a member to ADMIN", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		res, err := setRole(t, r.super(), "member", buzzv1.Role_ROLE_ADMIN)
		if err != nil || !res.Success || res.Role != buzzv1.Role_ROLE_ADMIN {
			t.Fatalf("got %v, %v, want success as ADMIN", res, err)
		}
		if got := r.role(t, "member"); got != "ADMIN" {
			t.Errorf("stored role = %s, want ADMIN", got)
		}
	})

	t.Run("logs the change with the role it replaced", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		if _, err := setRole(t, r.super(), "member", buzzv1.Role_ROLE_ADMIN); err != nil {
			t.Fatal(err)
		}
		got := r.audits(t)
		if len(got) != 1 {
			t.Fatalf("%d audit rows, want 1", len(got))
		}
		x := got[0]
		if x.actor != "super" || x.action != "member.set_role" || x.targetType != "member" || x.targetID != "member" || x.targetLabel != "member@gatech.edu" {
			t.Errorf("row = %+v, want super's member.set_role of member, labelled with their email", x)
		}
		if fmt.Sprint(x.before) != "map[role:MEMBER]" || fmt.Sprint(x.after) != "map[role:ADMIN]" {
			t.Errorf("before %v after %v, want MEMBER then ADMIN", x.before, x.after)
		}
	})

	t.Run("logs nothing when the role does not change", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.user(t, "officer-2", nil, "ADMIN")
		res, err := setRole(t, r.super(), "officer-2", buzzv1.Role_ROLE_ADMIN)
		if err != nil || res.Role != buzzv1.Role_ROLE_ADMIN {
			t.Fatalf("got %v, %v", res, err)
		}
		if got := r.audits(t); len(got) != 0 {
			t.Errorf("audit rows = %+v, want none", got)
		}
	})

	t.Run("demotes an officer to MEMBER", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		res, err := setRole(t, r.super(), "officer", buzzv1.Role_ROLE_MEMBER)
		if err != nil || res.Role != buzzv1.Role_ROLE_MEMBER || r.role(t, "officer") != "MEMBER" {
			t.Errorf("got %v, %v, role %s, want MEMBER", res, err, r.role(t, "officer"))
		}
	})

	t.Run("can assign SUPER_ADMIN", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		res, err := setRole(t, r.super(), "officer", buzzv1.Role_ROLE_SUPER_ADMIN)
		if err != nil || res.Role != buzzv1.Role_ROLE_SUPER_ADMIN || r.role(t, "officer") != "SUPER_ADMIN" {
			t.Errorf("got %v, %v, role %s, want SUPER_ADMIN", res, err, r.role(t, "officer"))
		}
	})

	t.Run("lets a super admin step another super admin down", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.user(t, "super-2", nil, "SUPER_ADMIN")
		if _, err := setRole(t, r.super(), "super-2", buzzv1.Role_ROLE_ADMIN); err != nil || r.role(t, "super-2") != "ADMIN" {
			t.Errorf("err %v, role %s, want ADMIN", err, r.role(t, "super-2"))
		}
	})

	// The only super admin could otherwise lock everyone out of role changes
	// with one confirm.
	t.Run("refuses a super admin demoting themself before writing", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		for _, role := range []buzzv1.Role{buzzv1.Role_ROLE_ADMIN, buzzv1.Role_ROLE_MEMBER} {
			_, err := setRole(t, r.super(), "super", role)
			rpctest.Refused(t, "demoting themself", err, connect.CodeInvalidArgument, "Ask another super admin to change your role.")
		}
		if got := r.role(t, "super"); got != "SUPER_ADMIN" {
			t.Errorf("role = %s, want SUPER_ADMIN", got)
		}
		if got := r.audits(t); len(got) != 0 {
			t.Errorf("audit rows = %+v, want none", got)
		}
	})

	// The procedure the port replaces lets a super admin save the role they
	// already have: it changes nothing and logs nothing.
	t.Run("lets a super admin save the role they already have", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		res, err := setRole(t, r.super(), "super", buzzv1.Role_ROLE_SUPER_ADMIN)
		if err != nil || res.Role != buzzv1.Role_ROLE_SUPER_ADMIN {
			t.Errorf("got %v, %v", res, err)
		}
		if got := r.audits(t); len(got) != 0 {
			t.Errorf("audit rows = %+v, want none", got)
		}
	})

	t.Run("404s when the user row is missing", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		_, err := setRole(t, r.super(), "missing", buzzv1.Role_ROLE_ADMIN)
		rpctest.Refused(t, "setRole", err, connect.CodeNotFound, "Member not found.")
		if got := r.audits(t); len(got) != 0 {
			t.Errorf("audit rows = %+v, want none", got)
		}
	})

	t.Run("refuses an ADMIN before writing", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		_, err := setRole(t, r.officer(), "member", buzzv1.Role_ROLE_ADMIN)
		rpctest.Refused(t, "setRole", err, connect.CodePermissionDenied, "Super admin access required.")
		// Nor may an officer demote a super admin.
		_, err = setRole(t, r.officer(), "super", buzzv1.Role_ROLE_MEMBER)
		rpctest.Refused(t, "setRole on a super admin", err, connect.CodePermissionDenied, "Super admin access required.")
		if r.role(t, "member") != "MEMBER" || r.role(t, "super") != "SUPER_ADMIN" {
			t.Errorf("roles moved: member %s, super %s", r.role(t, "member"), r.role(t, "super"))
		}
	})

	t.Run("refuses a MEMBER before writing", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.user(t, "other", nil, "MEMBER")
		_, err := setRole(t, r.member(), "other", buzzv1.Role_ROLE_ADMIN)
		rpctest.Refused(t, "setRole", err, connect.CodePermissionDenied, "Super admin access required.")
		// Nor does a member promote themself.
		_, err = setRole(t, r.member(), "member", buzzv1.Role_ROLE_SUPER_ADMIN)
		rpctest.Refused(t, "a member promoting themself", err, connect.CodePermissionDenied, "Super admin access required.")
		_, err = setRole(t, r.anonymous(), "other", buzzv1.Role_ROLE_ADMIN)
		rpctest.Refused(t, "setRole, signed out", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		if r.role(t, "other") != "MEMBER" || r.role(t, "member") != "MEMBER" {
			t.Error("a refused call moved a role")
		}
	})

	// The access interceptor read the caller's role before the transaction
	// started. rpctest's callers say what the header says, whatever the row says,
	// which is that caller one request after a demotion.
	t.Run("refuses a caller whose row says they are no longer a super admin", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.exec(t, `UPDATE buzz_user SET role = 'ADMIN' WHERE id = 'super'`)
		_, err := setRole(t, r.super(), "member", buzzv1.Role_ROLE_ADMIN)
		rpctest.Refused(t, "setRole", err, connect.CodePermissionDenied, "Super admin access required.")
		// Nor does a caller whose row is gone.
		r.exec(t, `DELETE FROM buzz_user WHERE id = 'super'`)
		_, err = setRole(t, r.super(), "member", buzzv1.Role_ROLE_ADMIN)
		rpctest.Refused(t, "setRole by a deleted caller", err, connect.CodePermissionDenied, "Super admin access required.")
		if r.role(t, "member") != "MEMBER" {
			t.Errorf("a refused call moved the role to %s", r.role(t, "member"))
		}
		if got := r.audits(t); len(got) != 0 {
			t.Errorf("audit rows = %+v, want none", got)
		}
	})

	// Without the caller's lock both transactions pass the check and each demotes
	// the other, which leaves nobody who can change a role. Locked in id order,
	// the second waits for the first and finds itself demoted.
	t.Run("leaves a super admin when two demote each other at once", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "s-a", nil, "SUPER_ADMIN")
		r.user(t, "s-b", nil, "SUPER_ADMIN")
		for round := range 20 {
			r.exec(t, `UPDATE buzz_user SET role = 'SUPER_ADMIN' WHERE id IN ('s-a', 's-b')`)
			r.exec(t, `DELETE FROM buzz_audit_log`)
			start := make(chan struct{})
			errs := make([]error, 2)
			var wg sync.WaitGroup
			for i, c := range []struct{ caller, target string }{{"s-a", "s-b"}, {"s-b", "s-a"}} {
				wg.Go(func() {
					<-start
					_, errs[i] = setRole(t, r.as(c.caller, "SUPER_ADMIN"), c.target, buzzv1.Role_ROLE_MEMBER)
				})
			}
			close(start)
			wg.Wait()

			if n := r.count(t, `SELECT count(*) FROM buzz_user WHERE role = 'SUPER_ADMIN'`); n != 1 {
				t.Fatalf("round %d: %d super admins are left (%v, %v), want 1", round, n, errs[0], errs[1])
			}
			if (errs[0] == nil) == (errs[1] == nil) {
				t.Fatalf("round %d: errors %v and %v, want exactly one demotion to succeed", round, errs[0], errs[1])
			}
			for _, err := range errs {
				if err != nil {
					rpctest.Refused(t, "the second demotion", err, connect.CodePermissionDenied, "Super admin access required.")
				}
			}
			if got := r.audits(t); len(got) != 1 {
				t.Fatalf("round %d: %d audit rows, want 1", round, len(got))
			}
		}
	})

	t.Run("refuses a role that is not one of the three", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		for name, body := range map[string]string{
			"an unknown name": `{"userId": "member", "role": "ROLE_BOSS"}`,
			"unspecified":     `{"userId": "member", "role": "ROLE_UNSPECIFIED"}`,
			"no role":         `{"userId": "member"}`,
			"zero":            `{"userId": "member", "role": 0}`,
			"an unknown code": `{"userId": "member", "role": 9}`,
			"no user":         `{"role": "ROLE_ADMIN"}`,
		} {
			got := r.srv.Post(t, buzzv1connect.MemberServiceSetRoleProcedure, "super", "SUPER_ADMIN", body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", name, got.Status, got.Body)
			}
		}
		if r.role(t, "member") != "MEMBER" {
			t.Errorf("a refused call moved the role to %s", r.role(t, "member"))
		}
	})

	// Locked so the logged "before" is the role this change replaces, not one a
	// concurrent change has already moved: the second row's before is the first's
	// after.
	t.Run("logs each change against the role the one before it left", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.user(t, "target", nil, "MEMBER")
		for range 20 {
			r.exec(t, `UPDATE buzz_user SET role = 'MEMBER' WHERE id = 'target'`)
			r.exec(t, `DELETE FROM buzz_audit_log`)
			var wg sync.WaitGroup
			for _, role := range []buzzv1.Role{buzzv1.Role_ROLE_ADMIN, buzzv1.Role_ROLE_SUPER_ADMIN} {
				wg.Go(func() {
					if _, err := setRole(t, r.super(), "target", role); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			got := r.audits(t)
			if len(got) != 2 {
				t.Fatalf("%d audit rows, want 2", len(got))
			}
			first := slices.IndexFunc(got, func(x auditRow) bool { return x.before["role"] == "MEMBER" })
			if first < 0 || got[1-first].before["role"] != got[first].after["role"] {
				t.Fatalf("the rows do not chain, MEMBER then the first's role: %+v", got)
			}
		}
	})
}

func years(t *testing.T, c buzzv1connect.MemberServiceClient, ids ...string) map[string]int32 {
	t.Helper()
	res, err := c.GraduationYears(t.Context(), connect.NewRequest(&buzzv1.MemberServiceGraduationYearsRequest{UserIds: ids}))
	return must(t, res, err).Years
}

func setYear(c buzzv1connect.MemberServiceClient, t *testing.T, id string, year *int32) error {
	t.Helper()
	_, err := c.SetGraduationYear(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetGraduationYearRequest{UserId: id, GraduationYear: year}))
	return err
}

func TestMemberGraduationYearsByOfficer(t *testing.T) {
	t.Run("lets an officer edit any member's year and logs it", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.user(t, "other", nil, "MEMBER")
		staff := r.officer()

		if err := setYear(staff, t, "other", ptr(int32(2027))); err != nil {
			t.Fatal(err)
		}
		got := years(t, staff, "other", "member")
		if got["other"] != 2027 {
			t.Errorf("other's year = %d, want 2027", got["other"])
		}
		if _, has := got["member"]; has {
			t.Error("a member with no year is in the answer")
		}

		for _, y := range []*int32{ptr(int32(2028)), ptr(int32(2028)), nil} {
			if err := setYear(staff, t, "other", y); err != nil {
				t.Fatal(err)
			}
		}
		// The same year again changes nothing and logs nothing.
		rows := r.audits(t)
		var seen []string
		for _, x := range rows {
			seen = append(seen, fmt.Sprint(x.before["graduationYear"], "->", x.after["graduationYear"]))
		}
		want := []string{"<nil>->2027", "2027->2028", "2028-><nil>"}
		if !slices.Equal(seen, want) {
			t.Errorf("audit changes = %v, want %v", seen, want)
		}
		x := rows[0]
		if x.actor != "officer" || x.action != "member.set_graduation_year" || x.targetType != "member" || x.targetID != "other" || x.targetLabel != "other@gatech.edu" {
			t.Errorf("row = %+v, want officer's edit of other, labelled with their email", x)
		}
		// Cleared, the row stays and the year is unset.
		if got := years(t, staff, "other"); len(got) != 0 {
			t.Errorf("years after clearing = %v, want none", got)
		}
	})

	t.Run("answers an empty list without asking the database", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.pool.Close()
		got := years(t, r.officer())
		if len(got) != 0 {
			t.Errorf("got %v, want {}", got)
		}
	})

	t.Run("refuses a list over 100 ids, an empty id, and a year outside 2000 to 2100", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		many := `"a"`
		for range 100 {
			many += `, "a"`
		}
		for name, c := range map[string]struct{ proc, body string }{
			"101 ids":     {buzzv1connect.MemberServiceGraduationYearsProcedure, `{"userIds": [` + many + `]}`},
			"an empty id": {buzzv1connect.MemberServiceGraduationYearsProcedure, `{"userIds": [""]}`},
			"1999":        {buzzv1connect.MemberServiceSetGraduationYearProcedure, `{"userId": "member", "graduationYear": 1999}`},
			"2101":        {buzzv1connect.MemberServiceSetGraduationYearProcedure, `{"userId": "member", "graduationYear": 2101}`},
			"2028.5":      {buzzv1connect.MemberServiceSetGraduationYearProcedure, `{"userId": "member", "graduationYear": 2028.5}`},
			"a string":    {buzzv1connect.MemberServiceSetGraduationYearProcedure, `{"userId": "member", "graduationYear": "soon"}`},
			"no user id":  {buzzv1connect.MemberServiceSetGraduationYearProcedure, `{"graduationYear": 2028}`},
		} {
			got := r.srv.Post(t, c.proc, "officer", "ADMIN", c.body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", name, got.Status, got.Body)
			}
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_member_profile`) + len(r.audits(t)); n != 0 {
			t.Errorf("a refused call left %d rows", n)
		}
	})

	t.Run("holds a year outside 2000 to 2100 out of the table too", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		if _, err := r.pool.Exec(t.Context(), `INSERT INTO buzz_member_profile ("userId", "graduationYear") VALUES ('member', 1999)`); err == nil {
			t.Error("the table took 1999")
		}
	})

	t.Run("keeps a member from editing anyone else, or reading the roster's years", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.user(t, "other", nil, "MEMBER")
		err := setYear(r.member(), t, "other", ptr(int32(2030)))
		rpctest.Refused(t, "setGraduationYear", err, connect.CodePermissionDenied, "Officer access required.")
		_, err = r.member().GraduationYears(t.Context(), connect.NewRequest(&buzzv1.MemberServiceGraduationYearsRequest{UserIds: []string{"other"}}))
		rpctest.Refused(t, "graduationYears", err, connect.CodePermissionDenied, "Officer access required.")
		err = setYear(r.officer(), t, "nobody", ptr(int32(2030)))
		rpctest.Refused(t, "setGraduationYear of no one", err, connect.CodeNotFound, "Member not found.")
		if n := r.count(t, `SELECT count(*) FROM buzz_member_profile`) + len(r.audits(t)); n != 0 {
			t.Errorf("refused calls left %d rows", n)
		}
	})

	t.Run("logs the edit in the transaction that makes it", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		// A table the audit row cannot be written to rolls the year back with it.
		r.exec(t, `ALTER TABLE buzz_audit_log RENAME TO buzz_audit_log_away`)
		if err := setYear(r.officer(), t, "member", ptr(int32(2029))); err == nil {
			t.Fatal("the edit succeeded with nowhere to log it")
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_member_profile`); n != 0 {
			t.Errorf("%d profile rows after a failed audit write, want the edit rolled back", n)
		}
	})

	t.Run("reads as unset while the profile table does not exist yet", func(t *testing.T) {
		r := newRig(t)
		r.people(t)
		r.exec(t, `DROP TABLE buzz_member_profile`)
		if got := years(t, r.officer(), "a", "b"); len(got) != 0 {
			t.Errorf("years = %v, want {}", got)
		}
	})
}
