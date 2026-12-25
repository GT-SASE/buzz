package election

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	flow "github.com/GT-SASE/buzz/sites/backend/internal/election"
	"github.com/GT-SASE/buzz/sites/backend/internal/election/electiontest"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

func TestCreateOpensAnElectionForNominations(t *testing.T) {
	// ports: elections-v2 "officer audit rows record create, review, delete and phase changes by the officer who made them" (create)
	r := newRig(t)
	boss := r.officer(t, "boss")
	opens, closes, three := when(day), when(2*day), int32(3)

	res := do(t, boss.Create, &buzzv1.ElectionServiceCreateRequest{
		Title: "  Board 2027  ", Positions: []string{"President", " Treasurer "}, OpensAt: opens, ClosesAt: closes, MinCheckIns: &three,
	})

	if res.Title != "Board 2027" || res.Year != terms.SchoolYear(time.Now()) || res.Phase != buzzv1.ElectionPhase_ELECTION_PHASE_NOMINATING || res.MinCheckIns != 3 {
		t.Errorf("created %v, want a trimmed title, this school year, nominating and the rule of 3", res)
	}
	if res.CreatedById == nil || *res.CreatedById != "boss" || res.CreatedAt == nil || res.UpdatedAt == nil || res.RollFrozenAt != nil {
		t.Errorf("created %v, want the officer, both stamps and no frozen list", res)
	}
	if !res.OpensAt.AsTime().Equal(opens.AsTime().Truncate(time.Millisecond)) || !res.ClosesAt.AsTime().Equal(closes.AsTime().Truncate(time.Millisecond)) {
		t.Errorf("times = %v %v, want what was sent, in whole milliseconds", res.OpensAt, res.ClosesAt)
	}
	// Told after the commit: the election was stored as nominating when the announcer ran.
	if r.sent.Count() != 1 || r.sent.Calls[0].Phase != flow.Nominating || r.sent.Calls[0].Stored != "nominating" || res.Notice.Channel != buzzv1.NoticeChannel_NOTICE_CHANNEL_POSTED {
		t.Errorf("announcements = %+v, notice = %v, want one, after the commit", r.sent.Calls, res.Notice)
	}

	rows, err := r.pool.Query(t.Context(), `SELECT title FROM buzz_election_position WHERE "electionId" = $1 ORDER BY "sortOrder"`, res.Id)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, title)
	}
	rows.Close()
	if !slices.Equal(titles, []string{"President", "Treasurer"}) {
		t.Errorf("positions = %v, want them trimmed, in order", titles)
	}

	a := r.onlyAudit(t, "election.create", res.Id)
	iso := func(ts interface{ AsTime() time.Time }) string {
		return ts.AsTime().UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	}
	if a.Actor != "boss" || a.TargetType != "election" || a.Label != "Board 2027" || a.Before != nil ||
		a.After["positions"] != float64(2) || a.After["opensAt"] != iso(opens) || a.After["closesAt"] != iso(closes) || a.After["minCheckIns"] != float64(3) {
		t.Errorf("audit row = %+v, want the officer, the label and the shape of what they made", a)
	}

	// Left out, the rule is one check-in and the times are not set.
	plain := do(t, boss.Create, &buzzv1.ElectionServiceCreateRequest{Title: "Plain", Positions: []string{"Chair"}})
	if plain.MinCheckIns != 1 || plain.OpensAt != nil || plain.ClosesAt != nil {
		t.Errorf("plain election = %v, want one check-in and no times", plain)
	}
	if b := r.onlyAudit(t, "election.create", plain.Id); b.After["opensAt"] != nil || b.After["closesAt"] != nil || b.After["minCheckIns"] != float64(1) {
		t.Errorf("plain audit after = %v, want null times and the rule of 1", b.After)
	}
}

func TestCreateChecksWhatZodChecked(t *testing.T) {
	// zod: title trim().min(1).max(120), positions min(1).max(20) of trim().min(1).max(80), the schedule
	r := newRig(t)
	boss := r.officer(t, "boss")
	many := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = "Position " + strings.Repeat("x", i%5) + string(rune('A'+i))
		}
		return out
	}
	for name, tc := range map[string]struct {
		req    *buzzv1.ElectionServiceCreateRequest
		fields []string
	}{
		"a blank title":                       {&buzzv1.ElectionServiceCreateRequest{Title: " \t ", Positions: []string{"P"}}, []string{"title"}},
		"a title of 121 characters":           {&buzzv1.ElectionServiceCreateRequest{Title: strings.Repeat("a", 121), Positions: []string{"P"}}, []string{"title"}},
		"121 emoji, a character each":         {&buzzv1.ElectionServiceCreateRequest{Title: strings.Repeat("\U0001F600", 121), Positions: []string{"P"}}, []string{"title"}},
		"81 emoji in a position":              {&buzzv1.ElectionServiceCreateRequest{Title: "T", Positions: []string{strings.Repeat("\U0001F600", 81)}}, []string{"positions"}},
		"no positions":                        {&buzzv1.ElectionServiceCreateRequest{Title: "T"}, []string{"positions"}},
		"21 positions":                        {&buzzv1.ElectionServiceCreateRequest{Title: "T", Positions: many(21)}, []string{"positions"}},
		"a blank position":                    {&buzzv1.ElectionServiceCreateRequest{Title: "T", Positions: []string{"A", "  "}}, []string{"positions"}},
		"a position of 81 characters":         {&buzzv1.ElectionServiceCreateRequest{Title: "T", Positions: []string{strings.Repeat("a", 81)}}, []string{"positions"}},
		"a title and the positions together":  {&buzzv1.ElectionServiceCreateRequest{Title: ""}, []string{"title", "positions"}},
		"a minimum of no check-ins":           {&buzzv1.ElectionServiceCreateRequest{Title: "T", Positions: []string{"P"}, MinCheckIns: new(int32)}, []string{"min_check_ins"}},
		"a minimum of more than 50 check-ins": {&buzzv1.ElectionServiceCreateRequest{Title: "T", Positions: []string{"P"}, MinCheckIns: ptr(int32(51))}, []string{"min_check_ins"}},
	} {
		violated(t, name, try(boss.Create, tc.req), tc.fields...)
	}
	if n := r.count(t, `SELECT count(*) FROM buzz_election`); n != 0 {
		t.Errorf("elections after refused calls = %d, want none", n)
	}

	// Edges that are allowed. zod 4 counts characters, not UTF-16 units: an emoji
	// is one, so 120 of them fill a title and 80 a position.
	for name, req := range map[string]*buzzv1.ElectionServiceCreateRequest{
		"120 emoji in a title and 80 in a position": {Title: strings.Repeat("\U0001F600", 120), Positions: []string{strings.Repeat("\U0001F600", 80)}},
		"20 positions": {Title: "T", Positions: many(20), MinCheckIns: ptr(int32(50))},
	} {
		if err := try(boss.Create, req); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	rpctest.Refused(t, "a closing time that has passed", try(boss.Create, &buzzv1.ElectionServiceCreateRequest{Title: "T", Positions: []string{"P"}, ClosesAt: when(-time.Minute)}),
		connect.CodeInvalidArgument, "The closing time has to be in the future.")
	rpctest.Refused(t, "closing before opening", try(boss.Create, &buzzv1.ElectionServiceCreateRequest{Title: "T", Positions: []string{"P"}, OpensAt: when(2 * day), ClosesAt: when(day)}),
		connect.CodeInvalidArgument, "Voting has to close after it opens.")
}

func ptr[T any](v T) *T { return &v }

func TestConfigureChangesTheScheduleAndOnlyClosingMovesWhileVoting(t *testing.T) {
	// ports: elections-v2 "is configured by officers: times must make sense and only closing moves while voting"
	r := newRig(t)
	boss := r.officer(t, "boss")
	r.member(t, "runner", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Candidates: []string{"runner"}})
	configure := func(req *buzzv1.ElectionServiceConfigureRequest) error {
		req.ElectionId = e.ID
		return try(boss.Configure, req)
	}

	rpctest.Refused(t, "closing before opening", configure(&buzzv1.ElectionServiceConfigureRequest{OpensAt: when(2 * day), ClosesAt: when(day)}),
		connect.CodeInvalidArgument, "Voting has to close after it opens.")
	rpctest.Refused(t, "a closing time that has passed", configure(&buzzv1.ElectionServiceConfigureRequest{ClosesAt: when(-time.Minute)}),
		connect.CodeInvalidArgument, "The closing time has to be in the future.")

	opens, closes := when(day), when(2*day)
	saved := do(t, boss.Configure, &buzzv1.ElectionServiceConfigureRequest{ElectionId: e.ID, OpensAt: opens, ClosesAt: closes, MinCheckIns: ptr(int32(3))})
	if saved.Id != e.ID || saved.MinCheckIns != 3 || !saved.OpensAt.AsTime().Equal(opens.AsTime().Truncate(time.Millisecond)) {
		t.Errorf("saved %v, want the election with the schedule sent", saved)
	}
	a := r.onlyAudit(t, "election.configure", e.ID)
	if a.Actor != "boss" || a.Label != "Board" || a.Before["opensAt"] != nil || a.Before["minCheckIns"] != float64(1) ||
		a.After["opensAt"] != opens.AsTime().UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z") || a.After["minCheckIns"] != float64(3) {
		t.Errorf("audit row = %+v, want the schedule before and after", a)
	}

	// A time left out is kept; one cleared is NULL; both at once is not a request.
	kept := do(t, boss.Configure, &buzzv1.ElectionServiceConfigureRequest{ElectionId: e.ID, MinCheckIns: ptr(int32(1))})
	if kept.OpensAt == nil || kept.ClosesAt == nil || kept.MinCheckIns != 1 {
		t.Errorf("after changing only the rule: %v, want both times kept", kept)
	}
	cleared := do(t, boss.Configure, &buzzv1.ElectionServiceConfigureRequest{ElectionId: e.ID, ClearOpensAt: true})
	if cleared.OpensAt != nil || cleared.ClosesAt == nil {
		t.Errorf("after clearing the opening time: %v, want only it cleared", cleared)
	}
	violated(t, "a time and its clear switch", configure(&buzzv1.ElectionServiceConfigureRequest{OpensAt: when(day), ClearOpensAt: true}), "opens_at")
	violated(t, "both", configure(&buzzv1.ElectionServiceConfigureRequest{OpensAt: when(day), ClearOpensAt: true, ClosesAt: when(2 * day), ClearClosesAt: true}), "opens_at", "closes_at")
	violated(t, "no check-ins", configure(&buzzv1.ElectionServiceConfigureRequest{MinCheckIns: new(int32)}), "min_check_ins")

	r.open(t, e.ID)
	rpctest.Refused(t, "changing the rule once voting opens", configure(&buzzv1.ElectionServiceConfigureRequest{MinCheckIns: ptr(int32(5))}),
		connect.CodeInvalidArgument, "The voter list is frozen once voting opens. Only the closing time can change.")
	rpctest.Refused(t, "changing the opening time once voting opens", configure(&buzzv1.ElectionServiceConfigureRequest{OpensAt: when(day)}),
		connect.CodeInvalidArgument, "The voter list is frozen once voting opens. Only the closing time can change.")
	rpctest.Refused(t, "a closing time that has passed while voting", configure(&buzzv1.ElectionServiceConfigureRequest{ClosesAt: when(-time.Minute)}),
		connect.CodeInvalidArgument, "The closing time has to be in the future.")
	extended := do(t, boss.Configure, &buzzv1.ElectionServiceConfigureRequest{ElectionId: e.ID, ClosesAt: when(5 * day)})
	if extended.ClosesAt.AsTime().Before(time.Now().Add(4 * day)) {
		t.Errorf("closing time after extending = %v, want about 5 days ahead", extended.ClosesAt.AsTime())
	}
	if after := do(t, boss.Configure, &buzzv1.ElectionServiceConfigureRequest{ElectionId: e.ID, ClearClosesAt: true}); after.ClosesAt != nil {
		t.Errorf("closing time after clearing it = %v, want none", after.ClosesAt)
	}

	for _, to := range []flow.Phase{flow.Closed, flow.Published} {
		if err := r.advance(t, e.ID, to); err != nil {
			t.Fatal(err)
		}
		rpctest.Refused(t, "configuring a "+string(to)+" election", configure(&buzzv1.ElectionServiceConfigureRequest{ClosesAt: when(day)}),
			connect.CodeInvalidArgument, "This election is over; its schedule is fixed.")
	}
	rpctest.Refused(t, "an unknown election", try(boss.Configure, &buzzv1.ElectionServiceConfigureRequest{ElectionId: "nope"}), connect.CodeNotFound, "Election not found.")
}

func TestPositionsCanChangeUntilVotingOpens(t *testing.T) {
	// ports: elections-v2 "positions can be added, renamed and removed until voting opens, then are locked"
	r := newRig(t)
	boss := r.officer(t, "boss")
	r.member(t, "runner", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Positions: []string{"President", "Treasurer"}, Candidates: []string{"runner"}})
	only := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Single", Positions: []string{"Only"}})

	added := do(t, boss.AddPosition, &buzzv1.ElectionServiceAddPositionRequest{ElectionId: e.ID, Title: " Secretary "})
	if added.Title != "Secretary" {
		t.Errorf("added position = %q, want it trimmed", added.Title)
	}
	if got := r.count(t, `SELECT "sortOrder" FROM buzz_election_position WHERE id = $1`, added.Id); got != 2 {
		t.Errorf("sortOrder of the new position = %d, want it last (2)", got)
	}
	renamed := do(t, boss.RenamePosition, &buzzv1.ElectionServiceRenamePositionRequest{PositionId: added.Id, Title: "Historian"})
	if renamed.Id != added.Id || renamed.Title != "Historian" {
		t.Errorf("renamed %v, want the position under its new title", renamed)
	}
	removed := do(t, boss.RemovePosition, &buzzv1.ElectionServiceRemovePositionRequest{PositionId: e.Positions[1]})
	if removed.Id != e.Positions[1] {
		t.Errorf("removed %v, want the position asked for", removed)
	}
	var titles []string
	for _, p := range listed(t, boss, e.ID).Positions {
		titles = append(titles, p.Title)
	}
	if !slices.Equal(titles, []string{"President", "Historian"}) {
		t.Errorf("positions = %v, want President and Historian", titles)
	}

	audits := r.audits(t, "election.edit_positions", e.ID)
	if len(audits) != 3 {
		t.Fatalf("edit_positions audit rows = %d, want 3", len(audits))
	}
	if a := audits[0]; a.Actor != "boss" || a.Label != "Board" || a.Before != nil || a.After["added"] != "Secretary" {
		t.Errorf("audit of the addition = %+v", a)
	}
	if a := audits[1]; a.Before["renamed"] != "Secretary" || a.After["renamed"] != "Historian" {
		t.Errorf("audit of the rename = %+v", a)
	}
	if a := audits[2]; a.Before["removed"] != "Treasurer" || a.After != nil {
		t.Errorf("audit of the removal = %+v", a)
	}

	rpctest.Refused(t, "removing the only position", try(boss.RemovePosition, &buzzv1.ElectionServiceRemovePositionRequest{PositionId: only.Positions[0]}),
		connect.CodeInvalidArgument, "An election needs at least one position.")
	violated(t, "a blank title", try(boss.AddPosition, &buzzv1.ElectionServiceAddPositionRequest{ElectionId: e.ID, Title: "  "}), "title")
	violated(t, "a title of 81 characters", try(boss.RenamePosition, &buzzv1.ElectionServiceRenamePositionRequest{PositionId: added.Id, Title: strings.Repeat("a", 81)}), "title")
	rpctest.Refused(t, "renaming an unknown position", try(boss.RenamePosition, &buzzv1.ElectionServiceRenamePositionRequest{PositionId: "nope", Title: "X"}), connect.CodeNotFound, "Position not found.")
	rpctest.Refused(t, "removing an unknown position", try(boss.RemovePosition, &buzzv1.ElectionServiceRemovePositionRequest{PositionId: "nope"}), connect.CodeNotFound, "Position not found.")
	rpctest.Refused(t, "adding to an unknown election", try(boss.AddPosition, &buzzv1.ElectionServiceAddPositionRequest{ElectionId: "nope", Title: "X"}),
		connect.CodeInvalidArgument, "Positions are locked once voting opens.")

	// 20 at most.
	for i := len(titles); i < 20; i++ {
		do(t, boss.AddPosition, &buzzv1.ElectionServiceAddPositionRequest{ElectionId: e.ID, Title: "Extra"})
	}
	rpctest.Refused(t, "a 21st position", try(boss.AddPosition, &buzzv1.ElectionServiceAddPositionRequest{ElectionId: e.ID, Title: "One too many"}),
		connect.CodeInvalidArgument, "An election has at most 20 positions.")

	r.open(t, e.ID)
	for name, err := range map[string]error{
		"adding":   try(boss.AddPosition, &buzzv1.ElectionServiceAddPositionRequest{ElectionId: e.ID, Title: "Late"}),
		"renaming": try(boss.RenamePosition, &buzzv1.ElectionServiceRenamePositionRequest{PositionId: added.Id, Title: "Renamed"}),
		"removing": try(boss.RemovePosition, &buzzv1.ElectionServiceRemovePositionRequest{PositionId: added.Id}),
	} {
		rpctest.Refused(t, name+" once voting opened", err, connect.CodeInvalidArgument, "Positions are locked once voting opens.")
	}
	if got := len(r.audits(t, "election.edit_positions", e.ID)); got != 3+18 {
		t.Errorf("edit_positions audit rows = %d, want only the changes that were made", got)
	}
}

func TestReviewingACandidateIsAuditedWithWhoTheyAre(t *testing.T) {
	// ports: elections-v2 "officer audit rows record create, review, delete and phase changes by the officer who made them" (review)
	r := newRig(t)
	boss := r.officer(t, "boss")
	named, nameless := r.member(t, "named", 0), r.member(t, "nameless", 0)
	r.exec(t, `UPDATE buzz_user SET name = 'Ada Runner' WHERE id = 'named'`)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{})
	one := do(t, named.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: e.Positions[0], Statement: "Hello"})
	two := do(t, nameless.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: e.Positions[0], Statement: "Hi"})

	for _, step := range []struct {
		id     string
		status buzzv1.CandidateStatus
		word   string
	}{
		{one.Id, buzzv1.CandidateStatus_CANDIDATE_STATUS_APPROVED, "approved"},
		{one.Id, buzzv1.CandidateStatus_CANDIDATE_STATUS_REJECTED, "rejected"},
		{one.Id, buzzv1.CandidateStatus_CANDIDATE_STATUS_PENDING, "pending"},
		{two.Id, buzzv1.CandidateStatus_CANDIDATE_STATUS_APPROVED, "approved"},
	} {
		got := do(t, boss.SetCandidateStatus, &buzzv1.ElectionServiceSetCandidateStatusRequest{CandidateId: step.id, Status: step.status})
		if got.Id != step.id || got.Status != step.status {
			t.Errorf("review answered %v, want the candidate with status %s", got, step.word)
		}
		if stored := r.count(t, `SELECT count(*) FROM buzz_election_candidate WHERE id = $1 AND status = $2`, step.id, step.word); stored != 1 {
			t.Errorf("candidate %s is not %s in the table", step.id, step.word)
		}
	}
	rows := r.audits(t, "election.review_candidate", e.ID)
	if len(rows) != 4 {
		t.Fatalf("review audit rows = %d, want 4", len(rows))
	}
	for i, want := range []struct{ before, after, who, id string }{
		{"pending", "approved", "Ada Runner", "named"}, {"approved", "rejected", "Ada Runner", "named"}, {"rejected", "pending", "Ada Runner", "named"},
		// A member with no name is told by their email.
		{"pending", "approved", "nameless@gatech.edu", "nameless"},
	} {
		a := rows[i]
		if a.Actor != "boss" || a.TargetType != "election" || a.Label != "Board" || a.Before["status"] != want.before || a.After["status"] != want.after || a.After["candidate"] != want.who || a.After["candidateUserId"] != want.id {
			t.Errorf("review audit %d = %+v, want %+v", i, a, want)
		}
	}
	rpctest.Refused(t, "an unknown candidate", review(boss, "nope", buzzv1.CandidateStatus_CANDIDATE_STATUS_APPROVED), connect.CodeNotFound, "Candidate not found.")
	if err := try(boss.SetCandidateStatus, &buzzv1.ElectionServiceSetCandidateStatusRequest{CandidateId: one.Id}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("no status answered %v, want invalid_argument", err)
	}
}

func TestOfficerWritesArrivingAsVotingOpensAreRefused(t *testing.T) {
	// ports: election-nomination-race "refuses an approval that arrives as voting opens", and the same for
	// what an officer does to an election whose phase is being flipped: positions, the schedule and delete
	// (the TypeScript reads the phase of a delete before it takes the lock).
	for name, tc := range map[string]struct {
		message string
		call    func(boss buzzv1connect.ElectionServiceClient, e electiontest.Election, candidate string) error
		kept    string // a query that counts 1 when the write did not land
	}{
		"an approval": {
			"The ballot is locked once voting opens.",
			func(boss buzzv1connect.ElectionServiceClient, _ electiontest.Election, candidate string) error {
				return review(boss, candidate, buzzv1.CandidateStatus_CANDIDATE_STATUS_APPROVED)
			},
			`SELECT count(*) FROM buzz_election_candidate WHERE status = 'pending'`,
		},
		"adding a position": {
			"Positions are locked once voting opens.",
			func(boss buzzv1connect.ElectionServiceClient, e electiontest.Election, _ string) error {
				return try(boss.AddPosition, &buzzv1.ElectionServiceAddPositionRequest{ElectionId: e.ID, Title: "Late"})
			},
			`SELECT count(*) = 2 FROM buzz_election_position`,
		},
		"renaming a position": {
			"Positions are locked once voting opens.",
			func(boss buzzv1connect.ElectionServiceClient, e electiontest.Election, _ string) error {
				return try(boss.RenamePosition, &buzzv1.ElectionServiceRenamePositionRequest{PositionId: e.Positions[0], Title: "Late"})
			},
			`SELECT count(*) FROM buzz_election_position WHERE title = 'President'`,
		},
		"removing a position": {
			"Positions are locked once voting opens.",
			func(boss buzzv1connect.ElectionServiceClient, e electiontest.Election, _ string) error {
				return try(boss.RemovePosition, &buzzv1.ElectionServiceRemovePositionRequest{PositionId: e.Positions[0]})
			},
			`SELECT count(*) = 2 FROM buzz_election_position`,
		},
		"a change of the rule": {
			"The voter list is frozen once voting opens. Only the closing time can change.",
			func(boss buzzv1connect.ElectionServiceClient, e electiontest.Election, _ string) error {
				return try(boss.Configure, &buzzv1.ElectionServiceConfigureRequest{ElectionId: e.ID, MinCheckIns: ptr(int32(9))})
			},
			`SELECT count(*) FROM buzz_election WHERE "minCheckIns" = 1`,
		},
		"a delete": {
			"Only an election still taking nominations can be deleted.",
			func(boss buzzv1connect.ElectionServiceClient, e electiontest.Election, _ string) error {
				return try(boss.Delete, &buzzv1.ElectionServiceDeleteRequest{ElectionId: e.ID})
			},
			`SELECT count(*) FROM buzz_election`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			boss := r.officer(t, "boss")
			runner := r.member(t, "runner", 0)
			e := electiontest.Elect(t, r.pool, electiontest.Spec{Positions: []string{"President", "Treasurer"}})
			nominated := do(t, runner.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: e.Positions[0], Statement: "Approve me."})

			err := whileFlipping(t, r.pool, e.ID, "voting", func() error { return tc.call(boss, e, nominated.Id) })

			rpctest.Refused(t, name, err, connect.CodeInvalidArgument, tc.message)
			if n := r.count(t, `SELECT (`+tc.kept+`)::int`); n != 1 {
				t.Errorf("%s: the write landed (%s = %d)", name, tc.kept, n)
			}
			if got := len(r.audits(t, "election.review_candidate", "")) + len(r.audits(t, "election.edit_positions", "")) +
				len(r.audits(t, "election.configure", "")) + len(r.audits(t, "election.delete", "")); got != 0 {
				t.Errorf("%s: %d audit rows of a write that was refused", name, got)
			}
		})
	}
}

func TestDeleteOnlyRemovesAnElectionStillTakingNominations(t *testing.T) {
	// ports: elections.integration "only deletes an election that is still taking nominations"
	r := newRig(t)
	boss := r.officer(t, "boss")
	r.member(t, "runner", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Special", Candidates: []string{"runner"}})
	voting := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Voting", Phase: "voting", Candidates: []string{"runner"}})

	res := do(t, boss.Delete, &buzzv1.ElectionServiceDeleteRequest{ElectionId: e.ID})
	if res.Id != e.ID {
		t.Errorf("deleted %v, want the election", res)
	}
	for query, id := range map[string]string{
		`SELECT count(*) FROM buzz_election WHERE id = $1`:                    e.ID,
		`SELECT count(*) FROM buzz_election_position WHERE "electionId" = $1`: e.ID,
		`SELECT count(*) FROM buzz_election_candidate WHERE id = $1`:          e.Candidates[0],
	} {
		if got := r.count(t, query, id); got != 0 {
			t.Errorf("%s = %d for the deleted election, want none", query, got)
		}
	}
	if a := r.onlyAudit(t, "election.delete", e.ID); a.Actor != "boss" || a.Label != "Special" || a.Before != nil || a.After != nil {
		t.Errorf("audit row = %+v, want the officer and the title", a)
	}
	for _, one := range listOf(t, boss, "") {
		if one.Id == e.ID {
			t.Error("the deleted election is still in the officer list")
		}
	}

	rpctest.Refused(t, "deleting a voting election", try(boss.Delete, &buzzv1.ElectionServiceDeleteRequest{ElectionId: voting.ID}),
		connect.CodeInvalidArgument, "Only an election still taking nominations can be deleted.")
	if got := r.count(t, `SELECT count(*) FROM buzz_election WHERE id = $1`, voting.ID); got != 1 {
		t.Error("an election that was voting was deleted")
	}
	rpctest.Refused(t, "an unknown election", try(boss.Delete, &buzzv1.ElectionServiceDeleteRequest{ElectionId: "nope"}), connect.CodeNotFound, "Election not found.")
}

func TestOfficerAuditRowsNameTheOfficerWhoActed(t *testing.T) {
	// ports: elections-v2 "officer audit rows record create, review, delete and phase changes by the officer who made them"
	r := newRig(t)
	boss := r.officer(t, "boss")
	runner := r.member(t, "runner", 1)
	created := do(t, boss.Create, &buzzv1.ElectionServiceCreateRequest{Title: "Audit", Positions: []string{"President"}})
	position := listed(t, boss, created.Id).Positions[0].Id
	candidate := do(t, runner.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: position, Statement: "Hello"})
	if err := review(boss, candidate.Id, buzzv1.CandidateStatus_CANDIDATE_STATUS_APPROVED); err != nil {
		t.Fatal(err)
	}
	do(t, boss.Delete, &buzzv1.ElectionServiceDeleteRequest{ElectionId: created.Id})

	rows, err := r.pool.Query(t.Context(), `SELECT action, "actorId" FROM buzz_audit_log WHERE "targetId" = $1 ORDER BY action`, created.Id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var action, actor string
		if err := rows.Scan(&action, &actor); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, action)
		if actor != "boss" {
			t.Errorf("%s was audited as %q, want the officer", action, actor)
		}
	}
	if !slices.Equal(actions, []string{"election.create", "election.delete", "election.review_candidate"}) {
		t.Errorf("audit actions = %v, want create, delete and review_candidate", actions)
	}
}

func TestListCountsShowOnlyForClosedOrPublishedElections(t *testing.T) {
	// ports: election-phases "officer list shows counts only for closed or published elections"
	r := newRig(t)
	boss := r.officer(t, "boss")
	for _, id := range []string{"voter-a", "voter-b", "voter-c", "cand-a", "cand-b"} {
		rpctest.User(t, r.pool, id, "MEMBER")
	}
	both := []string{"cand-a", "cand-b"}
	voting := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "voting", Phase: "voting", Candidates: both})
	published := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "published", Phase: "published", Candidates: both})
	for _, v := range []struct {
		e         electiontest.Election
		voter     string
		candidate int
	}{
		{voting, "voter-a", 0}, {voting, "voter-b", 0}, {voting, "voter-c", 1},
		{published, "voter-a", 1}, {published, "voter-b", 1},
	} {
		r.exec(t, `INSERT INTO buzz_election_voter ("electionId", "positionId", "voterId") VALUES ($1, $2, $3)`, v.e.ID, v.e.Positions[0], v.voter)
		r.exec(t, `INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ($1, $2)`, v.e.Positions[0], v.e.Candidates[v.candidate])
	}

	counts := func(e *buzzv1.ElectionServiceListResponse_Election) map[string]string {
		out := map[string]string{}
		for _, c := range e.Positions[0].Candidates {
			out[c.Statement] = "none"
			if c.Votes != nil {
				out[c.Statement] = strconv.Itoa(int(*c.Votes))
			}
		}
		return out
	}
	check := func() {
		t.Helper()
		// Turnout shows throughout; per-candidate counts do not while voting.
		v := listed(t, boss, voting.ID)
		if v.Positions[0].Voters != 3 || counts(v)["vote cand-a"] != "none" || counts(v)["vote cand-b"] != "none" {
			t.Errorf("voting election: %d voters and %v, want turnout and no counts", v.Positions[0].Voters, counts(v))
		}
		p := listed(t, boss, published.ID)
		if p.Positions[0].Voters != 2 || counts(p)["vote cand-a"] != "0" || counts(p)["vote cand-b"] != "2" {
			t.Errorf("published election: %d voters and %v, want 2 and the counts", p.Positions[0].Voters, counts(p))
		}
		if v.RollSize != nil {
			t.Errorf("roll size of an election with no frozen list = %d, want none", *v.RollSize)
		}
	}
	check()
	// A member who is deleted changes no tally (and no ballot says who they were).
	r.exec(t, `DELETE FROM buzz_user WHERE id = 'voter-a'`)
	check()
}

func TestListSaysWhyAnElectionIsStuckAndOpensADueOne(t *testing.T) {
	// ports: elections-v2 "the lazy flip passes over an election that cannot open without taking a lock, and the officer page says why"
	// ports: elections-v2 "the lazy flip shows the officer list a due election already moved"
	r := newRig(t)
	boss := r.officer(t, "boss")
	runner := r.member(t, "runner", 1)
	past := time.Now().Add(-time.Second)
	stuck := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Stuck", OpensAt: &past})
	due := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Due", OpensAt: &past, Candidates: []string{"runner"}})
	future := time.Now().Add(time.Hour)
	waiting := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Waiting", OpensAt: &future})

	list := listOf(t, boss, "")
	byID := map[string]*buzzv1.ElectionServiceListResponse_Election{}
	for _, e := range list {
		byID[e.Id] = e
	}
	if s := byID[stuck.ID]; s.Stuck == nil || *s.Stuck != flow.NotReady || s.Phase != buzzv1.ElectionPhase_ELECTION_PHASE_NOMINATING {
		t.Errorf("an election that is due with nobody approved = %v, want it stuck for the reason, still nominating", s)
	}
	if d := byID[due.ID]; d.Phase != buzzv1.ElectionPhase_ELECTION_PHASE_VOTING || d.Stuck != nil || d.RollSize == nil {
		t.Errorf("an election that is due with a candidate = %v, want it opened by the list, with its frozen list", d)
	}
	if w := byID[waiting.ID]; w.Stuck != nil || w.Phase != buzzv1.ElectionPhase_ELECTION_PHASE_NOMINATING {
		t.Errorf("an election that is not due = %v, want it left alone and not stuck", w)
	}
	// The notice of the flip is queued with it, and the list answered without it.
	if r.sent.Count() != 0 || r.owedRows(t) != 1 {
		t.Errorf("announced %d, queued %d; want 0 and 1", r.sent.Count(), r.owedRows(t))
	}

	// Approving someone clears it, and the next read opens it.
	nominated := do(t, runner.Nominate, &buzzv1.ElectionServiceNominateRequest{PositionId: stuck.Positions[0], Statement: "Ready."})
	if err := review(boss, nominated.Id, buzzv1.CandidateStatus_CANDIDATE_STATUS_APPROVED); err != nil {
		t.Fatal(err)
	}
	after := listed(t, boss, stuck.ID)
	if after.Stuck != nil || after.Phase != buzzv1.ElectionPhase_ELECTION_PHASE_VOTING {
		t.Errorf("after approving = %v, want it open and not stuck", after)
	}
}

func TestListAndYears(t *testing.T) {
	r := newRig(t)
	boss := r.officer(t, "boss")
	current := terms.SchoolYear(time.Now())
	for _, year := range []string{"2019-2020", "2025-2026", "2019-2020"} {
		r.exec(t, `INSERT INTO buzz_election (year, title) VALUES ($1, $2)`, year, "Old "+year)
	}

	years := do(t, boss.Years, &buzzv1.ElectionServiceYearsRequest{}).Years
	want := []string{current, "2025-2026", "2019-2020"}
	slices.Sort(want)
	slices.Reverse(want)
	want = slices.Compact(want)
	if !slices.Equal(years, want) {
		t.Errorf("years = %v, want %v: every year with an election and this one, newest first", years, want)
	}
	if got := listOf(t, boss, ""); len(got) != 0 {
		t.Errorf("this year's elections = %v, want none: the others are from other years", got)
	}
	old := listOf(t, boss, "2019-2020")
	if len(old) != 2 || old[0].Year != "2019-2020" {
		t.Errorf("elections of 2019-2020 = %v, want the two", old)
	}
	violated(t, "a year that is not a school year", try(boss.List, &buzzv1.ElectionServiceListRequest{Year: ptr("2019")}), "year")
}

func TestExportTallyHoldsCountsAndNoVoter(t *testing.T) {
	// ports: elections-v2 "the tally export is for officers, waits for the close, and holds counts but no voter"
	r := newRig(t)
	boss := r.officer(t, "boss")
	runner := r.member(t, "csv-runner", 1)
	r.member(t, "csv-rival", 1)
	a, b := r.member(t, "csv-a", 1), r.member(t, "csv-b", 1)
	e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Tally", Candidates: []string{"csv-runner", "csv-rival"}})
	first, second := e.Candidates[0], e.Candidates[1]
	export := func() (*buzzv1.ElectionServiceExportTallyResponse, error) {
		res, err := boss.ExportTally(t.Context(), connect.NewRequest(&buzzv1.ElectionServiceExportTallyRequest{ElectionId: e.ID}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	r.open(t, e.ID)
	_, err := export()
	rpctest.Refused(t, "the export while voting", err, connect.CodeInvalidArgument, "The tally can be exported once voting is closed.")

	for _, cast := range []struct {
		voter     buzzv1connect.ElectionServiceClient
		candidate string
	}{{a, first}, {b, first}, {runner, second}} {
		if err := vote(cast.voter, e.Positions[0], cast.candidate); err != nil {
			t.Fatal(err)
		}
	}
	if err := setPhase(boss, e.ID, buzzv1.ElectionPhase_ELECTION_PHASE_CLOSED); err != nil {
		t.Fatal(err)
	}

	res, err := export()
	if err != nil {
		t.Fatal(err)
	}
	// Counts only: neither member who voted for the first candidate is in it.
	text := protojson.Format(res)
	for _, voter := range []string{"csv-a", "csv-b"} {
		if strings.Contains(text, voter) {
			t.Errorf("the export names a voter, %s: %s", voter, text)
		}
	}
	year := terms.SchoolYear(time.Now())
	if res.Title != "Tally" || res.Year != year {
		t.Errorf("export of %q %q, want the election's title and year", res.Title, res.Year)
	}
	var rows [][]any
	for _, row := range res.Rows {
		rows = append(rows, row.AsSlice())
	}
	if len(rows) != 4 {
		t.Fatalf("rows = %v, want the header, two candidates and the turnout", rows)
	}
	if !slices.Equal(rows[0], []any{"Election", "School year", "Position", "Candidate", "Email", "Votes", "Share of ballots"}) {
		t.Errorf("header = %v", rows[0])
	}
	// The counts are numbers and the shares are text, as the TypeScript writes them.
	byEmail := map[any][]any{}
	for _, row := range rows[1:3] {
		byEmail[row[4]] = row
	}
	if got := byEmail["csv-runner@gatech.edu"]; !slices.Equal(got, []any{"Tally", year, "President", "", "csv-runner@gatech.edu", float64(2), "66.7%"}) {
		t.Errorf("row of the candidate with two votes = %v", got)
	}
	if got := byEmail["csv-rival@gatech.edu"]; !slices.Equal(got, []any{"Tally", year, "President", "", "csv-rival@gatech.edu", float64(1), "33.3%"}) {
		t.Errorf("row of the candidate with one vote = %v", got)
	}
	if got := rows[3]; !slices.Equal(got, []any{"Tally", year, "President", "Ballots cast", "of 4 eligible voters", float64(3), ""}) {
		t.Errorf("turnout row = %v, want 3 ballots of 4 eligible voters", got)
	}

	logged := r.onlyAudit(t, "export.election_tally", e.ID)
	if logged.Actor != "boss" || logged.TargetType != "election" || logged.Label != "Tally" || logged.After["rows"] != float64(3) || logged.After["truncated"] != false {
		t.Errorf("audit row = %+v, want the officer, the title and the row count", logged)
	}

	// It is still there once published. Five a minute is the limit, counted under
	// the TypeScript's key and taken before the election is read.
	if err := setPhase(boss, e.ID, buzzv1.ElectionPhase_ELECTION_PHASE_PUBLISHED); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, err := export(); err != nil {
			t.Fatalf("export %d of a published election: %v", i+2, err)
		}
	}
	_, err = export()
	rpctest.Refused(t, "the 6th call of the minute", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	if n := r.count(t, `SELECT count(*) FROM buzz_rate_limit WHERE key = 'export-tally:boss'`); n != 1 {
		t.Errorf("rows under the key export-tally:boss = %d, want 1", n)
	}
	if n := len(r.audits(t, "export.election_tally", e.ID)); n != 4 {
		t.Errorf("export audit rows = %d, want one for each export that was answered", n)
	}
}

func TestExportTallyOfAnUnknownElectionIsNotFound(t *testing.T) {
	r := newRig(t)
	boss := r.officer(t, "boss")
	_, err := boss.ExportTally(t.Context(), connect.NewRequest(&buzzv1.ElectionServiceExportTallyRequest{ElectionId: "nope"}))
	rpctest.Refused(t, "an unknown election", err, connect.CodeNotFound, "Election not found.")
	if n := len(r.audits(t, "export.election_tally", "")); n != 0 {
		t.Errorf("export audit rows = %d, want none for a call that gave nothing out", n)
	}
}

// concurrently runs call on n goroutines released together, and answers what
// each returned.
func concurrently(n int, call func(i int) error) []error {
	start := make(chan struct{})
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			errs[i] = call(i)
		})
	}
	close(start)
	wg.Wait()
	return errs
}

func TestConcurrentPositionEditsKeepTheLimits(t *testing.T) {
	// The TypeScript reads the count of positions under the shared lock, so two
	// calls both read 19 and add, or both read 2 and remove, and leave 21 or none.
	r := newRig(t)
	boss := r.officer(t, "boss")

	t.Run("at most 20 positions", func(t *testing.T) {
		e := electiontest.Elect(t, r.pool, electiontest.Spec{Positions: positionNames(19)})
		errs := concurrently(8, func(int) error {
			return try(boss.AddPosition, &buzzv1.ElectionServiceAddPositionRequest{ElectionId: e.ID, Title: "Extra"})
		})
		added := 0
		for _, err := range errs {
			if err == nil {
				added++
				continue
			}
			rpctest.Refused(t, "an addition that lost the race", err, connect.CodeInvalidArgument, "An election has at most 20 positions.")
		}
		if got := r.count(t, `SELECT count(*) FROM buzz_election_position WHERE "electionId" = $1`, e.ID); got != 20 || added != 1 {
			t.Errorf("%d added, %d positions, want 1 and 20", added, got)
		}
	})

	t.Run("at least one position", func(t *testing.T) {
		e := electiontest.Elect(t, r.pool, electiontest.Spec{Title: "Two", Positions: []string{"A", "B"}})
		errs := concurrently(2, func(i int) error {
			return try(boss.RemovePosition, &buzzv1.ElectionServiceRemovePositionRequest{PositionId: e.Positions[i]})
		})
		removed := 0
		for _, err := range errs {
			if err == nil {
				removed++
				continue
			}
			rpctest.Refused(t, "a removal that lost the race", err, connect.CodeInvalidArgument, "An election needs at least one position.")
		}
		if got := r.count(t, `SELECT count(*) FROM buzz_election_position WHERE "electionId" = $1`, e.ID); got != 1 || removed != 1 {
			t.Errorf("%d removed, %d positions, want 1 and 1", removed, got)
		}
	})
}

func positionNames(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "Position " + strconv.Itoa(i+1)
	}
	return out
}
