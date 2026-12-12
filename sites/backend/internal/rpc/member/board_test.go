// ports: tests/api/leaderboard-rank.test.ts
// ports: tests/integration/leaderboard.integration.test.ts (every case but "the
// card and the board agree on this semester", whose card half is event.home and
// moves with P17; its board half is "reads manual check-ins by the semester of
// their event" below)
package member

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

func row(userID string, rank int32, name *string, hidden bool, position int32) boardRow {
	return boardRow{userID: userID, rank: rank, position: position, name: name, hidden: hidden, totalPoints: 100 - rank, totalEvents: 1}
}

func TestShapeLeaderboard(t *testing.T) {
	t.Run("keeps the rank the database gave, and marks the viewer", func(t *testing.T) {
		board := shapeLeaderboard([]boardRow{row("a", 1, ptr("Ada"), false, 1), row("b", 2, ptr("Bea"), false, 2)}, "b", 10)
		if len(board.Top) != 2 || board.Top[0].GetName() != "Ada" || board.Top[0].Rank != 1 || board.Top[1].GetName() != "Bea" || board.Top[1].Rank != 2 {
			t.Errorf("top = %v", board.Top)
		}
		if !board.Top[1].IsYou || board.Top[0].IsYou {
			t.Errorf("isYou = %v, %v, want false then true", board.Top[0].IsYou, board.Top[1].IsYou)
		}
		if y := board.You; y == nil || y.Rank != 2 || y.TotalPoints != 98 || y.TotalEvents != 1 {
			t.Errorf("you = %v, want rank 2, 98 points, 1 event", y)
		}
	})

	t.Run("keeps tied members on one rank and cuts at N rows by position", func(t *testing.T) {
		board := shapeLeaderboard([]boardRow{
			row("a", 1, ptr("Ada"), false, 1),
			row("b", 2, ptr("Bea"), false, 2),
			row("c", 2, ptr("Cy"), false, 3),
			row("d", 2, ptr("Di"), false, 4),
			row("e", 5, ptr("Eve"), false, 5),
		}, "d", 3)
		var got []string
		for _, e := range board.Top {
			got = append(got, e.GetName())
		}
		if want := []string{"Ada", "Bea", "Cy"}; !slices.Equal(got, want) {
			t.Errorf("top = %v, want %v", got, want)
		}
		// The viewer is tied at 2 but past the cut: still told the shared rank.
		if board.You == nil || board.You.Rank != 2 {
			t.Errorf("you = %v, want rank 2", board.You)
		}
	})

	t.Run("falls back to Member when the account has no name", func(t *testing.T) {
		board := shapeLeaderboard([]boardRow{row("x", 1, nil, false, 1)}, "x", 10)
		if got := board.Top[0].GetName(); got != "Member" {
			t.Errorf("name = %q, want Member", got)
		}
	})

	t.Run("sends no name for a hidden member, only their place", func(t *testing.T) {
		board := shapeLeaderboard([]boardRow{row("a", 1, ptr("Ada Lovelace"), true, 1), row("b", 2, ptr("Bea"), false, 2)}, "b", 10)
		if e := board.Top[0]; e.Rank != 1 || e.Name != nil || !e.Anonymous {
			t.Errorf("hidden entry = %v, want rank 1, no name, anonymous", e)
		}
		if strings.Contains(protojson.Format(board), "Ada Lovelace") {
			t.Error("the hidden name is in the payload")
		}
	})

	t.Run("reports a viewer below the top N as `you` only", func(t *testing.T) {
		board := shapeLeaderboard([]boardRow{row("a", 1, ptr("Ada"), false, 1), row("b", 2, ptr("Bea"), false, 2), row("z", 9, ptr("Zed"), false, 3)}, "z", 2)
		if len(board.Top) != 2 || board.Top[0].Rank != 1 || board.Top[1].Rank != 2 {
			t.Errorf("top = %v, want ranks 1 and 2", board.Top)
		}
		if board.You == nil || board.You.Rank != 9 {
			t.Errorf("you = %v, want rank 9", board.You)
		}
	})

	t.Run("has no standing for a viewer who is not on the board", func(t *testing.T) {
		if got := shapeLeaderboard([]boardRow{row("a", 1, ptr("Ada"), false, 1)}, "q", 10).You; got != nil {
			t.Errorf("you = %v, want none", got)
		}
	})

	t.Run("carries a name and totals only, never an email, id or image", func(t *testing.T) {
		var names []string
		fields := (&buzzv1.LeaderboardEntry{}).ProtoReflect().Descriptor().Fields()
		for i := range fields.Len() {
			names = append(names, string(fields.Get(i).Name()))
		}
		want := []string{"rank", "name", "anonymous", "total_points", "total_events", "is_you"}
		if !slices.Equal(names, want) {
			t.Errorf("an entry has %v, want %v", names, want)
		}
	})
}

// fall2031 is a fixed instant in fall 2031 (school year 2031 to 2032). Atlanta
// is UTC-4 in summer and UTC-5 in winter: the fall semester opens
// 2031-08-01T04:00Z and closes at 2032-01-01T05:00Z, where spring 2032 begins.
var fall2031 = at("2031-10-15T16:00:00Z")

// boardRig is a rig whose clock reads fall 2031.
func boardRig(t *testing.T) rig {
	t.Helper()
	r := newRig(t)
	r.svc.now = func() time.Time { return fall2031 }
	return r
}

func leaderboard(t *testing.T, c buzzv1connect.MemberServiceClient, period buzzv1.LeaderboardPeriod, limit *int32) *buzzv1.MemberServiceLeaderboardResponse {
	t.Helper()
	res, err := c.Leaderboard(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardRequest{Period: period, Limit: limit}))
	return must(t, res, err)
}

const (
	semester = buzzv1.LeaderboardPeriod_LEADERBOARD_PERIOD_SEMESTER
	schoolYr = buzzv1.LeaderboardPeriod_LEADERBOARD_PERIOD_YEAR
	allTime  = buzzv1.LeaderboardPeriod_LEADERBOARD_PERIOD_ALL
)

func ranks(top []*buzzv1.LeaderboardEntry) []int32 {
	var out []int32
	for _, e := range top {
		out = append(out, e.Rank)
	}
	return out
}

func TestLeaderboard(t *testing.T) {
	t.Run("puts each check-in in the period its event started in, Atlanta time", func(t *testing.T) {
		r := boardRig(t)
		r.user(t, "alice", ptr("alice"), "MEMBER")
		for _, e := range []struct {
			id     string
			start  string
			points int
		}{
			{"fall", "2031-09-10T18:00:00Z", 1_000_000},
			// 23:30 on December 31st in Atlanta, already January 1st in UTC.
			{"lastfall", "2032-01-01T04:30:00Z", 2_000_000},
			// Midnight January 1st in Atlanta: the first instant of spring.
			{"firstspring", "2032-01-01T05:00:00Z", 4_000_000},
			// 23:30 on July 31st in Atlanta: still last school year.
			{"lastyear", "2031-08-01T03:30:00Z", 8_000_000},
			// Midnight August 1st in Atlanta: the first instant of this school year.
			{"firstfall", "2031-08-01T04:00:00Z", 16_000_000},
		} {
			r.event(t, e.id, at(e.start), false)
			r.ledger(t, "alice", e.id, "check_in", e.points, at(e.start))
		}
		alice := r.as("alice", "MEMBER")
		for _, c := range []struct {
			period         buzzv1.LeaderboardPeriod
			points, events int32
		}{{semester, 19_000_000, 3}, {schoolYr, 23_000_000, 4}, {allTime, 31_000_000, 5}} {
			you := leaderboard(t, alice, c.period, ptr(int32(5))).You
			if you == nil || you.TotalPoints != c.points || you.TotalEvents != c.events {
				t.Errorf("%v: you = %v, want %d points over %d events", c.period, you, c.points, c.events)
			}
		}
	})

	t.Run("nets a removal against the semester of its event, not the day it was logged", func(t *testing.T) {
		r := boardRig(t)
		r.user(t, "bob", ptr("bob"), "MEMBER")
		r.user(t, "carol", ptr("carol"), "MEMBER")
		r.event(t, "fall", at("2031-09-20T18:00:00Z"), false)
		r.event(t, "other", at("2031-09-21T18:00:00Z"), false)
		const logged = "2032-02-01T12:00:00Z"
		r.ledger(t, "bob", "fall", "check_in", 5_000_000, at("2031-09-20T18:00:00Z"))
		r.ledger(t, "bob", "fall", "check_in_removed", -5_000_000, at(logged))
		r.ledger(t, "carol", "fall", "check_in", 5_000_000, at("2031-09-20T18:00:00Z"))
		r.ledger(t, "carol", "other", "check_in", 3_000_000, at("2031-09-21T18:00:00Z"))
		r.ledger(t, "carol", "other", "check_in_removed", -3_000_000, at(logged))

		// Bob has nothing left in fall; the later removal is not a spring debt.
		for _, period := range []buzzv1.LeaderboardPeriod{semester, schoolYr} {
			if you := leaderboard(t, r.as("bob", "MEMBER"), period, nil).You; you != nil {
				t.Errorf("%v: bob is on the board with %v, want off it", period, you)
			}
		}
		you := leaderboard(t, r.as("carol", "MEMBER"), semester, nil).You
		if you == nil || you.TotalPoints != 5_000_000 || you.TotalEvents != 1 {
			t.Errorf("carol = %v, want 5000000 points over 1 event", you)
		}
	})

	t.Run("counts nothing for an archived event", func(t *testing.T) {
		r := boardRig(t)
		r.user(t, "dave", ptr("dave"), "MEMBER")
		r.event(t, "archived", at("2031-09-22T18:00:00Z"), true)
		r.ledger(t, "dave", "archived", "check_in", 7_000_000, at("2031-09-22T18:00:00Z"))
		if you := leaderboard(t, r.as("dave", "MEMBER"), semester, nil).You; you != nil {
			t.Errorf("dave = %v, want nothing", you)
		}
		// Read-time only: restoring the event brings the points back.
		r.exec(t, `UPDATE buzz_event SET "archivedAt" = NULL WHERE id = 'archived'`)
		if you := leaderboard(t, r.as("dave", "MEMBER"), semester, nil).You; you == nil || you.TotalPoints != 7_000_000 {
			t.Errorf("dave after restoring it = %v, want 7000000", you)
		}
	})

	t.Run("hides an opted-out name, keeps the rank, and sends the name to nobody", func(t *testing.T) {
		r := boardRig(t)
		r.user(t, "erin", ptr("Erin Hidden"), "MEMBER")
		r.user(t, "frank", ptr("Frank Visible"), "MEMBER")
		r.event(t, "e1", at("2031-10-01T18:00:00Z"), false)
		r.ledger(t, "erin", "e1", "check_in", 2_000_000_000, at("2031-10-01T18:00:00Z"))
		r.ledger(t, "frank", "e1", "check_in", 1_999_000_000, at("2031-10-01T18:00:00Z"))
		erin, frank := r.as("erin", "MEMBER"), r.as("frank", "MEMBER")
		view := func(c buzzv1connect.MemberServiceClient) *buzzv1.MemberServiceLeaderboardResponse {
			return leaderboard(t, c, semester, ptr(int32(5)))
		}

		before := view(frank)
		if before.Top[0].GetName() != "Erin Hidden" || before.Top[1].GetName() != "Frank Visible" {
			t.Errorf("before hiding: %v", before.Top)
		}

		res, err := erin.SetLeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetLeaderboardPreferenceRequest{HideName: ptr(true)}))
		if got := must(t, res, err); !got.HideName {
			t.Errorf("set = %v, want hidden", got)
		}
		pref, err := erin.LeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardPreferenceRequest{}))
		if got := must(t, pref, err); !got.HideName {
			t.Errorf("preference = %v, want hidden", got)
		}

		seenByFrank := view(frank)
		if e := seenByFrank.Top[0]; e.Rank != 1 || e.Name != nil || !e.Anonymous || e.IsYou {
			t.Errorf("top = %v, want rank 1, no name, anonymous, not you", e)
		}
		// Frank stays second: hiding a name does not shift anyone's rank.
		if seenByFrank.You.Rank != 2 {
			t.Errorf("frank's rank = %d, want 2", seenByFrank.You.Rank)
		}
		if strings.Contains(protojson.Format(seenByFrank), "Erin Hidden") {
			t.Error("the hidden name is in what frank sees")
		}
		seenByErin := view(erin)
		if e := seenByErin.Top[0]; e.Rank != 1 || e.Name != nil || !e.Anonymous || !e.IsYou {
			t.Errorf("top = %v, want rank 1, no name, anonymous, you", e)
		}
		if seenByErin.You.Rank != 1 {
			t.Errorf("erin's rank = %d, want 1", seenByErin.You.Rank)
		}

		if _, err := erin.SetLeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetLeaderboardPreferenceRequest{HideName: ptr(false)})); err != nil {
			t.Fatal(err)
		}
		if got := view(frank).Top[0].GetName(); got != "Erin Hidden" {
			t.Errorf("after showing it again the top name is %q", got)
		}
		pref, err = frank.LeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardPreferenceRequest{}))
		if got := must(t, pref, err); got.HideName {
			t.Errorf("frank's preference = %v, want shown", got)
		}
	})

	t.Run("ties share a rank, the next rank skips, and the cut stays at N rows", func(t *testing.T) {
		r := boardRig(t)
		for _, id := range []string{"tiea", "tieb", "tiec", "tied", "tiee"} {
			r.user(t, id, ptr(id), "MEMBER")
		}
		r.event(t, "e1", at("2031-11-10T18:00:00Z"), false)
		for id, points := range map[string]int{"tiea": 900_000_000, "tieb": 500_000_000, "tiec": 500_000_000, "tied": 500_000_000, "tiee": 100_000_000} {
			r.ledger(t, id, "e1", "check_in", points, at("2031-11-10T18:00:00Z"))
		}

		result := leaderboard(t, r.as("tied", "MEMBER"), semester, ptr(int32(3)))
		// Strict N rows: the third tied member falls past the cut.
		if got := ranks(result.Top); !slices.Equal(got, []int32{1, 2, 2}) {
			t.Errorf("top ranks = %v, want [1 2 2]", got)
		}
		// The viewer shares rank 2 whichever side of the cut they fall on.
		if result.You == nil || result.You.Rank != 2 || result.You.TotalPoints != 500_000_000 {
			t.Errorf("you = %v, want rank 2 on 500000000", result.You)
		}

		all := leaderboard(t, r.as("tiee", "MEMBER"), semester, ptr(int32(10)))
		if got := ranks(all.Top); !slices.Equal(got, []int32{1, 2, 2, 2, 5}) {
			t.Errorf("all ranks = %v, want [1 2 2 2 5]", got)
		}
		if all.You.Rank != 5 {
			t.Errorf("you = %v, want rank 5", all.You)
		}
	})

	// Which tied members fill the last of the N rows is points desc, the earlier
	// first ledger row, then the user id.
	t.Run("fills the last row of a tie with the member who scored first, then by id", func(t *testing.T) {
		r := boardRig(t)
		for _, id := range []string{"m-a", "m-b", "m-c"} {
			r.user(t, id, ptr(id), "MEMBER")
		}
		r.event(t, "e1", at("2031-11-10T18:00:00Z"), false)
		r.event(t, "e2", at("2031-11-11T18:00:00Z"), false)
		r.ledger(t, "m-a", "e1", "check_in", 10, at("2031-11-12T18:00:00Z"))
		r.ledger(t, "m-b", "e2", "check_in", 10, at("2031-11-11T18:00:00Z"))
		r.ledger(t, "m-c", "e1", "check_in", 10, at("2031-11-11T18:00:00Z"))

		top := leaderboard(t, r.as("m-a", "MEMBER"), semester, ptr(int32(2))).Top
		var names []string
		for _, e := range top {
			names = append(names, e.GetName())
		}
		// m-b and m-c scored first, m-b by id; m-a is cut but still shares the rank.
		if want := []string{"m-b", "m-c"}; !slices.Equal(names, want) {
			t.Errorf("top = %v, want %v", names, want)
		}
	})

	t.Run("limits in SQL: the top N plus the viewer, never the whole board", func(t *testing.T) {
		r := boardRig(t)
		var members []string
		for _, id := range []string{"ranked0", "ranked1", "ranked2", "ranked3", "ranked4", "ranked5"} {
			r.user(t, id, ptr(id), "MEMBER")
			members = append(members, id)
		}
		// Spring 2032 is inside the school year but outside the semester, so only
		// the year board sees these six.
		r.event(t, "spring", at("2032-03-10T18:00:00Z"), false)
		for i, id := range members {
			r.ledger(t, id, "spring", "check_in", 1_000_000_000-i*1_000_000, at("2032-03-10T18:00:00Z"))
		}
		if len(leaderboard(t, r.as("ranked0", "MEMBER"), semester, nil).Top) != 0 {
			t.Error("the semester board sees a spring event")
		}

		// The statement asks for the top three and the viewer, nothing more.
		rows, err := r.svc.q.Leaderboard(t.Context(), buzz.LeaderboardParams{
			TopN: 3, Viewer: "ranked5", RowLimit: 4,
			FromAt: pgtz(at("2031-08-01T04:00:00Z")), ToAt: pgtz(at("2032-08-01T04:00:00Z")),
		})
		if err != nil || len(rows) != 4 || rows[3].UserID != "ranked5" {
			t.Fatalf("the query returned %d rows, %v, want the top 3 and ranked5", len(rows), err)
		}

		result := leaderboard(t, r.as("ranked5", "MEMBER"), schoolYr, ptr(int32(3)))
		var names []string
		for _, e := range result.Top {
			names = append(names, e.GetName())
		}
		if want := []string{"ranked0", "ranked1", "ranked2"}; !slices.Equal(names, want) || !slices.Equal(ranks(result.Top), []int32{1, 2, 3}) {
			t.Errorf("top = %v, want %v", names, want)
		}
		// Outside the top three and still told the true place.
		if result.You == nil || result.You.TotalEvents != 1 || result.You.Rank != 6 {
			t.Errorf("you = %v, want rank 6 over 1 event", result.You)
		}
		for _, e := range result.Top {
			if e.IsYou {
				t.Error("the viewer is in the top three")
			}
		}
	})

	// The board half of "the card and the board agree on this semester"; the
	// card is event.home's stats, which P17 ports.
	t.Run("reads manual check-ins by the semester of their event", func(t *testing.T) {
		r := boardRig(t)
		r.user(t, "gina", ptr("gina"), "MEMBER")
		for id, e := range map[string]struct {
			start  string
			points int
		}{
			"fallA": {"2031-09-05T18:00:00Z", 10}, "fallB": {"2031-10-05T18:00:00Z", 20},
			"spring": {"2032-02-05T18:00:00Z", 40}, "lastyear": {"2031-03-05T18:00:00Z", 80},
		} {
			r.event(t, id, at(e.start), false)
			r.ledger(t, "gina", id, "manual_check_in", e.points, at(e.start))
		}
		gina := r.as("gina", "MEMBER")
		check := func(label string, period buzzv1.LeaderboardPeriod, points, events int32) {
			t.Helper()
			you := leaderboard(t, gina, period, nil).You
			if points == 0 {
				if you != nil {
					t.Errorf("%s: you = %v, want off the board", label, you)
				}
				return
			}
			if you == nil || you.TotalPoints != points || you.TotalEvents != events {
				t.Errorf("%s: you = %v, want %d points over %d events", label, you, points, events)
			}
		}
		check("fall 2031", semester, 30, 2)
		check("fall 2031, all time", allTime, 150, 4)
		r.svc.now = func() time.Time { return at("2032-02-10T16:00:00Z") }
		check("spring 2032", semester, 40, 1)
		// A new semester with no check-ins yet: nothing on the board, and the
		// all-time total has not moved.
		r.svc.now = func() time.Time { return at("2032-09-01T16:00:00Z") }
		check("fall 2032", semester, 0, 0)
		check("fall 2032, all time", allTime, 150, 4)
	})

	t.Run("takes other sources out of the standings", func(t *testing.T) {
		r := boardRig(t)
		r.user(t, "kin", ptr("kin"), "MEMBER")
		r.event(t, "e1", at("2031-09-05T18:00:00Z"), false)
		r.ledger(t, "kin", "e1", "kin_award", 99, at("2031-09-05T18:00:00Z"))
		r.ledger(t, "kin", "e1", "opening_balance", 99, at("2031-09-05T18:00:00Z"))
		if you := leaderboard(t, r.as("kin", "MEMBER"), allTime, nil).You; you != nil {
			t.Errorf("you = %v, want off the board: only check-ins count", you)
		}
	})

	t.Run("is empty for an empty ledger and names nobody for a nameless member", func(t *testing.T) {
		r := boardRig(t)
		if res := leaderboard(t, r.as("x", "MEMBER"), allTime, nil); len(res.Top) != 0 || res.You != nil {
			t.Errorf("got %v, want an empty board", res)
		}
		r.user(t, "anon", nil, "MEMBER")
		r.event(t, "e1", at("2031-09-05T18:00:00Z"), false)
		r.ledger(t, "anon", "e1", "check_in", 5, at("2031-09-05T18:00:00Z"))
		if got := leaderboard(t, r.as("x", "MEMBER"), allTime, nil).Top[0].GetName(); got != "Member" {
			t.Errorf("name = %q, want Member", got)
		}
	})

	t.Run("takes a limit of 1 to 50, 10 when unset, and the whole of time when no period is sent", func(t *testing.T) {
		r := boardRig(t)
		r.event(t, "e1", at("2031-09-05T18:00:00Z"), false)
		for i := range 12 {
			id := "u" + string(rune('a'+i))
			r.user(t, id, ptr(id), "MEMBER")
			r.ledger(t, id, "e1", "check_in", 100-i, at("2031-09-05T18:00:00Z"))
		}
		viewer := r.as("ua", "MEMBER")
		if n := len(leaderboard(t, viewer, 0, nil).Top); n != 10 {
			t.Errorf("default size = %d, want 10", n)
		}
		if n := len(leaderboard(t, viewer, 0, ptr(int32(1))).Top); n != 1 {
			t.Errorf("size 1 = %d", n)
		}
		for _, body := range []string{`{"limit": 0}`, `{"limit": 51}`, `{"limit": -3}`, `{"period": 9}`} {
			got := r.srv.Post(t, buzzv1connect.MemberServiceLeaderboardProcedure, "ua", "MEMBER", body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", body, got.Status, got.Body)
			}
		}
		if got := r.srv.Post(t, buzzv1connect.MemberServiceLeaderboardProcedure, "ua", "MEMBER", `{"limit": 50}`); got.Status != http.StatusOK {
			t.Errorf("limit 50: got %d %v", got.Status, got.Body)
		}
	})

	t.Run("asks the database once, the hidden names with the standings", func(t *testing.T) {
		r := boardRig(t)
		r.user(t, "erin", ptr("Erin Hidden"), "MEMBER")
		r.user(t, "frank", ptr("Frank Visible"), "MEMBER")
		r.event(t, "e1", at("2031-10-01T18:00:00Z"), false)
		r.ledger(t, "erin", "e1", "check_in", 20, at("2031-10-01T18:00:00Z"))
		r.ledger(t, "frank", "e1", "check_in", 10, at("2031-10-01T18:00:00Z"))
		r.exec(t, `INSERT INTO buzz_leaderboard_preference ("userId", "hideName") VALUES ('erin', true), ('frank', false)`)
		pool, log := testdb.Counted(t, r.pool)
		r.svc.q = buzz.New(pool)

		top := leaderboard(t, r.as("frank", "MEMBER"), semester, nil).Top
		if len(top) != 2 || top[0].Name != nil || !top[0].Anonymous || top[1].GetName() != "Frank Visible" {
			t.Errorf("top = %v, want an anonymous first place and Frank by name", top)
		}
		if got := log.Take(); len(got) != 1 {
			t.Errorf("statements = %v, want one", got)
		}
	})

	t.Run("reads the preference as shown while its table does not exist yet", func(t *testing.T) {
		r := boardRig(t)
		r.user(t, "erin", ptr("Erin"), "MEMBER")
		r.exec(t, `DROP TABLE buzz_leaderboard_preference`)
		pref, err := r.as("erin", "MEMBER").LeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardPreferenceRequest{}))
		if got := must(t, pref, err); got.HideName {
			t.Errorf("preference = %v, want shown", got)
		}
	})

	t.Run("refuses a signed-out caller", func(t *testing.T) {
		r := boardRig(t)
		_, err := r.anonymous().Leaderboard(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardRequest{}))
		rpctest.Refused(t, "leaderboard", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		_, err = r.anonymous().SetLeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetLeaderboardPreferenceRequest{HideName: ptr(true)}))
		rpctest.Refused(t, "setLeaderboardPreference", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		_, err = r.anonymous().LeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardPreferenceRequest{}))
		rpctest.Refused(t, "leaderboardPreference", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
		if n := r.count(t, `SELECT count(*) FROM buzz_leaderboard_preference`) + r.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
			t.Errorf("a refused call left %d rows", n)
		}
	})
}

func TestLeaderboardPreference(t *testing.T) {
	t.Run("starts shown and needs no row", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "fresh", nil, "MEMBER")
		res, err := r.as("fresh", "MEMBER").LeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceLeaderboardPreferenceRequest{}))
		if got := must(t, res, err); got.HideName {
			t.Errorf("got %v, want shown", got)
		}
		if n := r.count(t, `SELECT count(*) FROM buzz_leaderboard_preference`); n != 0 {
			t.Errorf("reading wrote %d rows", n)
		}
	})

	t.Run("rejects a body that is not a boolean", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "ada", nil, "MEMBER")
		for name, body := range map[string]string{
			"a string":  `{"hideName": "yes"}`,
			"a missing": `{}`,
			"a null":    `{"hideName": null}`,
		} {
			got := r.srv.Post(t, buzzv1connect.MemberServiceSetLeaderboardPreferenceProcedure, "ada", "MEMBER", body)
			if got.Status != http.StatusBadRequest || got.Body["code"] != "invalid_argument" {
				t.Errorf("%s: got %d %v, want 400 invalid_argument", name, got.Status, got.Body)
			}
		}
		// Refused before the handler, so no token was spent and nothing written.
		if n := r.count(t, `SELECT count(*) FROM buzz_leaderboard_preference`) + r.count(t, `SELECT count(*) FROM buzz_rate_limit`); n != 0 {
			t.Errorf("a refused body left %d rows", n)
		}
	})

	t.Run("spends the TypeScript key and refuses the 21st save in a minute", func(t *testing.T) {
		r := newRig(t)
		r.user(t, "ada", nil, "MEMBER")
		r.user(t, "grace", nil, "MEMBER")
		save := func(id string, hide bool) error {
			_, err := r.as(id, "MEMBER").SetLeaderboardPreference(t.Context(), connect.NewRequest(&buzzv1.MemberServiceSetLeaderboardPreferenceRequest{HideName: &hide}))
			return err
		}
		if err := save("ada", true); err != nil {
			t.Fatal(err)
		}
		if n := r.count(t, `SELECT count FROM buzz_rate_limit WHERE key = 'leaderboard-pref:ada'`); n != 1 {
			t.Fatalf("leaderboard-pref:ada = %d, want 1", n)
		}
		// The limit is 20 a minute: put the window at it instead of spending 19 calls.
		r.exec(t, `UPDATE buzz_rate_limit SET count = 20 WHERE key = 'leaderboard-pref:ada'`)
		rpctest.Refused(t, "the 21st save", save("ada", false), connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
		var hide bool
		if err := r.pool.QueryRow(t.Context(), `SELECT "hideName" FROM buzz_leaderboard_preference WHERE "userId" = 'ada'`).Scan(&hide); err != nil || !hide {
			t.Errorf("a refused save changed the row: %v, %v", hide, err)
		}
		if err := save("grace", true); err != nil {
			t.Errorf("another member's save was refused: %v", err)
		}
	})
}
