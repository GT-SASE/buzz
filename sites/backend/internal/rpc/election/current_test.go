package election

// What Current answers for a seeded school year, pinned to files: the response
// of the call as it was when it ran five queries, kept so the reads behind it
// can change shape without the page changing.

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

var update = flag.Bool("update", false, "rewrite testdata/current-*.json from what Current answers now")

// seedYear writes a school year of elections with a member's whole footprint on
// them, so that every field of the response comes from a row:
//
//   - published: counts show, the voter list is frozen with "me" on it, "me" voted
//     for President and not Treasurer, runs for Treasurer, and was rejected for
//     President;
//   - voting: counts do not show, the list is frozen without "me" (who has the
//     check-ins) and "me" has a pending candidacy for a position nobody else runs for;
//   - nominating: no list yet, so the rule decides: "me" has three counted
//     check-ins, and the minimum is three;
//   - bare: no positions, and a minimum of four that "me" does not meet;
//   - an election of another school year, which holds a ballot, a voter row and a
//     roll row for "me" that must not reach the response.
//
// "me" has 3 counted check-ins and 4 that do not count (one at an archived
// event, one a second before the school year, one on its closing instant, which
// is outside it), and "other" has 5 counted ones, which must not reach "me".
func seedYear(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	year, window := terms.SchoolYear(now), terms.SchoolYearWindow(now)
	exec(`INSERT INTO buzz_user (id, name, email, role) VALUES
		('me', 'Me Member', 'me@gatech.edu', 'MEMBER'), ('other', 'Other One', 'other@gatech.edu', 'MEMBER'),
		('alice', 'Alice', 'alice@gatech.edu', 'MEMBER'), ('bob', NULL, 'bob@gatech.edu', 'MEMBER'),
		('cara', 'Cara', 'cara@gatech.edu', 'MEMBER'), ('officer', 'Officer', 'officer@gatech.edu', 'ADMIN')`)

	// Events: each check-in is at an event of its own (a member checks in once).
	events := []struct {
		id       string
		archived bool
		who      string
		at       time.Time
	}{
		{"ev-1", false, "me", window.From.Add(48 * time.Hour)},
		{"ev-2", false, "me", window.From.Add(72 * time.Hour)},
		{"ev-3", false, "me", window.To.Add(-time.Hour)},
		{"ev-archived", true, "me", window.From.Add(96 * time.Hour)},
		{"ev-before", false, "me", window.From.Add(-time.Second)},
		{"ev-after", false, "me", window.To},
		{"ev-o1", false, "other", window.From.Add(24 * time.Hour)},
		{"ev-o2", false, "other", window.From.Add(25 * time.Hour)},
		{"ev-o3", false, "other", window.From.Add(26 * time.Hour)},
		{"ev-o4", false, "other", window.From.Add(27 * time.Hour)},
		{"ev-o5", false, "other", window.From.Add(28 * time.Hour)},
	}
	for i, e := range events {
		var archivedAt *time.Time
		if e.archived {
			archivedAt = &e.at
		}
		exec(`INSERT INTO buzz_event (id, title, "startsAt", "checkInCode", "createdById", "archivedAt") VALUES ($1, $1, $2, $3, 'officer', $4)`,
			e.id, e.at, "C"+string(rune('A'+i)), archivedAt)
		exec(`INSERT INTO buzz_event_check_in ("eventId", "userId", "pointsEarned", "checkedInAt") VALUES ($1, $2, 10, $3)`, e.id, e.who, e.at)
	}

	// Newest first: nominating, voting, published, bare.
	election := func(id, title, phase string, age time.Duration, minCheckIns int, frozen, opens, closes *time.Time, electionYear string) {
		exec(`INSERT INTO buzz_election (id, year, title, phase, "createdAt", "minCheckIns", "rollFrozenAt", "opensAt", "closesAt") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			id, electionYear, title, phase, now.Add(-age), minCheckIns, frozen, opens, closes)
	}
	frozen := now.Add(-time.Hour)
	opens := time.Date(2099, 1, 1, 12, 0, 0, 123_000_000, time.UTC)
	closes := time.Date(2099, 6, 1, 12, 0, 0, 0, time.UTC)
	election("e-nominating", "Nominating", "nominating", 24*time.Hour, 3, nil, &opens, nil, year)
	election("e-voting", "Voting", "voting", 48*time.Hour, 1, &frozen, nil, &closes, year)
	election("e-published", "Published", "published", 72*time.Hour, 2, &frozen, nil, nil, year)
	election("e-bare", "Bare", "nominating", 96*time.Hour, 4, nil, nil, nil, year)
	election("e-old", "Last year", "published", 24*time.Hour, 1, &frozen, nil, nil, "2000-2001")

	for _, p := range []struct {
		id, election, title string
		order               int
	}{
		{"p-nom-vp", "e-nominating", "Vice President", 0},
		{"p-nom-sec", "e-nominating", "Secretary", 1},
		{"p-vote-chair", "e-voting", "Chair", 0},
		{"p-vote-sec", "e-voting", "Secretary", 1},
		{"p-pub-pres", "e-published", "President", 0},
		{"p-pub-tre", "e-published", "Treasurer", 1},
		{"p-old", "e-old", "President", 0},
	} {
		exec(`INSERT INTO buzz_election_position (id, "electionId", title, "sortOrder") VALUES ($1, $2, $3, $4)`, p.id, p.election, p.title, p.order)
	}

	// Candidates come by name within a position, a member with no name last.
	for _, c := range []struct{ id, position, user, statement, status string }{
		{"c-nom-me", "p-nom-vp", "me", "I will run the meetings.", "approved"},
		{"c-vote-cara", "p-vote-chair", "cara", "Cara for chair.", "approved"},
		{"c-vote-other", "p-vote-chair", "other", "Other for chair.", "approved"},
		{"c-vote-rejected", "p-vote-chair", "alice", "Rejected, so hidden.", "rejected"},
		{"c-vote-me", "p-vote-sec", "me", "Pending, so only mine.", "pending"},
		{"c-pub-alice", "p-pub-pres", "alice", "Alice for president.", "approved"},
		{"c-pub-me", "p-pub-pres", "me", "Rejected, so only mine.", "rejected"},
		{"c-pub-bob", "p-pub-tre", "bob", "Bob for treasurer.", "approved"},
		{"c-pub-me-tre", "p-pub-tre", "me", "Treasurer, approved.", "approved"},
		{"c-old", "p-old", "alice", "Last year.", "approved"},
	} {
		exec(`INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status) VALUES ($1, $2, $3, $4, $5)`,
			c.id, c.position, c.user, c.statement, c.status)
	}

	// Ballots carry no voter. Published counts: Alice 4; Bob 2, "me" 1. The
	// voting election has ballots too, which must show no count.
	for _, b := range []struct {
		position, candidate string
		n                   int
	}{
		{"p-pub-pres", "c-pub-alice", 4}, {"p-pub-tre", "c-pub-bob", 2}, {"p-pub-tre", "c-pub-me-tre", 1},
		{"p-vote-chair", "c-vote-cara", 3}, {"p-old", "c-old", 6},
	} {
		for range b.n {
			exec(`INSERT INTO buzz_election_ballot ("positionId", "candidateId") VALUES ($1, $2)`, b.position, b.candidate)
		}
	}

	for _, v := range []struct{ election, position, voter string }{
		{"e-published", "p-pub-pres", "me"},
		{"e-published", "p-pub-pres", "other"}, {"e-published", "p-pub-tre", "other"},
		{"e-voting", "p-vote-chair", "other"},
		{"e-old", "p-old", "me"},
	} {
		exec(`INSERT INTO buzz_election_voter ("electionId", "positionId", "voterId") VALUES ($1, $2, $3)`, v.election, v.position, v.voter)
	}
	for _, l := range [][2]string{{"e-published", "me"}, {"e-published", "other"}, {"e-voting", "other"}, {"e-old", "me"}} {
		exec(`INSERT INTO buzz_election_roll ("electionId", "userId") VALUES ($1, $2)`, l[0], l[1])
	}
}

// currentJSON is a response as a golden file holds it, indented the same way
// every time (protojson's own spacing is not stable) and with the school year
// as {{year}}, which changes on August 1st.
func currentJSON(t *testing.T, res *buzzv1.ElectionServiceCurrentResponse) []byte {
	t.Helper()
	raw, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		t.Fatal(err)
	}
	out.WriteByte('\n')
	return []byte(strings.ReplaceAll(out.String(), res.Year, "{{year}}"))
}

func TestCurrentAnswersAsItAlwaysDid(t *testing.T) {
	r := newRig(t)
	seedYear(t, r.pool)
	year := terms.SchoolYear(time.Now())
	for _, who := range []string{"me", "other", "alice", "nobody"} {
		t.Run(who, func(t *testing.T) {
			got := currentOf(t, r.client(who))
			if got.Year != year {
				t.Fatalf("year = %q, want %q", got.Year, year)
			}
			path := filepath.Join("testdata", "current-"+who+".json")
			if *update {
				if err := os.MkdirAll("testdata", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, currentJSON(t, got), 0o644); err != nil { //nolint:gosec // G306: a golden file, read by the next run.
					t.Fatal(err)
				}
			}
			text, err := os.ReadFile(path) //nolint:gosec // G304: a golden file of this package.
			if err != nil {
				t.Fatal(err)
			}
			want := &buzzv1.ElectionServiceCurrentResponse{}
			if err := protojson.Unmarshal([]byte(strings.ReplaceAll(string(text), "{{year}}", year)), want); err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(got, want) {
				t.Errorf("Current for %s changed.\ngot:\n%s\nwant:\n%s", who, currentJSON(t, got), text)
			}
		})
	}
}
