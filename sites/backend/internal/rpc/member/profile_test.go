// ports: tests/integration/member-profile.integration.test.ts (the member
// cases of "member profile", and "member profile before its migration")
package member

import (
	"net/http"
	"testing"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func profile(t *testing.T, c buzzv1connect.MemberServiceClient) *int32 {
	t.Helper()
	res, err := c.Profile(t.Context(), connect.NewRequest(&buzzv1.MemberServiceProfileRequest{}))
	return must(t, res, err).GraduationYear
}

func setProfile(t *testing.T, c buzzv1connect.MemberServiceClient, y *int32) (*buzzv1.MemberServiceSetProfileResponse, error) {
	t.Helper()
	res, err := c.SetProfile(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetProfileRequest{GraduationYear: y}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestMemberProfile(t *testing.T) {
	t.Run("lets a member set, change and clear their own graduation year", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "member", nil, "MEMBER")
		c := r.member()
		if got := profile(t, c); got != nil {
			t.Fatalf("a fresh profile = %v, want unset", *got)
		}
		for _, step := range []struct {
			set  *int32
			want *int32
		}{{ptr(int32(2028)), ptr(int32(2028))}, {ptr(int32(2029)), ptr(int32(2029))}, {nil, nil}} {
			res, err := setProfile(t, c, step.set)
			if err != nil {
				t.Fatal(err)
			}
			if !eq(res.GraduationYear, step.want) || !eq(profile(t, c), step.want) {
				t.Errorf("after setting %v: set answered %v, profile reads %v, want %v", deref(step.set), deref(res.GraduationYear), deref(profile(t, c)), deref(step.want))
			}
		}
		// Their own edit is theirs to make, so it is not an officer action.
		if got := r.audits(t); len(got) != 0 {
			t.Errorf("audit rows = %+v, want none", got)
		}
		// Cleared, the row stays with no year.
		if n := r.count(t, `SELECT count(*) FROM buzz_member_profile WHERE "userId" = 'member' AND "graduationYear" IS NULL`); n != 1 {
			t.Errorf("%d cleared rows, want 1", n)
		}
	})

	t.Run("refuses a year outside 2000 to 2100, in protovalidate and in the table", func(t *testing.T) {
		r := newRig(t)
		rpctest.FreshMinute(t)
		r.user(t, "member", nil, "MEMBER")
		for _, body := range []string{
			`{"graduationYear": 1999}`, `{"graduationYear": 2101}`, `{"graduationYear": 2028.5}`,
			`{"graduationYear": "soon"}`, `{"graduationYear": 99999999999}`,
		} {
			got := r.srv.Post(t, buzzv1connect.MemberServiceSetProfileProcedure, "member", "MEMBER", body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", body, got.Status, got.Body)
			}
		}
		for _, y := range []int32{2000, 2100} {
			if _, err := setProfile(t, r.member(), &y); err != nil {
				t.Errorf("%d refused: %v", y, err)
			}
		}
		// Refused before the handler, so no token was spent.
		if n := r.count(t, `SELECT count FROM buzz_rate_limit WHERE key = 'member-profile:member'`); n != 2 {
			t.Errorf("member-profile:member = %d, want the 2 accepted saves", n)
		}
	})

	t.Run("takes the user from the session and from nowhere else", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "ada", nil, "MEMBER")
		r.user(t, "grace", nil, "MEMBER")
		if _, err := setProfile(t, r.as("ada", "MEMBER"), ptr(int32(2028))); err != nil {
			t.Fatal(err)
		}
		// Grace reads her own, which is nothing, and not Ada's.
		if got := profile(t, r.as("grace", "MEMBER")); got != nil {
			t.Errorf("grace reads %v, want unset", *got)
		}
		// A body that names Ada writes Grace's row.
		got := r.srv.Post(t, buzzv1connect.MemberServiceSetProfileProcedure, "grace", "MEMBER",
			`{"graduationYear": 2031, "userId": "ada", "user_id": "ada", "id": "ada", "memberId": "ada"}`)
		if got.Status != http.StatusOK {
			t.Fatalf("got %d %v", got.Status, got.Body)
		}
		if a, g := profile(t, r.as("ada", "MEMBER")), profile(t, r.as("grace", "MEMBER")); !eq(a, ptr(int32(2028))) || !eq(g, ptr(int32(2031))) {
			t.Errorf("ada reads %v and grace reads %v, want 2028 and 2031", deref(a), deref(g))
		}
	})

	t.Run("takes a rate limit token under the TypeScript key and refuses the 21st save in a minute", func(t *testing.T) {
		r := newRig(t)
		rpctest.FreshMinute(t)
		r.user(t, "ada", nil, "MEMBER")
		r.user(t, "grace", nil, "MEMBER")
		if _, err := setProfile(t, r.as("ada", "MEMBER"), ptr(int32(2028))); err != nil {
			t.Fatal(err)
		}
		if n := r.count(t, `SELECT count FROM buzz_rate_limit WHERE key = 'member-profile:ada'`); n != 1 {
			t.Fatalf("member-profile:ada = %d, want 1", n)
		}
		r.exec(t, `UPDATE buzz_rate_limit SET count = 20 WHERE key = 'member-profile:ada'`)
		_, err := setProfile(t, r.as("ada", "MEMBER"), ptr(int32(2030)))
		rpctest.Refused(t, "the 21st save", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		if got := profile(t, r.as("ada", "MEMBER")); !eq(got, ptr(int32(2028))) {
			t.Errorf("a refused save changed the year to %v", deref(got))
		}
		if _, err := setProfile(t, r.as("grace", "MEMBER"), ptr(int32(2030))); err != nil {
			t.Errorf("another member's save was refused: %v", err)
		}
	})

	t.Run("refuses a signed-out caller", func(t *testing.T) {
		r := newRig(t)
		_, err := r.anonymous().Profile(t.Context(), connect.NewRequest(&buzzv1.MemberServiceProfileRequest{}))
		rpctest.Refused(t, "profile", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		_, err = setProfile(t, r.anonymous(), ptr(int32(2028)))
		rpctest.Refused(t, "setProfile", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		if n := r.count(t, `SELECT count(*) FROM buzz_member_profile`) + r.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
			t.Errorf("a refused call left %d rows", n)
		}
	})
}

// A preview build runs against the production database before the migration
// that added the profile table has: every read has to cope.
func TestMemberProfileBeforeItsMigration(t *testing.T) {
	t.Run("reads as unset instead of failing", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "member", nil, "MEMBER")
		r.exec(t, `DROP TABLE buzz_member_profile`)
		if got := profile(t, r.member()); got != nil {
			t.Errorf("profile = %v, want unset", *got)
		}
		if got := years(t, r.officer(), "a", "b"); len(got) != 0 {
			t.Errorf("graduationYears = %v, want {}", got)
		}
	})

	t.Run("lets any other read failure through", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "member", nil, "MEMBER")
		c := r.member()
		r.pool.Close()
		_, err := c.Profile(t.Context(), connect.NewRequest(&buzzv1.MemberServiceProfileRequest{}))
		rpctest.Refused(t, "profile", err, connect.CodeInternal, "Internal server error.")
	})
}

func eq(a, b *int32) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// deref is the year for a message, or -1 for unset.
func deref(y *int32) int32 {
	if y == nil {
		return -1
	}
	return *y
}
