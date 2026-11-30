// ports: tests/api/member-router.test.ts (describe "escapeLikePattern",
// "member.list", "member.exportRoster", "member.byId", "member.metrics")
//
// The TypeScript cases read the query a stub database was asked for. These run
// the query on Postgres, so each asserts the rows it returns.
package member

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
)

func TestEscapeLikePattern(t *testing.T) {
	t.Run("neutralises every LIKE metacharacter", func(t *testing.T) {
		for in, want := range map[string]string{"100%": `100\%`, "a_b": `a\_b`, "%_%": `\%\_\%`} {
			if got := escapeLikePattern(in); got != want {
				t.Errorf("escapeLikePattern(%q) = %q, want %q", in, got, want)
			}
		}
	})
	t.Run("escapes the escape character without escaping its own output", func(t *testing.T) {
		for in, want := range map[string]string{`50%\`: `50\%\\`, `\`: `\\`} {
			if got := escapeLikePattern(in); got != want {
				t.Errorf("escapeLikePattern(%q) = %q, want %q", in, got, want)
			}
		}
	})
	t.Run("leaves a search term with nothing to escape untouched", func(t *testing.T) {
		if got := escapeLikePattern("grace@gatech.edu"); got != "grace@gatech.edu" {
			t.Errorf("got %q", got)
		}
	})
}

func list(t *testing.T, c buzzv1connect.MemberServiceClient, req *buzzv1.MemberServiceListRequest) *buzzv1.MemberServiceListResponse {
	t.Helper()
	res, err := c.List(t.Context(), connect.NewRequest(req))
	return must(t, res, err)
}

func TestMemberList(t *testing.T) {
	t.Run("keeps a member with no check-ins, at zero rather than absent", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "grace", ptr("Grace Hopper"), "MEMBER")
		r.user(t, "newcomer", nil, "MEMBER")
		r.event(t, "e1", at("2026-03-02T17:00:00Z"), false)
		r.event(t, "e2", at("2026-02-02T17:00:00Z"), false)
		r.checkIn(t, "grace", "e1", 10, at("2026-03-02T18:00:00Z"))
		r.checkIn(t, "grace", "e2", 20, at("2026-02-02T18:00:00Z"))

		res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("@gatech.edu")})
		byEmail := map[string]*buzzv1.RosterMember{}
		for _, m := range res.Members {
			byEmail[m.Email] = m
		}
		newcomer := byEmail["newcomer@gatech.edu"]
		if newcomer == nil {
			t.Fatal("the member with no check-ins is not on the roster")
		}
		if newcomer.TotalPoints != 0 || newcomer.TotalEvents != 0 || newcomer.LastCheckInAt != nil || newcomer.Name != nil {
			t.Errorf("newcomer = %v, want zeros, no last check-in and no name", newcomer)
		}
		// count(*) under the left join would call a member with none a member
		// with one: the two check-ins here must read 2, and the newcomer 0.
		grace := byEmail["grace@gatech.edu"]
		if grace.TotalPoints != 30 || grace.TotalEvents != 2 || grace.Role != buzzv1.Role_ROLE_MEMBER {
			t.Errorf("grace = %v, want 30 points over 2 events", grace)
		}
		if got := grace.LastCheckInAt.AsTime(); !got.Equal(at("2026-03-02T18:00:00Z")) {
			t.Errorf("grace's last check-in = %v, want the later of the two", got)
		}
	})

	t.Run("escapes a percent sign in the search instead of matching everyone", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "pct", ptr("100% Club"), "MEMBER")
		r.user(t, "thousand", ptr("1000 Club"), "MEMBER")
		r.user(t, "other", ptr("Someone"), "MEMBER")

		res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("100%")})
		if got := emails(res.Members); !slices.Equal(got, []string{"pct@gatech.edu"}) {
			t.Errorf("members = %v, want only the 100%% one", got)
		}
		// The count carries the same predicate, or the total describes the whole
		// chapter while the rows below it describe a search.
		if res.Total != 1 {
			t.Errorf("total = %d, want 1", res.Total)
		}
	})

	t.Run("escapes an underscore so a search for a_b does not match axb", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "under", ptr("a_b"), "MEMBER")
		r.user(t, "plain", ptr("axb"), "MEMBER")

		res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("a_b")})
		if got := emails(res.Members); !slices.Equal(got, []string{"under@gatech.edu"}) || res.Total != 1 {
			t.Errorf("members = %v of %d, want only a_b", got, res.Total)
		}
	})

	t.Run("escapes a backslash too", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "slash", ptr(`a\b`), "MEMBER")
		r.user(t, "plain", ptr("ab"), "MEMBER")

		res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr(`\`)})
		if got := emails(res.Members); !slices.Equal(got, []string{"slash@gatech.edu"}) {
			t.Errorf("members = %v, want only the one with a backslash", got)
		}
	})

	t.Run("matches the email as well as the name, ignoring case", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "findme", ptr("Zoe"), "MEMBER")
		r.user(t, "other", ptr("Yan"), "MEMBER")
		for _, term := range []string{"FINDME", "findme@", "zoe"} {
			res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr(term)})
			if got := emails(res.Members); !slices.Equal(got, []string{"findme@gatech.edu"}) {
				t.Errorf("search %q = %v, want findme", term, got)
			}
		}
	})

	t.Run("trims the search, and a blank one filters nothing", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "findme", ptr("Zoe"), "MEMBER")
		r.user(t, "other", ptr("Yan"), "MEMBER")

		trimmed := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("  findme \t")})
		if got := emails(trimmed.Members); !slices.Equal(got, []string{"findme@gatech.edu"}) {
			t.Errorf("a padded search = %v, want findme", got)
		}
		all := list(t, r.officer(), &buzzv1.MemberServiceListRequest{})
		for _, blank := range []string{"", "   ", "\u00a0\ufeff"} {
			got := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr(blank)})
			if got.Total != all.Total {
				t.Errorf("a blank search %q matched %d of %d members", blank, got.Total, all.Total)
			}
		}
	})

	// zod 4 counts a string's code points, so an emoji is one character.
	t.Run("refuses a search past 100 characters, counted as zod counts them", func(t *testing.T) {
		r := newRig(t)
		for name, c := range map[string]struct {
			search string
			ok     bool
		}{
			"100 letters":                            {strings.Repeat("a", 100), true},
			"101 letters":                            {strings.Repeat("a", 101), false},
			"100 letters in padding":                 {"  " + strings.Repeat("a", 100) + "  ", true},
			"100 emoji, 100 code points, 200 UTF-16": {strings.Repeat("😀", 100), true},
			"101 emoji, 101 code points":             {strings.Repeat("😀", 101), false},
		} {
			_, err := r.officer().List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{Search: ptr(c.search)}))
			if c.ok && err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if !c.ok {
				if got := violations(t, err); !slices.Equal(got, []string{"search: " + tooLong}) {
					t.Errorf("%s: violations = %v, want the search one", name, got)
				}
			}
		}
	})

	// Points alone is not a total order: everyone on zero ties, and without a
	// unique tiebreak a paging officer sees some members twice and never sees
	// others at all.
	t.Run("breaks a points tie on email so paging cannot repeat a member", func(t *testing.T) {
		r := newRig(t)
		for _, id := range []string{"t5", "t3", "t1", "t4", "t2"} {
			r.user(t, id, nil, "MEMBER")
		}
		var seen []string
		for offset := int32(0); offset < 5; offset += 2 {
			page := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("t"), Limit: ptr(int32(2)), Offset: &offset})
			seen = append(seen, emails(page.Members)...)
		}
		// Every address has a "t" in it ("gatech"), so the search matches the
		// creator too.
		want := []string{"creator@gatech.edu", "t1@gatech.edu", "t2@gatech.edu", "t3@gatech.edu", "t4@gatech.edu", "t5@gatech.edu"}
		if !slices.Equal(seen, want) {
			t.Errorf("three pages of two = %v, want %v, each member once and in order", seen, want)
		}
	})

	t.Run("sorts by points, then email, when no sort is asked for", func(t *testing.T) {
		r := newRig(t)
		r.event(t, "e1", at("2026-03-02T17:00:00Z"), false)
		for id, points := range map[string]int{"pts-a": 30, "pts-b": 10, "pts-c": 10} {
			r.user(t, id, nil, "MEMBER")
			r.checkIn(t, id, "e1", points, at("2026-03-02T18:00:00Z"))
		}
		r.user(t, "pts-d", nil, "MEMBER")
		want := []string{"pts-a@gatech.edu", "pts-b@gatech.edu", "pts-c@gatech.edu", "pts-d@gatech.edu"}
		fallback := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("pts-")})
		asked := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("pts-"), Sort: buzzv1.RosterSort_ROSTER_SORT_POINTS})
		for name, got := range map[string][]string{"no sort": emails(fallback.Members), "points": emails(asked.Members)} {
			if !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", name, got, want)
			}
		}
	})

	t.Run("leaves archived events out of roster points", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "arch", nil, "MEMBER")
		r.event(t, "live", at("2026-03-02T17:00:00Z"), false)
		r.event(t, "gone", at("2026-03-03T17:00:00Z"), true)
		r.checkIn(t, "arch", "live", 10, at("2026-03-02T18:00:00Z"))
		r.checkIn(t, "arch", "gone", 25, at("2026-03-03T18:00:00Z"))

		find := func() *buzzv1.RosterMember {
			return list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("arch@")}).Members[0]
		}
		if m := find(); m.TotalPoints != 10 || m.TotalEvents != 1 || !m.LastCheckInAt.AsTime().Equal(at("2026-03-02T18:00:00Z")) {
			t.Errorf("with the archived event out: %v, want 10 points, 1 event, the live check-in", m)
		}
		// Read-time only: restoring the event brings its check-ins back.
		r.exec(t, `UPDATE buzz_event SET "archivedAt" = NULL WHERE id = 'gone'`)
		if m := find(); m.TotalPoints != 35 || m.TotalEvents != 2 {
			t.Errorf("after restoring it: %v, want 35 points, 2 events", m)
		}
	})

	// Postgres puts nulls first on a descending order, so without NULLS LAST a
	// points sort would open on everyone who has never checked in.
	t.Run("sorts by points with members who never came last", func(t *testing.T) {
		r := newRig(t)
		r.event(t, "e1", at("2026-03-02T17:00:00Z"), false)
		r.user(t, "a-never", nil, "MEMBER")
		r.user(t, "z-zero", nil, "MEMBER")
		r.user(t, "m-some", nil, "MEMBER")
		r.checkIn(t, "z-zero", "e1", 0, at("2026-03-02T18:00:00Z"))
		r.checkIn(t, "m-some", "e1", 5, at("2026-03-02T18:00:00Z"))

		got := emails(list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("-")}).Members)
		// z-zero came and earned nothing, which is not the same as never coming:
		// by email alone a-never would lead.
		want := []string{"m-some@gatech.edu", "z-zero@gatech.edu", "a-never@gatech.edu"}
		if !slices.Equal(got, want) {
			t.Errorf("order = %v, want %v", got, want)
		}
	})

	t.Run("sorts by the most recent check-in, with members who never came last", func(t *testing.T) {
		r := newRig(t)
		r.event(t, "e1", at("2026-01-02T17:00:00Z"), false)
		r.event(t, "e2", at("2026-03-02T17:00:00Z"), false)
		r.user(t, "rc-never", nil, "MEMBER")
		r.user(t, "rc-old", nil, "MEMBER")
		r.user(t, "rc-new", nil, "MEMBER")
		r.checkIn(t, "rc-old", "e1", 1, at("2026-01-02T18:00:00Z"))
		r.checkIn(t, "rc-new", "e1", 1, at("2026-01-02T18:00:00Z"))
		r.checkIn(t, "rc-new", "e2", 1, at("2026-03-02T18:00:00Z"))

		res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("rc-"), Sort: buzzv1.RosterSort_ROSTER_SORT_RECENT})
		want := []string{"rc-new@gatech.edu", "rc-old@gatech.edu", "rc-never@gatech.edu"}
		if got := emails(res.Members); !slices.Equal(got, want) {
			t.Errorf("order = %v, want %v", got, want)
		}
	})

	t.Run("sorts by name ascending, with the unnamed last, then email", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "nm-zed", ptr("Zed"), "MEMBER")
		r.user(t, "nm-b", nil, "MEMBER")
		r.user(t, "nm-amy", ptr("Amy"), "MEMBER")
		r.user(t, "nm-a", nil, "MEMBER")

		res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("nm-"), Sort: buzzv1.RosterSort_ROSTER_SORT_NAME})
		want := []string{"nm-amy@gatech.edu", "nm-zed@gatech.edu", "nm-a@gatech.edu", "nm-b@gatech.edu"}
		if got := emails(res.Members); !slices.Equal(got, want) {
			t.Errorf("order = %v, want %v", got, want)
		}
	})

	// Connect's JSON drops an enum name it does not know, and the facade refuses
	// one before it gets here, so the number is what protovalidate can refuse.
	t.Run("refuses a sort outside the three it knows", func(t *testing.T) {
		r := newRig(t)
		for _, body := range []string{`{"sort": 9}`, `{"sort": -1}`} {
			got := r.srv.Post(t, buzzv1connect.MemberServiceListProcedure, "officer", "ADMIN", body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", body, got.Status, got.Body)
			}
		}
	})

	t.Run("counts each member once however many check-ins they have", func(t *testing.T) {
		r := newRig(t)
		for i := range 3 {
			r.event(t, fmt.Sprintf("e%d", i), at("2026-03-02T17:00:00Z"), false)
		}
		r.user(t, "cnt-1", nil, "MEMBER")
		r.user(t, "cnt-2", nil, "MEMBER")
		for i := range 3 {
			r.checkIn(t, "cnt-1", fmt.Sprintf("e%d", i), 1, at("2026-03-02T18:00:00Z"))
		}
		r.checkIn(t, "cnt-2", "e0", 1, at("2026-03-02T18:00:00Z"))

		res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("cnt-")})
		if res.Total != 2 || len(res.Members) != 2 {
			t.Errorf("total = %d over %d rows, want 2 members counted once each", res.Total, len(res.Members))
		}
	})

	t.Run("pages with the offset and limit it was given", func(t *testing.T) {
		r := newRig(t)
		for i := range 12 {
			r.user(t, fmt.Sprintf("pg-%02d", i), nil, "MEMBER")
		}
		res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("pg-"), Limit: ptr(int32(5)), Offset: ptr(int32(10))})
		// The total is what the count said, not the length of this page.
		want := []string{"pg-10@gatech.edu", "pg-11@gatech.edu"}
		if got := emails(res.Members); !slices.Equal(got, want) || res.Total != 12 {
			t.Errorf("page = %v of %d, want %v of 12", got, res.Total, want)
		}
	})

	t.Run("takes the first 25 when no page is asked for", func(t *testing.T) {
		r := newRig(t)
		for i := range 30 {
			r.user(t, fmt.Sprintf("df-%02d", i), nil, "MEMBER")
		}
		res := list(t, r.officer(), &buzzv1.MemberServiceListRequest{Search: ptr("df-")})
		if len(res.Members) != 25 || res.Total != 30 || res.Members[0].Email != "df-00@gatech.edu" {
			t.Errorf("got %d rows of %d starting at %s, want the first 25 of 30", len(res.Members), res.Total, res.Members[0].Email)
		}
	})

	// The page size is a cost the database pays, so the caller cannot pick it.
	t.Run("refuses a page size past 100 and accepts exactly 100", func(t *testing.T) {
		r := newRig(t)
		for _, body := range []string{`{"limit": 101}`, `{"limit": 0}`, `{"limit": -1}`, `{"offset": -1}`} {
			got := r.srv.Post(t, buzzv1connect.MemberServiceListProcedure, "officer", "ADMIN", body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", body, got.Status, got.Body)
			}
		}
		if got := r.srv.Post(t, buzzv1connect.MemberServiceListProcedure, "officer", "ADMIN", `{"limit": 100}`); got.Status != http.StatusOK {
			t.Errorf("limit 100: got %d %v, want 200", got.Status, got.Body)
		}
	})

	// Every other member's email address is on this screen.
	t.Run("is refused to a member who is not an officer", func(t *testing.T) {
		r := newRig(t)
		_, err := r.member().List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{}))
		rpctest.Refused(t, "list", err, connect.CodePermissionDenied, "Officer access required.")
		_, err = r.anonymous().List(t.Context(), connect.NewRequest(&buzzv1.MemberServiceListRequest{}))
		rpctest.Refused(t, "list, signed out", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
	})
}

func export(t *testing.T, c buzzv1connect.MemberServiceClient, search *string) *buzzv1.MemberServiceExportRosterResponse {
	t.Helper()
	res, err := c.ExportRoster(t.Context(), connect.NewRequest(&buzzv1.MemberServiceExportRosterRequest{Search: search}))
	return must(t, res, err)
}

func TestMemberExportRoster(t *testing.T) {
	t.Run("escapes a percent sign instead of exporting the whole chapter", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "pct", ptr("100% Club"), "MEMBER")
		r.user(t, "thousand", ptr("1000 Club"), "MEMBER")

		res := export(t, r.officer(), ptr("100%"))
		if len(res.Members) != 1 || res.Members[0].Email != "pct@gatech.edu" {
			t.Errorf("members = %v, want only the 100%% one", res.Members)
		}
	})

	// A member with no live check-ins sums to NULL, which Postgres puts first on
	// a descending order: the file would open on everyone who never came, and
	// the 5000-row cap would cut the leaders.
	t.Run("puts members who never came after the top scorers", func(t *testing.T) {
		r := newRig(t)
		r.event(t, "e1", at("2026-03-02T17:00:00Z"), false)
		r.user(t, "a-never", nil, "MEMBER")
		r.user(t, "z-top", nil, "MEMBER")
		r.checkIn(t, "z-top", "e1", 9, at("2026-03-02T18:00:00Z"))

		var got []string
		for _, m := range export(t, r.officer(), ptr("-")).Members {
			got = append(got, m.Email)
		}
		if want := []string{"z-top@gatech.edu", "a-never@gatech.edu"}; !slices.Equal(got, want) {
			t.Errorf("order = %v, want %v", got, want)
		}
	})

	// An export of the 25 rows on screen is not an export of the roster.
	t.Run("takes the whole roster rather than the page on screen", func(t *testing.T) {
		r := newRig(t)
		r.event(t, "e1", at("2026-03-02T17:00:00Z"), false)
		for i := range 30 {
			r.user(t, fmt.Sprintf("ex-%02d", i), nil, "MEMBER")
		}
		r.checkIn(t, "ex-00", "e1", 4, at("2026-03-02T18:00:00Z"))

		res := export(t, r.officer(), ptr("ex-"))
		if len(res.Members) != 30 || res.Truncated {
			t.Fatalf("got %d members, truncated %v, want all 30 untruncated", len(res.Members), res.Truncated)
		}
		if !res.Members[0].LastCheckInAt.AsTime().Equal(at("2026-03-02T18:00:00Z")) || res.Members[1].LastCheckInAt != nil {
			t.Errorf("last check-ins = %v, %v, want the first set and the second unset", res.Members[0].LastCheckInAt, res.Members[1].LastCheckInAt)
		}
	})

	t.Run("cuts at 5000 rows from the bottom and says so", func(t *testing.T) {
		r := newRig(t)
		r.event(t, "e1", at("2026-03-02T17:00:00Z"), false)
		r.exec(t, `INSERT INTO buzz_user (id, email) SELECT 'bulk-' || n, 'bulk-' || n || '@gatech.edu' FROM generate_series(1, 5100) n`)
		r.user(t, "zzz-leader", nil, "MEMBER")
		r.checkIn(t, "zzz-leader", "e1", 1, at("2026-03-02T18:00:00Z"))

		res := export(t, r.officer(), nil)
		if len(res.Members) != 5000 || !res.Truncated {
			t.Fatalf("got %d members, truncated %v, want 5000 and truncated", len(res.Members), res.Truncated)
		}
		if res.Members[0].Email != "zzz-leader@gatech.edu" {
			t.Errorf("the cap cut the leader: first is %s", res.Members[0].Email)
		}
		var after map[string]any
		err := r.pool.QueryRow(t.Context(), `SELECT after FROM buzz_audit_log WHERE action = 'export.roster'`).Scan(&after)
		if err != nil || after["rows"] != float64(5000) || after["truncated"] != true {
			t.Errorf("audit after = %v, %v, want rows 5000 and truncated", after, err)
		}
	})

	// This one leaves the building as a file. An internal id in a spreadsheet is
	// a liability that never comes back.
	t.Run("carries no internal id into the spreadsheet", func(t *testing.T) {
		var names []string
		fields := (&buzzv1.ExportedMember{}).ProtoReflect().Descriptor().Fields()
		for i := range fields.Len() {
			names = append(names, string(fields.Get(i).Name()))
		}
		want := []string{"name", "email", "role", "total_points", "total_events", "last_check_in_at"}
		if !slices.Equal(names, want) {
			t.Errorf("an exported member has %v, want %v", names, want)
		}
		r := newRig(t)
		r.user(t, "someone", ptr("Some One"), "MEMBER")
		got := r.srv.Post(t, buzzv1connect.MemberServiceExportRosterProcedure, "officer", "ADMIN", `{"search": "someone"}`)
		rows, _ := got.Body["members"].([]any)
		if len(rows) != 1 {
			t.Fatalf("members = %v", got.Body)
		}
		if _, has := rows[0].(map[string]any)["id"]; has {
			t.Errorf("the export has an id: %v", rows[0])
		}
	})

	// Every member's email address, in one file.
	t.Run("is refused to a member who is not an officer", func(t *testing.T) {
		r := newRig(t)
		_, err := r.member().ExportRoster(t.Context(), connect.NewRequest(&buzzv1.MemberServiceExportRosterRequest{}))
		rpctest.Refused(t, "export", err, connect.CodePermissionDenied, "Officer access required.")
		_, err = r.anonymous().ExportRoster(t.Context(), connect.NewRequest(&buzzv1.MemberServiceExportRosterRequest{}))
		rpctest.Refused(t, "export, signed out", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log`) + r.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
			t.Errorf("a refused export left %d rows", n)
		}
	})

	// Who took the roster out, what they searched for, and how much of it.
	t.Run("logs the export with its search and row count", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "ada-1", ptr("Ada One"), "MEMBER")
		r.user(t, "ada-2", ptr("Ada Two"), "MEMBER")
		r.user(t, "bea", ptr("Bea"), "MEMBER")

		type row struct {
			actor, action, targetType string
			targetID, targetLabel     *string
			before, after             map[string]any
		}
		read := func() []row {
			rows, err := r.pool.Query(t.Context(), `SELECT "actorId", action, "targetType", "targetId", "targetLabel", before, after FROM buzz_audit_log ORDER BY at, id`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var out []row
			for rows.Next() {
				var x row
				if err := rows.Scan(&x.actor, &x.action, &x.targetType, &x.targetID, &x.targetLabel, &x.before, &x.after); err != nil {
					t.Fatal(err)
				}
				out = append(out, x)
			}
			return out
		}

		export(t, r.officer(), ptr("  ada "))
		got := read()
		if len(got) != 1 {
			t.Fatalf("%d audit rows, want 1", len(got))
		}
		x := got[0]
		if x.actor != "officer" || x.action != "export.roster" || x.targetType != "roster" || x.targetID != nil || x.targetLabel != nil || x.before != nil {
			t.Errorf("row = %+v, want officer's export.roster of a roster with no target and no before", x)
		}
		want := map[string]any{"rows": float64(2), "truncated": false, "search": "ada"}
		if fmt.Sprint(x.after) != fmt.Sprint(want) {
			t.Errorf("after = %v, want %v (the search as trimmed)", x.after, want)
		}

		// No search is null, and a blank one is the empty string it was trimmed to.
		export(t, r.officer(), nil)
		export(t, r.officer(), ptr("   "))
		got = read()
		if got[1].after["search"] != nil || got[1].after["rows"] != float64(4) {
			t.Errorf("an export with no search logged %v, want search null over 4 rows", got[1].after)
		}
		if s, ok := got[2].after["search"].(string); !ok || s != "" {
			t.Errorf("an export with a blank search logged %v, want the empty string", got[2].after["search"])
		}
	})

	t.Run("takes a rate limit token under the TypeScript key and refuses the sixth in a minute", func(t *testing.T) {
		r := newRig(t)
		rpctest.FreshMinute(t)
		for i := range 5 {
			if _, err := r.officer().ExportRoster(t.Context(), connect.NewRequest(&buzzv1.MemberServiceExportRosterRequest{})); err != nil {
				t.Fatalf("export %d: %v", i+1, err)
			}
		}
		if n := r.count(t, `SELECT count FROM buzz_rate_limit WHERE key = 'export-roster:officer'`); n != 5 {
			t.Errorf("export-roster:officer = %d, want 5", n)
		}
		_, err := r.officer().ExportRoster(t.Context(), connect.NewRequest(&buzzv1.MemberServiceExportRosterRequest{}))
		rpctest.Refused(t, "the sixth export", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		if n := r.count(t, `SELECT count(*) FROM buzz_audit_log WHERE action = 'export.roster'`); n != 5 {
			t.Errorf("%d export rows, want 5: a refused export is not logged", n)
		}
		// Another officer has a limit of their own.
		if _, err := r.as("officer-2", "ADMIN").ExportRoster(t.Context(), connect.NewRequest(&buzzv1.MemberServiceExportRosterRequest{})); err != nil {
			t.Errorf("another officer's export was refused: %v", err)
		}
	})

	t.Run("refuses a search past 100 characters before it spends a token", func(t *testing.T) {
		r := newRig(t)
		_, err := r.officer().ExportRoster(t.Context(), connect.NewRequest(&buzzv1.MemberServiceExportRosterRequest{Search: ptr(strings.Repeat("a", 101))}))
		if got := violations(t, err); !slices.Equal(got, []string{"search: " + tooLong}) {
			t.Errorf("violations = %v, want the search one", got)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
			t.Errorf("a refused search spent %d tokens", n)
		}
	})
}

func byID(t *testing.T, c buzzv1connect.MemberServiceClient, id string) (*buzzv1.MemberServiceByIdResponse, error) {
	t.Helper()
	res, err := c.ById(t.Context(), connect.NewRequest(&buzzv1.MemberServiceByIdRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestMemberByID(t *testing.T) {
	t.Run("answers a member id that matches nothing with NOT_FOUND", func(t *testing.T) {
		r := newRig(t)
		_, err := byID(t, r.officer(), "nobody")
		rpctest.Refused(t, "byId", err, connect.CodeNotFound, "Member not found.")
	})

	// There is no createdAt on users, so "member since" can only be the first
	// event they turned up to: read off the front of a newest-first history, or
	// aggregated with max(), it would date every member from their latest event.
	t.Run("dates memberSince from the earliest check-in, not the latest", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "grace", ptr("Grace Hopper"), "MEMBER")
		r.event(t, "e1", at("2025-09-04T22:00:00Z"), false)
		r.event(t, "e5", at("2025-11-12T22:30:00Z"), false)
		r.event(t, "e9", at("2026-02-18T22:00:00Z"), false)
		r.event(t, "gone", at("2025-08-01T22:00:00Z"), true)
		r.exec(t, `UPDATE buzz_event SET location = 'Klaus Atrium' WHERE id = 'e1'`)
		r.checkIn(t, "grace", "e1", 5, at("2025-09-04T23:00:00Z"))
		r.checkIn(t, "grace", "e5", 15, at("2025-11-12T23:30:00Z"))
		r.checkIn(t, "grace", "e9", 10, at("2026-02-18T23:00:00Z"))
		// An archived event counts for nothing, and does not date the member.
		r.checkIn(t, "grace", "gone", 99, at("2025-08-01T23:00:00Z"))

		res, err := byID(t, r.officer(), "grace")
		if err != nil {
			t.Fatal(err)
		}
		if got := res.MemberSince.AsTime(); !got.Equal(at("2025-09-04T23:00:00Z")) {
			t.Errorf("memberSince = %v, want the earliest live check-in", got)
		}
		if res.TotalPoints != 30 || res.TotalEvents != 3 {
			t.Errorf("totals = %d points over %d events, want 30 over 3", res.TotalPoints, res.TotalEvents)
		}
		m := res.Member
		if m.Id != "grace" || m.GetName() != "Grace Hopper" || m.Email != "grace@gatech.edu" || m.Role != buzzv1.Role_ROLE_MEMBER || m.Image != nil {
			t.Errorf("member = %v", m)
		}
		var titles []string
		for _, h := range res.History {
			titles = append(titles, h.EventId)
		}
		if want := []string{"e9", "e5", "e1"}; !slices.Equal(titles, want) {
			t.Errorf("history = %v, want %v, newest first and without the archived event", titles, want)
		}
		last := res.History[0]
		if last.PointsEarned != 10 || last.Method != "code" || last.Location != nil || !last.StartsAt.AsTime().Equal(at("2026-02-18T22:00:00Z")) {
			t.Errorf("newest = %v", last)
		}
		if res.History[2].GetLocation() != "Klaus Atrium" {
			t.Errorf("oldest has location %v", res.History[2].Location)
		}
		if res.Resume != nil {
			t.Errorf("resume = %v, want none", res.Resume)
		}
	})

	t.Run("gives a member with no check-ins zeros and no start date", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "newcomer", nil, "MEMBER")
		res, err := byID(t, r.officer(), "newcomer")
		if err != nil {
			t.Fatal(err)
		}
		if res.TotalPoints != 0 || res.TotalEvents != 0 || res.MemberSince != nil || len(res.History) != 0 {
			t.Errorf("got %v, want zeros, no member since and no history", res)
		}
	})

	t.Run("holds the 200 newest check-ins", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "busy", nil, "MEMBER")
		r.exec(t, `INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById")
			SELECT 'be' || n, 'busy ' || n, now(), 'be' || n, 'creator' FROM generate_series(1, 205) n`)
		r.exec(t, `INSERT INTO buzz_event_check_in ("eventId", "userId", "pointsEarned", "checkedInAt")
			SELECT 'be' || n, 'busy', 1, timestamptz '2026-01-01' + n * interval '1 hour' FROM generate_series(1, 205) n`)
		res, err := byID(t, r.officer(), "busy")
		if err != nil {
			t.Fatal(err)
		}
		if len(res.History) != 200 || res.History[0].EventId != "be205" || res.TotalEvents != 205 {
			t.Errorf("history %d long from %s over %d events, want 200 from be205 over 205", len(res.History), res.History[0].EventId, res.TotalEvents)
		}
	})

	t.Run("shows the resume without its bytes, and none while the table does not exist", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "cv", nil, "MEMBER")
		r.exec(t, `INSERT INTO buzz_resume ("userId", "fileName", "mimeType", "byteSize", "fileBytes", "uploadedAt")
			VALUES ('cv', 'cv.pdf', 'application/pdf', 13, 'JVBERi0xLjQgdGVzdA==', '2026-09-06T12:00:00Z')`)
		res, err := byID(t, r.officer(), "cv")
		if err != nil {
			t.Fatal(err)
		}
		if res.Resume == nil || res.Resume.FileName != "cv.pdf" || res.Resume.ByteSize != 13 || !res.Resume.UploadedAt.AsTime().Equal(at("2026-09-06T12:00:00Z")) {
			t.Errorf("resume = %v", res.Resume)
		}
		r.exec(t, `DROP TABLE buzz_resume`)
		res, err = byID(t, r.officer(), "cv")
		if err != nil || res.Resume != nil {
			t.Errorf("without the table: %v, %v, want no resume and no error", res.GetResume(), err)
		}
	})

	// More sensitive than the roster: one member's email, their photo, and every
	// event they have been to.
	t.Run("is refused to a member who is not an officer", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "grace", nil, "MEMBER")
		_, err := byID(t, r.member(), "grace")
		rpctest.Refused(t, "byId", err, connect.CodePermissionDenied, "Officer access required.")
		_, err = byID(t, r.anonymous(), "grace")
		rpctest.Refused(t, "byId, signed out", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
	})

	t.Run("refuses an empty id", func(t *testing.T) {
		r := newRig(t)
		got := r.srv.Post(t, buzzv1connect.MemberServiceByIdProcedure, "officer", "ADMIN", `{"id": ""}`)
		if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
			t.Errorf("got %d %v, want 400 invalid_argument", got.Status, got.Body)
		}
	})
}

var tierFloors = []int32{0, 25, 75, 150}

func metrics(t *testing.T, c buzzv1connect.MemberServiceClient, tiers ...int32) *buzzv1.MemberServiceMetricsResponse {
	t.Helper()
	res, err := c.Metrics(t.Context(), connect.NewRequest(&buzzv1.MemberServiceMetricsRequest{Tiers: tiers}))
	return must(t, res, err)
}

// attend gives a member a check-in worth points at each of two moments, the
// first and the last they came.
func (r rig) attend(t *testing.T, user string, points int, first, last time.Time) {
	t.Helper()
	r.event(t, "m-"+user+"-1", first, false)
	r.checkIn(t, user, "m-"+user+"-1", points, first)
	if !last.Equal(first) {
		r.event(t, "m-"+user+"-2", last, false)
		r.checkIn(t, user, "m-"+user+"-2", 0, last)
	}
}

func TestMemberMetrics(t *testing.T) {
	// The creator is the one officer on a fresh roster and never attends.
	t.Run("is closed to a member session", func(t *testing.T) {
		r := newRig(t)
		_, err := r.member().Metrics(t.Context(), connect.NewRequest(&buzzv1.MemberServiceMetricsRequest{Tiers: tierFloors}))
		rpctest.Refused(t, "metrics", err, connect.CodePermissionDenied, "Officer access required.")
	})

	t.Run("admits a super admin, who keeps every officer power", func(t *testing.T) {
		r := newRig(t)
		res := metrics(t, r.super(), tierFloors...)
		if res.Total != 1 || res.Officers != 1 {
			t.Errorf("total %d, officers %d, want 1 and 1", res.Total, res.Officers)
		}
	})

	// Somebody who has signed in and never come to anything is the roster's most
	// interesting row, and the inner join cannot see them. They have zero points,
	// so they belong in the bottom band, not missing from every band.
	t.Run("counts members with no attendance into the roster and the bottom tier", func(t *testing.T) {
		r := newRig(t)
		for _, id := range []string{"alice", "bob", "carol"} {
			r.user(t, id, nil, "MEMBER")
		}
		r.attend(t, "alice", 40, at("2026-08-20T18:00:00Z"), at("2026-08-20T18:00:00Z"))

		res := metrics(t, r.officer(), tierFloors...)
		if res.Total != 4 || res.Officers != 1 || res.WithCheckIns != 1 || res.NeverCheckedIn != 3 {
			t.Errorf("total %d officers %d with %d never %d, want 4, 1, 1, 3", res.Total, res.Officers, res.WithCheckIns, res.NeverCheckedIn)
		}
		if got := res.Tiers; got[0].Min != 0 || got[0].Members != 3 || got[1].Min != 25 || got[1].Members != 1 {
			t.Errorf("tiers = %v, want 3 at 0 and 1 at 25", got)
		}
		// Averaged over the roster, not over the people who turned up: 40 / 4.
		if res.AveragePoints != 10 {
			t.Errorf("average = %v, want 10", res.AveragePoints)
		}
	})

	t.Run("bands each total by the highest floor it clears", func(t *testing.T) {
		r := newRig(t)
		now := at("2026-11-20T12:00:00Z")
		for id, points := range map[string]int{"p0": 0, "p24": 24, "p25": 25, "p80": 80, "p1000": 1000} {
			r.user(t, id, nil, "MEMBER")
			r.attend(t, id, points, now, now)
		}
		res := metrics(t, r.officer(), tierFloors...)
		var got []int32
		for _, band := range res.Tiers {
			got = append(got, band.Members)
		}
		// The creator never came and joins the bottom band with p0 and p24.
		if want := []int32{3, 1, 1, 1}; !slices.Equal(got, want) {
			t.Errorf("bands = %v, want %v", got, want)
		}
	})

	t.Run("sorts the floors it is sent rather than trusting their order", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "p80", nil, "MEMBER")
		r.attend(t, "p80", 80, at("2026-11-20T12:00:00Z"), at("2026-11-20T12:00:00Z"))
		res := metrics(t, r.officer(), 75, 0, 150, 25)
		var mins, members []int32
		for _, band := range res.Tiers {
			mins, members = append(mins, band.Min), append(members, band.Members)
		}
		if !slices.Equal(mins, []int32{0, 25, 75, 150}) || !slices.Equal(members, []int32{1, 0, 1, 0}) {
			t.Errorf("tiers = %v over %v, want [0 25 75 150] over [1 0 1 0]", mins, members)
		}
	})

	t.Run("separates active, recently active, and newly joined", func(t *testing.T) {
		r := newRig(t)
		now := at("2026-11-20T12:00:00Z")
		r.svc.now = func() time.Time { return now }
		days := func(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }
		for _, c := range []struct {
			id          string
			points      int
			first, last time.Time
		}{
			// Joined years ago, came last week.
			{"old-hand", 60, days(400), days(7)},
			// Joined last week: new, and active on both windows.
			{"fresh", 10, days(6), days(6)},
			// Came earlier this school year but not this month.
			{"lapsed", 30, days(400), days(60)},
			// Last seen before this school year started.
			{"gone", 90, days(900), days(800)},
		} {
			r.user(t, c.id, nil, "MEMBER")
			r.attend(t, c.id, c.points, c.first, c.last)
		}
		res := metrics(t, r.officer(), tierFloors...)
		if res.ActiveLast30 != 2 || res.NewLast30 != 1 {
			t.Errorf("active %d, new %d, want 2 and 1", res.ActiveLast30, res.NewLast30)
		}
		// The 60-day-old visit is September 21st, inside the school year that
		// began August 1st; the 800-day-old one is not.
		if res.ActiveThisYear != 3 || res.TotalPoints != 190 {
			t.Errorf("this year %d, points %d, want 3 and 190", res.ActiveThisYear, res.TotalPoints)
		}
		if got := res.Since.Last30.AsTime(); !got.Equal(days(30)) {
			t.Errorf("since.last30 = %v, want %v", got, days(30))
		}
		if got := res.Since.SchoolYear.AsTime(); !got.Equal(at("2026-08-01T04:00:00Z")) {
			t.Errorf("since.schoolYear = %v, want August 1st, Atlanta midnight", got)
		}
	})

	t.Run("reports zeroes rather than dividing by an empty roster", func(t *testing.T) {
		r := newRig(t)
		r.exec(t, `DELETE FROM buzz_user`)
		res := metrics(t, r.officer(), tierFloors...)
		if res.AveragePoints != 0 || res.Total != 0 || res.NeverCheckedIn != 0 {
			t.Errorf("got %v, want zeroes", res)
		}
		for _, band := range res.Tiers {
			if band.Members != 0 {
				t.Errorf("tier %d holds %d members of an empty roster", band.Min, band.Members)
			}
		}
	})

	t.Run("rounds the average to one decimal", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "a", nil, "MEMBER")
		r.user(t, "b", nil, "MEMBER")
		r.attend(t, "a", 10, at("2026-11-20T12:00:00Z"), at("2026-11-20T12:00:00Z"))
		// 10 points over 3 members is 3.33.
		if got := metrics(t, r.officer()).AveragePoints; got != 3.3 {
			t.Errorf("average = %v, want 3.3", got)
		}
	})

	t.Run("bands on a floor of 0 alone when none is sent, and refuses a bad list", func(t *testing.T) {
		r := newRig(t)
		if res := metrics(t, r.officer()); len(res.Tiers) != 1 || res.Tiers[0].Min != 0 || res.Tiers[0].Members != 1 {
			t.Errorf("tiers = %v, want one band at 0", res.Tiers)
		}
		for name, body := range map[string]string{
			"nine floors":    `{"tiers": [0,1,2,3,4,5,6,7,8]}`,
			"a negative one": `{"tiers": [-1]}`,
			"a fraction":     `{"tiers": [1.5]}`,
			"a string":       `{"tiers": ["a"]}`,
		} {
			got := r.srv.Post(t, buzzv1connect.MemberServiceMetricsProcedure, "officer", "ADMIN", body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", name, got.Status, got.Body)
			}
		}
		if got := r.srv.Post(t, buzzv1connect.MemberServiceMetricsProcedure, "officer", "ADMIN", `{"tiers": [0,1,2,3,4,5,6,7]}`); got.Status != http.StatusOK {
			t.Errorf("eight floors: got %d %v, want 200", got.Status, got.Body)
		}
	})
}
