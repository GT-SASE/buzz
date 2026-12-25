// ports: tests/integration/board-headshot.integration.test.ts (the board seats,
// the upload route's checks and stores, the owner's delete, and the officer
// takedown with its audit row; the sniffing and resizing of images and the
// public photo route stay in Next)
package headshot

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

func serve(t *testing.T, pool *pgxpool.Pool) *rpctest.Server {
	t.Helper()
	svc := New(pool)
	svc.limit = rpctest.Limiter(pool)
	return rpctest.Start(t, func(o ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewHeadshotServiceHandler(svc, o...)
	})
}

func as(srv *rpctest.Server, id, role string) buzzv1connect.HeadshotServiceClient {
	return buzzv1connect.NewHeadshotServiceClient(http.DefaultClient, srv.URL, rpctest.As(id, role))
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// user inserts a member whose email is "<id>@gatech.edu", with name when given.
func user(t *testing.T, pool *pgxpool.Pool, id, role, name string) {
	t.Helper()
	exec(t, pool, `INSERT INTO buzz_user (id, email, role, name) VALUES ($1, $2, $3, NULLIF($4, ''))`, id, id+"@gatech.edu", role, name)
}

func election(t *testing.T, pool *pgxpool.Pool, id, year, phase string) {
	t.Helper()
	exec(t, pool, `INSERT INTO buzz_election (id, year, title, phase) VALUES ($1, $2, $3, $4)`, id, year, "board "+year, phase)
}

func position(t *testing.T, pool *pgxpool.Pool, id, electionID, title string, sortOrder int) {
	t.Helper()
	exec(t, pool, `INSERT INTO buzz_election_position (id, "electionId", title, "sortOrder") VALUES ($1, $2, $3, $4)`, id, electionID, title, sortOrder)
}

// candidate adds userID to a position with status and that many ballots.
func candidate(t *testing.T, pool *pgxpool.Pool, positionID, userID, status string, ballots int) {
	t.Helper()
	id := positionID + "-" + userID
	exec(t, pool, `INSERT INTO buzz_election_candidate (id, "positionId", "userId", statement, status) VALUES ($1, $2, $3, 'me', $4)`, id, positionID, userID, status)
	exec(t, pool, `INSERT INTO buzz_election_ballot ("positionId", "candidateId") SELECT $1, $2 FROM generate_series(1, $3)`, positionID, id, ballots)
}

// A published election far in the future (so it is the latest) in which the
// winner holds Chair, plus an officer and a member who holds no seat.
func seeded(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, _ := testdb.New(t)
	user(t, pool, "officer", "ADMIN", "Hs officer")
	user(t, pool, "winner", "MEMBER", "Hs winner")
	user(t, pool, "bystander", "MEMBER", "Hs bystander")
	election(t, pool, "e1", "2999-3000", "published")
	position(t, pool, "chair", "e1", "Chair", 0)
	candidate(t, pool, "chair", "winner", "approved", 1)
	return pool
}

func mine(t *testing.T, c buzzv1connect.HeadshotServiceClient) *buzzv1.HeadshotServiceMineResponse {
	t.Helper()
	res, err := c.Mine(t.Context(), connect.NewRequest(&buzzv1.HeadshotServiceMineRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func upload(c buzzv1connect.HeadshotServiceClient, photo []byte) (*connect.Response[buzzv1.HeadshotServiceUploadResponse], error) {
	return c.Upload(context.Background(), connect.NewRequest(&buzzv1.HeadshotServiceUploadRequest{Photo: photo}))
}

// webp is the header of a WebP file (RIFF, a four-byte size, WEBP) followed by
// payload. That is all Upload looks at: the Next app does the decoding.
func webp(payload string) []byte {
	return append([]byte{'R', 'I', 'F', 'F', 0, 0, 0, 0, 'W', 'E', 'B', 'P'}, payload...)
}

type stored struct {
	contentType, bytes, etag string
	byteSize                 int32
}

func photo(t *testing.T, pool *pgxpool.Pool, userID string) (rows []stored) {
	t.Helper()
	res, err := pool.Query(t.Context(), `SELECT "contentType", "byteSize", bytes, etag FROM buzz_board_photo WHERE "userId" = $1`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	for res.Next() {
		var s stored
		if err := res.Scan(&s.contentType, &s.byteSize, &s.bytes, &s.etag); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, s)
	}
	if err := res.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

// The seat holder sees their seat and their photo in settings, and nobody else
// does. The photo is a URL that carries the image's hash.
func TestMineShowsTheSeatHolderTheirSeatAndPhoto(t *testing.T) {
	pool := seeded(t)
	srv := serve(t, pool)
	winner, bystander := as(srv, "winner", "MEMBER"), as(srv, "bystander", "MEMBER")

	if m := mine(t, winner); !slices.Equal(m.Roles, []string{"Chair"}) || m.Photo != nil {
		t.Errorf("before an upload: %v, want Chair and no photo", m)
	}
	if _, err := upload(winner, webp("abc")); err != nil {
		t.Fatal(err)
	}
	m := mine(t, winner)
	if !slices.Equal(m.Roles, []string{"Chair"}) || m.Photo == nil || !regexp.MustCompile(`^/board/photo/winner\?v=[0-9a-f]{32}$`).MatchString(*m.Photo) {
		t.Errorf("after an upload: %v, want Chair and /board/photo/winner?v=<32 hex>", m)
	}
	if m := mine(t, bystander); len(m.Roles) != 0 || m.Photo != nil {
		t.Errorf("bystander: %v, want no roles and no photo", m)
	}
}

// A member who holds two seats lists both, in position order, and the photo is
// the one stored for them.
func TestMineListsEverySeat(t *testing.T) {
	pool := seeded(t)
	position(t, pool, "treasurer", "e1", "Treasurer", -1)
	candidate(t, pool, "treasurer", "winner", "approved", 3)
	srv := serve(t, pool)
	winner := as(srv, "winner", "MEMBER")
	if _, err := upload(winner, webp("abc")); err != nil {
		t.Fatal(err)
	}
	m := mine(t, winner)
	if !slices.Equal(m.Roles, []string{"Treasurer", "Chair"}) || m.Photo == nil {
		t.Errorf("got %v, want Treasurer then Chair and a photo", m)
	}
}

func TestSeatsListsTheBoardForAnOfficerOnly(t *testing.T) {
	pool := seeded(t)
	position(t, pool, "open", "e1", "Secretary", 1) // nobody voted
	srv := serve(t, pool)
	seats := func(c buzzv1connect.HeadshotServiceClient) (*buzzv1.HeadshotServiceSeatsResponse, error) {
		res, err := c.Seats(t.Context(), connect.NewRequest(&buzzv1.HeadshotServiceSeatsRequest{}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	_, err := seats(as(srv, "bystander", "MEMBER"))
	rpctest.Refused(t, "seats as a MEMBER", err, connect.CodePermissionDenied, "Officer access required.")

	got, err := seats(as(srv, "officer", "ADMIN"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Seats) != 1 || got.Seats[0].UserId != "winner" || got.Seats[0].Name != "Hs winner" || got.Seats[0].Role != "Chair" || got.Seats[0].HasPhoto {
		t.Errorf("before an upload: %v, want only the winner, with no photo (the open seat has no one to take down)", got)
	}
	if _, err := upload(as(srv, "winner", "MEMBER"), webp("abc")); err != nil {
		t.Fatal(err)
	}
	got, _ = seats(as(srv, "officer", "ADMIN"))
	if len(got.Seats) != 1 || !got.Seats[0].HasPhoto {
		t.Errorf("after an upload: %v, want the winner with a photo", got)
	}
}

// Only a member on the current board uploads, and what is stored is the bytes,
// as WebP, with their hash for the version. A second upload replaces the first.
func TestUploadStoresForASeatHolderOnly(t *testing.T) {
	pool := seeded(t)
	srv := serve(t, pool)

	_, err := upload(as(srv, "bystander", "MEMBER"), webp("abc"))
	rpctest.Refused(t, "bystander", err, connect.CodePermissionDenied, "Only members on the current board can add a board photo.")
	if rows := photo(t, pool, "bystander"); len(rows) != 0 {
		t.Errorf("bystander's photo was stored: %+v", rows)
	}
	_, err = upload(as(srv, "officer", "ADMIN"), webp("abc"))
	rpctest.Refused(t, "an officer with no seat", err, connect.CodePermissionDenied, "Only members on the current board can add a board photo.")

	winner := as(srv, "winner", "MEMBER")
	res, err := upload(winner, webp("abc"))
	if err != nil {
		t.Fatal(err)
	}
	// The version is the first 32 hex digits of the SHA-256 of the 15 bytes,
	// c56630f0dbdc4969465d44ac9e13e577f8c294e9f41f94d3f641bcf8cd03fe0e, which
	// was computed outside Go.
	const etag = "c56630f0dbdc4969465d44ac9e13e577"
	rows := photo(t, pool, "winner")
	want := stored{contentType: "image/webp", bytes: "UklGRgAAAABXRUJQYWJj", etag: etag, byteSize: 15}
	if len(rows) != 1 || rows[0] != want {
		t.Errorf("stored %+v, want %+v", rows, want)
	}
	if res.Msg.Version != etag {
		t.Errorf("version %q, want %q", res.Msg.Version, etag)
	}

	// Replacing keeps one row.
	if _, err := upload(winner, webp("abcd")); err != nil {
		t.Fatal(err)
	}
	if rows := photo(t, pool, "winner"); len(rows) != 1 || rows[0].byteSize != 16 || rows[0].etag == etag {
		t.Errorf("after replacing: %+v, want one 16-byte row with a new etag", rows)
	}
}

func TestUploadRefusesAnImageThatCannotBeStored(t *testing.T) {
	pool := seeded(t)
	winner := as(serve(t, pool), "winner", "MEMBER")
	for name, photo := range map[string][]byte{
		"empty":        nil,
		"over 200 KiB": webp(strings.Repeat("x", 204800-11)),
	} {
		if _, err := upload(winner, photo); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: got %v, want invalid_argument", name, err)
		}
	}
	if _, err := upload(winner, webp(strings.Repeat("x", 204800-12))); err != nil {
		t.Errorf("exactly 200 KiB: %v, want it stored", err)
	}
	// Other bytes never go in under image/webp: a PNG, another RIFF file and a
	// WebP header cut short.
	for name, photo := range map[string][]byte{
		"a PNG":          []byte("PNG and the rest of the image"),
		"a WAV":          []byte("RIFF1234WAVEfmt "),
		"a short header": []byte("RIFF1234WEB"),
	} {
		_, err := upload(winner, photo)
		rpctest.Refused(t, name, err, connect.CodeInvalidArgument, "Upload a WebP image.")
	}
}

func reserve(c buzzv1connect.HeadshotServiceClient) error {
	_, err := c.ReserveUpload(context.Background(), connect.NewRequest(&buzzv1.HeadshotServiceReserveUploadRequest{}))
	return err
}

func hits(t *testing.T, pool *pgxpool.Pool, userID string) (n int) {
	t.Helper()
	err := pool.QueryRow(t.Context(), `SELECT coalesce(sum(count), 0) FROM buzz_rate_limit WHERE key = $1`, "headshot-upload:"+userID).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Six uploads a minute per member, counted in buzz_rate_limit under the key the
// TypeScript route uses, by ReserveUpload: Next calls it before sharp, as the
// route took its token before sharp. The refused one counts too.
func TestReserveUploadLimitsAMemberToSixAMinute(t *testing.T) {
	pool := seeded(t)
	srv := serve(t, pool)
	winner := as(srv, "winner", "MEMBER")

	for i := range 6 {
		if err := reserve(winner); err != nil {
			t.Fatalf("reserve %d: %v", i+1, err)
		}
	}
	rpctest.Refused(t, "the seventh", reserve(winner), connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
	if got := hits(t, pool, "winner"); got != 7 {
		t.Errorf("counted %d hits, want 7 under headshot-upload:winner", got)
	}

	// Another member's count is their own.
	user(t, pool, "other", "MEMBER", "Other")
	position(t, pool, "vice", "e1", "Vice", 2)
	candidate(t, pool, "vice", "other", "approved", 1)
	if err := reserve(as(srv, "other", "MEMBER")); err != nil {
		t.Errorf("another member: %v, want it allowed", err)
	}
}

// A member with no seat is refused before anything is counted, as the route
// checked the seat before it took a token.
func TestReserveUploadRefusesNonHoldersWithoutCounting(t *testing.T) {
	pool := seeded(t)
	srv := serve(t, pool)
	for _, id := range []string{"bystander", "officer"} {
		err := reserve(as(srv, id, "MEMBER"))
		rpctest.Refused(t, id, err, connect.CodePermissionDenied, "Only members on the current board can add a board photo.")
		if got := hits(t, pool, id); got != 0 {
			t.Errorf("%s: %d hits counted, want none", id, got)
		}
	}
}

// Upload takes no token, so an upload that was reserved costs one, not two. The
// limit is held by ReserveUpload alone: Upload on its own is never refused for it.
func TestUploadCostsTheOneTokenReserveTook(t *testing.T) {
	pool := seeded(t)
	winner := as(serve(t, pool), "winner", "MEMBER")

	if err := reserve(winner); err != nil {
		t.Fatal(err)
	}
	if _, err := upload(winner, webp("abc")); err != nil {
		t.Fatal(err)
	}
	if got := hits(t, pool, "winner"); got != 1 {
		t.Errorf("reserve and upload counted %d hits, want 1", got)
	}
	for i := range 8 {
		if _, err := upload(winner, webp(string(rune('a'+i)))); err != nil {
			t.Fatalf("upload %d: %v, want no limit of its own", i+1, err)
		}
	}
	if got := hits(t, pool, "winner"); got != 1 {
		t.Errorf("uploads counted %d hits, want still 1", got)
	}
}

// The owner deletes their own photo. A member with no seat cannot, and a
// delete with no photo to delete still succeeds. No audit row is written.
func TestRemoveMine(t *testing.T) {
	pool := seeded(t)
	srv := serve(t, pool)
	winner := as(srv, "winner", "MEMBER")
	remove := func(c buzzv1connect.HeadshotServiceClient) error {
		_, err := c.RemoveMine(t.Context(), connect.NewRequest(&buzzv1.HeadshotServiceRemoveMineRequest{}))
		return err
	}

	exec(t, pool, `INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ('bystander', 'image/webp', 3, 'YWJj', $1)`, strings.Repeat("e", 32))
	rpctest.Refused(t, "bystander", remove(as(srv, "bystander", "MEMBER")), connect.CodePermissionDenied, "Only members on the current board can add a board photo.")
	if rows := photo(t, pool, "bystander"); len(rows) != 1 {
		t.Errorf("the bystander's row was touched: %+v", rows)
	}

	if _, err := upload(winner, webp("abc")); err != nil {
		t.Fatal(err)
	}
	if err := remove(winner); err != nil {
		t.Fatal(err)
	}
	if rows := photo(t, pool, "winner"); len(rows) != 0 {
		t.Errorf("the photo is still stored: %+v", rows)
	}
	if m := mine(t, winner); m.Photo != nil {
		t.Errorf("settings still shows %q", *m.Photo)
	}
	if err := remove(winner); err != nil {
		t.Errorf("deleting with no photo: %v, want success", err)
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_audit_log`).Scan(&audited); err != nil || audited != 0 {
		t.Errorf("%d audit rows (%v), want none", audited, err)
	}
}

// An officer, and only an officer, takes a photo down, and the takedown is
// logged with who did it, to whom, and what was there.
func TestRemoveTakesAPhotoDownAndLogsIt(t *testing.T) {
	pool := seeded(t)
	srv := serve(t, pool)
	officer := as(srv, "officer", "ADMIN")
	if _, err := upload(as(srv, "winner", "MEMBER"), webp("abc")); err != nil {
		t.Fatal(err)
	}
	remove := func(c buzzv1connect.HeadshotServiceClient, userID string) (*connect.Response[buzzv1.HeadshotServiceRemoveResponse], error) {
		return c.Remove(t.Context(), connect.NewRequest(&buzzv1.HeadshotServiceRemoveRequest{UserId: userID}))
	}

	_, err := remove(as(srv, "winner", "MEMBER"), "winner")
	rpctest.Refused(t, "the owner as a member", err, connect.CodePermissionDenied, "Officer access required.")
	if rows := photo(t, pool, "winner"); len(rows) != 1 {
		t.Fatalf("the photo went: %+v", rows)
	}

	res, err := remove(officer, "winner")
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.UserId != "winner" {
		t.Errorf("replied %q, want winner", res.Msg.UserId)
	}
	if rows := photo(t, pool, "winner"); len(rows) != 0 {
		t.Errorf("the photo is still stored: %+v", rows)
	}
	var actor, targetType, label string
	var hasAfter bool
	var photoBefore string
	err = pool.QueryRow(t.Context(),
		`SELECT "actorId", "targetType", "targetLabel", before->>'photo', after IS NOT NULL FROM buzz_audit_log WHERE action = 'board.remove_photo' AND "targetId" = 'winner'`).
		Scan(&actor, &targetType, &label, &photoBefore, &hasAfter)
	if err != nil || actor != "officer" || targetType != "member" || label != "winner@gatech.edu" || photoBefore != "true" || hasAfter {
		t.Errorf("audit row: %q %q %q before.photo=%q after=%v (%v), want officer, member, winner@gatech.edu, true, none", actor, targetType, label, photoBefore, hasAfter, err)
	}

	// Nothing left to take down: not found, and no second row.
	_, err = remove(officer, "winner")
	rpctest.Refused(t, "a second takedown", err, connect.CodeNotFound, "Headshot not found.")
	_, err = remove(officer, "nobody")
	rpctest.Refused(t, "an unknown member", err, connect.CodeNotFound, "Headshot not found.")
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_audit_log`).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("%d audit rows (%v), want 1", audited, err)
	}

	// An id is required.
	_, err = remove(officer, "")
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an empty id: %v, want invalid_argument", err)
	}
}

// A takedown does not need the member to hold a seat: a photo row is enough,
// as in the TypeScript.
func TestRemoveDoesNotCheckTheSeat(t *testing.T) {
	pool := seeded(t)
	exec(t, pool, `INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ('bystander', 'image/webp', 3, 'YWJj', $1)`, strings.Repeat("e", 32))
	officer := as(serve(t, pool), "officer", "ADMIN")
	if _, err := officer.Remove(t.Context(), connect.NewRequest(&buzzv1.HeadshotServiceRemoveRequest{UserId: "bystander"})); err != nil {
		t.Fatal(err)
	}
	if rows := photo(t, pool, "bystander"); len(rows) != 0 {
		t.Errorf("the photo is still stored: %+v", rows)
	}
}

func seatsOf(t *testing.T, pool *pgxpool.Pool) []seat {
	t.Helper()
	seats, _, err := boardFromResults(t.Context(), buzz.New(pool))
	if err != nil {
		t.Fatal(err)
	}
	return seats
}

// The board is the published elections' winners, position by position.
func TestBoardFromResults(t *testing.T) {
	t.Run("is empty before any election is published", func(t *testing.T) {
		pool, _ := testdb.New(t)
		election(t, pool, "voting", "2999-3000", "voting")
		if seats := seatsOf(t, pool); len(seats) != 0 {
			t.Errorf("got %+v, want none", seats)
		}
	})

	t.Run("takes the latest published election, whatever a later one is doing", func(t *testing.T) {
		pool := seeded(t)
		user(t, pool, "old", "MEMBER", "Old")
		election(t, pool, "e0", "2998-2999", "published")
		exec(t, pool, `UPDATE buzz_election SET "createdAt" = now() - interval '1 year' WHERE id = 'e0'`)
		position(t, pool, "e0-chair", "e0", "Old chair", 0)
		candidate(t, pool, "e0-chair", "old", "approved", 5)
		election(t, pool, "e2", "3000-3001", "voting")
		position(t, pool, "e2-chair", "e2", "Next chair", 0)
		candidate(t, pool, "e2-chair", "bystander", "approved", 5)
		if seats := seatsOf(t, pool); len(seats) != 1 || seats[0].userID != "winner" || seats[0].role != "Chair" {
			t.Errorf("got %+v, want only the winner of e1", seats)
		}
	})

	t.Run("shares a seat among everyone tied at the top and ignores the rest", func(t *testing.T) {
		pool := seeded(t)
		user(t, pool, "tied", "MEMBER", "Tied")
		user(t, pool, "behind", "MEMBER", "Behind")
		candidate(t, pool, "chair", "tied", "approved", 1)
		candidate(t, pool, "chair", "behind", "approved", 0)
		var ids []string
		for _, s := range seatsOf(t, pool) {
			ids = append(ids, s.userID)
		}
		// Ordered by name: "Hs winner" before "Tied".
		if !slices.Equal(ids, []string{"winner", "tied"}) {
			t.Errorf("got %v, want winner and tied", ids)
		}
	})

	t.Run("calls a holder tied only with an account that still exists", func(t *testing.T) {
		pool := seeded(t)
		user(t, pool, "other", "MEMBER", "Other")
		candidate(t, pool, "chair", "other", "approved", 1)
		if seats := seatsOf(t, pool); len(seats) != 2 || !seats[0].tied || !seats[1].tied {
			t.Fatalf("got %+v, want two tied holders", seats)
		}
		exec(t, pool, `UPDATE buzz_user SET email = 'removed-other@removed.invalid' WHERE id = 'other'`)
		if seats := seatsOf(t, pool); len(seats) != 1 || seats[0].userID != "winner" || seats[0].tied {
			t.Errorf("got %+v, want the winner alone and not tied", seats)
		}
	})

	t.Run("leaves a seat open when nobody voted, and counts approved candidates only", func(t *testing.T) {
		pool := seeded(t)
		position(t, pool, "open", "e1", "Secretary", 1)
		candidate(t, pool, "open", "bystander", "approved", 0)
		position(t, pool, "pending", "e1", "Historian", 2)
		candidate(t, pool, "pending", "bystander", "pending", 4)
		seats := seatsOf(t, pool)
		if len(seats) != 3 || seats[1] != (seat{role: "Secretary"}) || seats[2] != (seat{role: "Historian"}) {
			t.Errorf("got %+v, want Chair held, then Secretary and Historian open", seats)
		}
	})

	t.Run("calls a holder with no name Officer, and carries the photo's etag and never an avatar", func(t *testing.T) {
		pool := seeded(t)
		exec(t, pool, `UPDATE buzz_user SET name = NULL, image = 'https://lh3.example.test/avatar.png' WHERE id = 'winner'`)
		exec(t, pool, `INSERT INTO buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag) VALUES ('winner', 'image/webp', 3, 'YWJj', $1)`, strings.Repeat("a", 32))
		seats := seatsOf(t, pool)
		want := seat{role: "Chair", name: "Officer", userID: "winner", photoVersion: strings.Repeat("a", 32)}
		if len(seats) != 1 || seats[0] != want {
			t.Errorf("got %+v, want %+v", seats, want)
		}
	})
}

// publish adds an election created on day with a seat "Seat n" for each of
// seats, held by the member "<id>-<n>".
func publish(t *testing.T, pool *pgxpool.Pool, id, day string, seats ...int) {
	t.Helper()
	election(t, pool, id, "2030-2031", "published")
	exec(t, pool, `UPDATE buzz_election SET "createdAt" = $2 WHERE id = $1`, id, day)
	for _, n := range seats {
		holder := fmt.Sprintf("%s-%d", id, n)
		user(t, pool, holder, "MEMBER", "")
		position(t, pool, holder, id, fmt.Sprintf("Seat %d", n), n)
		candidate(t, pool, holder, holder, "approved", 1)
	}
}

// The board is the main election and whatever was published after it. The main
// one is the newest with a third as many positions as the largest of the two
// years before the newest.
func TestWhichElectionsMakeTheBoard(t *testing.T) {
	all := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	// holders is the board of "main" with some seats taken over by another
	// election.
	holders := func(over map[int]string) (out []string) {
		for _, n := range all {
			out = append(out, fmt.Sprintf("%s-%d", cmp.Or(over[n], "main"), n))
		}
		return out
	}
	type added struct {
		id, day string
		seats   []int
	}
	main := added{"main", "2031-04-01", all}
	for _, c := range []struct {
		name      string
		elections []added
		want      []string
	}{
		{"one election alone", []added{{"main", "2031-04-01", []int{1, 2, 3}}}, []string{"main-1", "main-2", "main-3"}},
		{"a special election a month later", []added{main, {"by", "2031-05-01", []int{3}}}, holders(map[int]string{3: "by"})},
		{"a special election 11 and a half months later", []added{main, {"by", "2032-03-15", []int{3}}}, holders(map[int]string{3: "by"})},
		{"a special election 14 months later", []added{main, {"by", "2032-06-01", []int{3}}}, holders(map[int]string{3: "by"})},
		{"two special elections in a row", []added{main, {"by", "2031-09-01", []int{3}}, {"again", "2032-06-01", []int{3, 5}}}, holders(map[int]string{3: "again", 5: "again"})},
		{"a new main election after a special one", []added{main, {"by", "2031-09-01", []int{3}}, {"next", "2032-04-01", []int{1, 2, 4, 5}}}, []string{"next-1", "next-2", "next-4", "next-5"}},
		{"a main election half the size", []added{main, {"next", "2032-04-01", []int{1, 2, 3, 4, 5, 6}}}, []string{"next-1", "next-2", "next-3", "next-4", "next-5", "next-6"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			pool, _ := testdb.New(t)
			for _, e := range c.elections {
				publish(t, pool, e.id, e.day, e.seats...)
			}
			var got []string
			for _, s := range seatsOf(t, pool) {
				got = append(got, s.userID)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// directors publishes an election on day with an "Events Director" position for
// each of seats: "ann" is won by ann, "ann+ben" is a tie and "" got no votes.
func directors(t *testing.T, pool *pgxpool.Pool, id, day string, seats ...string) {
	t.Helper()
	election(t, pool, id, "2030-2031", "published")
	exec(t, pool, `UPDATE buzz_election SET "createdAt" = $2 WHERE id = $1`, id, day)
	for i, winners := range seats {
		pos := fmt.Sprintf("%s-%d", id, i)
		position(t, pool, pos, id, "Events Director", i)
		for _, winner := range strings.FieldsFunc(winners, func(r rune) bool { return r == '+' }) {
			candidate(t, pool, pos, winner, "approved", 1)
		}
	}
}

// wholeBoard is a main election of the yearly kind: the directors, and enough
// other positions that a special election stays under a third of it.
func wholeBoard(t *testing.T, pool *pgxpool.Pool, winners ...string) {
	t.Helper()
	directors(t, pool, "main", "2031-04-01", winners...)
	for n := range 6 {
		position(t, pool, fmt.Sprintf("other-%d", n), "main", fmt.Sprintf("Other %d", n), len(winners)+n)
	}
}

// severalSeats adds one "Events Director" position that many people win, with
// each candidate's points.
func severalSeats(t *testing.T, pool *pgxpool.Pool, electionID string, seats int, points map[string]int) {
	t.Helper()
	pos := electionID + "-directors"
	position(t, pool, pos, electionID, "Events Director", 0)
	exec(t, pool, `UPDATE buzz_election_position SET seats = $2 WHERE id = $1`, pos, seats)
	for userID, worth := range points {
		// Its own insert: a ballot on several seats has to say its points.
		candidate(t, pool, pos, userID, "approved", 0)
		exec(t, pool, `INSERT INTO buzz_election_ballot ("positionId", "candidateId", points) VALUES ($1, $2, $3)`, pos, pos+"-"+userID, worth)
	}
}

// remove is what removing an account does to it, as far as the board reads.
func remove(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	exec(t, pool, `UPDATE buzz_user SET email = 'removed-' || id || '@removed.invalid' WHERE id = $1`, id)
}

// directorsOf is who holds the directors' seats in order, "" for an open one and
// with "=" after a holder tied for the last seat. Everyone has officer access but
// those in former.
func directorsOf(t *testing.T, former []string, publish func(*pgxpool.Pool)) []string {
	t.Helper()
	pool, _ := testdb.New(t)
	for _, id := range []string{"ann", "ben", "cal", "dee", "eli"} {
		role := "ADMIN"
		if slices.Contains(former, id) {
			role = "MEMBER"
		}
		user(t, pool, id, role, id)
	}
	publish(pool)
	var out []string
	for _, s := range seatsOf(t, pool) {
		if s.role != "Events Director" {
			continue
		}
		if s.tied {
			s.userID += "="
		}
		out = append(out, s.userID)
	}
	return out
}

// A position several people win gives its seats to the most points.
func TestAPositionWithSeveralSeats(t *testing.T) {
	for _, c := range []struct {
		name    string
		seats   int
		points  map[string]int
		removed string
		want    []string
	}{
		{"the most points win", 3, map[string]int{"ann": 5, "ben": 7, "cal": 9, "dee": 1}, "", []string{"cal", "ben", "ann"}},
		{"a tie inside the winners", 3, map[string]int{"ann": 5, "ben": 5, "cal": 9, "dee": 1}, "", []string{"cal", "ann", "ben"}},
		{"a seat past the candidates is open", 3, map[string]int{"ann": 3, "ben": 2}, "", []string{"ann", "ben", ""}},
		{"everyone level on the last seat is listed", 2, map[string]int{"ann": 3, "ben": 2, "cal": 2}, "", []string{"ann", "ben=", "cal="}},
		{"a removed winner's seat stays open", 2, map[string]int{"ann": 3, "ben": 2, "cal": 1}, "ann", []string{"ben", ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := directorsOf(t, nil, func(pool *pgxpool.Pool) {
				wholeBoard(t, pool)
				severalSeats(t, pool, "main", c.seats, c.points)
				if c.removed != "" {
					remove(t, pool, c.removed)
				}
			})
			if !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// A title several people hold keeps as many seats as the main election gave it.
// A later election takes the seats it fills; the holders who still have officer
// access stay first.
func TestASpecialElectionForARepeatedTitle(t *testing.T) {
	main := func(pool *pgxpool.Pool) { wholeBoard(t, pool, "ann", "ben", "cal") }
	by := func(pool *pgxpool.Pool, winners ...string) { directors(t, pool, "by", "2031-09-01", winners...) }
	for _, c := range []struct {
		name    string
		former  []string
		publish func(*pgxpool.Pool)
		want    []string
	}{
		{"one of three seats in one position", []string{"ben"}, func(p *pgxpool.Pool) {
			wholeBoard(t, p)
			severalSeats(t, p, "main", 3, map[string]int{"cal": 9, "ben": 7, "ann": 5})
			by(p, "dee")
		}, []string{"dee", "cal", "ann"}},
		{"a runoff for a tied last seat keeps the one who won clearly", nil, func(p *pgxpool.Pool) {
			wholeBoard(t, p)
			severalSeats(t, p, "main", 2, map[string]int{"ann": 3, "ben": 2, "cal": 2})
			by(p, "ben")
		}, []string{"ben", "ann"}},
		// Cal and dee tied, and cal was given access. Ben then left.
		{"access settles a tie for good", []string{"ben", "dee"}, func(p *pgxpool.Pool) {
			wholeBoard(t, p)
			severalSeats(t, p, "main", 3, map[string]int{"ann": 9, "ben": 7, "cal": 5, "dee": 5})
			by(p, "eli")
		}, []string{"eli", "ann", "cal="}},
		{"with access alike the tied one gives way first", nil, func(p *pgxpool.Pool) {
			wholeBoard(t, p, "ann+ben", "cal")
			by(p, "ben")
		}, []string{"ben", "cal"}},
		{"the one who lost access is replaced", []string{"ben"}, func(p *pgxpool.Pool) { main(p); by(p, "dee") }, []string{"dee", "ann", "cal"}},
		{"with access alike the last one is replaced", nil, func(p *pgxpool.Pool) { main(p); by(p, "dee") }, []string{"dee", "ann", "ben"}},
		{"more seats than the main election raise the count", nil, func(p *pgxpool.Pool) {
			wholeBoard(t, p, "ann")
			by(p, "dee", "eli")
		}, []string{"dee", "eli"}},
		{"two special elections in a row", []string{"ben"}, func(p *pgxpool.Pool) {
			main(p)
			by(p, "dee")
			directors(t, p, "again", "2031-10-01", "eli")
		}, []string{"eli", "dee", "ann"}},
		{"a seat nobody voted in replaces no one", nil, func(p *pgxpool.Pool) { main(p); by(p, "") }, []string{"ann", "ben", "cal"}},
		{"a removed winner leaves the seat open and the replaced one out", []string{"ben"}, func(p *pgxpool.Pool) {
			main(p)
			by(p, "dee")
			remove(t, p, "dee")
		}, []string{"ann", "cal", ""}},
		{"a later election fills that open seat", []string{"ben"}, func(p *pgxpool.Pool) {
			main(p)
			by(p, "dee")
			remove(t, p, "dee")
			directors(t, p, "again", "2031-10-01", "eli")
		}, []string{"eli", "ann", "cal"}},
		{"a vacancy is filled before anyone is replaced", nil, func(p *pgxpool.Pool) {
			main(p)
			remove(t, p, "ben")
			by(p, "dee")
		}, []string{"dee", "ann", "cal"}},
		{"a runoff settles a tie for one seat", nil, func(p *pgxpool.Pool) {
			wholeBoard(t, p, "ann+ben")
			by(p, "ben")
		}, []string{"ben"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := directorsOf(t, c.former, c.publish); !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// Before the election tables exist nobody holds a seat, and an upload says the
// photos are not ready. A clone of the template stands in for a database that
// has not run that migration.
func TestWithoutTheElectionTables(t *testing.T) {
	pool, _ := testdb.New(t)
	user(t, pool, "officer", "ADMIN", "Hs officer")
	user(t, pool, "winner", "MEMBER", "Hs winner")
	exec(t, pool, `DROP TABLE buzz_election CASCADE`)
	srv := serve(t, pool)
	winner := as(srv, "winner", "MEMBER")

	if m := mine(t, winner); len(m.Roles) != 0 || m.Photo != nil {
		t.Errorf("mine: %v, want no seat", m)
	}
	seats, err := as(srv, "officer", "ADMIN").Seats(t.Context(), connect.NewRequest(&buzzv1.HeadshotServiceSeatsRequest{}))
	if err != nil || len(seats.Msg.Seats) != 0 {
		t.Errorf("seats: %v, %v, want an empty list", seats, err)
	}
	_, err = upload(winner, webp("abc"))
	rpctest.Refused(t, "upload", err, connect.CodeUnavailable, "Board photos are not ready yet.")
	_, err = winner.RemoveMine(t.Context(), connect.NewRequest(&buzzv1.HeadshotServiceRemoveMineRequest{}))
	rpctest.Refused(t, "remove mine", err, connect.CodeUnavailable, "Board photos are not ready yet.")
}

// Each value is what encodeURIComponent returns in JavaScript.
func TestEncodeURIComponent(t *testing.T) {
	for in, want := range map[string]string{
		"abc-_.!~*'()XYZ019":   "abc-_.!~*'()XYZ019",
		"a b/ü":                "a%20b%2F%C3%BC",
		"x?y=1&z#2+3@4:5;6,7$": "x%3Fy%3D1%26z%232%2B3%404%3A5%3B6%2C7%24",
		"🚀":                    "%F0%9F%9A%80",
		"100%":                 "100%25",
		"":                     "",
	} {
		if got := encodeURIComponent(in); got != want {
			t.Errorf("encodeURIComponent(%q) = %q, want %q", in, got, want)
		}
	}
	if got := photoURL("a b", "v1"); got != "/board/photo/a%20b?v=v1" {
		t.Errorf("photoURL = %q", got)
	}
}
