package event

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/GT-SASE/buzz/sites/backend/internal/audit"
	"github.com/GT-SASE/buzz/sites/backend/internal/checkincode"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/jstext"
	"github.com/GT-SASE/buzz/sites/backend/internal/notify"
	"github.com/GT-SASE/buzz/sites/backend/internal/ratelimit"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/series"
)

// The officer's writes. Each runs its change and the audit row in one
// transaction, and tells the members who RSVPed after it has committed, so a
// failed email never undoes an edit and a rolled back edit never sends one.

// attempts is how many keys a write draws before it gives up on finding one that
// is free.
const attempts = 5

// oldTabWindow is what the deprecated window fields of PresentCode still say. A
// portal tab opened before the code went static asks again when window_ends_at
// comes, so a zero there would make it ask every 400 ms for as long as the tab
// stays open. Nothing current reads them; they can go once no such tab can be.
const oldTabWindow = 30 * time.Second

func badRequest(message string) error { return rpc.Refuse(connect.CodeInvalidArgument, message) }

// count is a number of events or members as the contract's int32. Every list it
// counts is bounded, by 26 events of a series or by the 1000 members a promotion
// moves, far below what an int32 holds.
func count(n int) int32 { return int32(n) } //nolint:gosec // G115: see above.

func noRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// uniqueViolation is SQLSTATE 23505.
func uniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// iso is toISOString: "2026-10-20T22:00:00.000Z".
func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// seatsOf is what an audit row says of an event's seats.
func seatsOf(row buzz.BuzzEvent) any {
	if row.MaxCheckIns.Valid {
		return row.MaxCheckIns.Int32
	}
	return "no limit"
}

func pgText(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func pgInt(n *int32) pgtype.Int4 {
	if n == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *n, Valid: true}
}

// inviteEvent is what a message about an event needs of it.
func inviteEvent(row buzz.BuzzEvent) notify.InviteEvent {
	return notify.InviteEvent{ID: row.ID, Title: row.Title, StartsAt: row.StartsAt, Location: row.Location.String, Description: row.Description.String}
}

// toldOf is the occurrences an edit tells the members who RSVPed about, one for each
// of rows, with the members that edit moved off its waitlist (promoted[i] for
// rows[i]). Those are not in the occurrence's recipients: they are told by the
// notice of their seat, and the one calendar entry of an event is not sent them
// twice. Who RSVPed to all of them is read in one statement, by whichever occurrence
// is asked first, and the others take their share, so an edit of a series reads once
// however many occurrences it has. Only a read that succeeded is kept: one that
// failed or hung costs the occurrence that asked, and the next asks again, under its
// own time.
func (s *Service) toldOf(rows []buzz.BuzzEvent, promoted [][]notify.Recipient) []notify.Occurrence {
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	var mu sync.Mutex
	var rsvped map[string][]notify.Recipient // nil until a read has succeeded
	read := func(ctx context.Context) (map[string][]notify.Recipient, error) {
		mu.Lock()
		defer mu.Unlock()
		if rsvped != nil {
			return rsvped, nil
		}
		found, err := s.q.EventRsvpRecipientsOf(ctx, ids)
		if err != nil {
			return nil, err
		}
		byEvent := make(map[string][]notify.Recipient, len(ids))
		for _, r := range found {
			byEvent[r.EventID] = append(byEvent[r.EventID], notify.Recipient{ID: r.ID, Email: r.Email})
		}
		rsvped = byEvent
		return rsvped, nil
	}
	out := make([]notify.Occurrence, len(rows))
	for i, row := range rows {
		out[i] = notify.Occurrence{Event: inviteEvent(row), Recipients: func(ctx context.Context) ([]notify.Recipient, error) {
			byEvent, err := read(ctx)
			if err != nil {
				return nil, err
			}
			return slices.DeleteFunc(slices.Clone(byEvent[row.ID]), func(m notify.Recipient) bool {
				return slices.ContainsFunc(promoted[i], func(p notify.Recipient) bool { return p.ID == m.ID })
			}), nil
		}}
	}
	return out
}

// insertEvent inserts one event, drawing a fresh key if the one drawn is already
// taken.
func (s *Service) insertEvent(ctx context.Context, q *buzz.Queries, f form, startsAt time.Time, createdBy string) (buzz.BuzzEvent, error) {
	for range attempts {
		key, err := s.newKey()
		if err != nil {
			return buzz.BuzzEvent{}, err
		}
		row, err := q.EventInsert(ctx, buzz.EventInsertParams{
			Title:       f.title,
			Description: pgText(f.description),
			Location:    pgText(f.location),
			StartsAt:    startsAt,
			PointsValue: f.points,
			CheckInCode: key,
			MaxCheckIns: pgInt(f.seats),
			CreatedById: createdBy,
		})
		if noRows(err) {
			continue
		}
		return row, err
	}
	return buzz.BuzzEvent{}, rpc.Refuse(connect.CodeInternal, "Could not create that event.")
}

// Create makes one event, or a series of them: one real event for each occurrence
// and one audit row for the lot.
func (s *Service) Create(ctx context.Context, req *connect.Request[buzzv1.EventServiceCreateRequest]) (*connect.Response[buzzv1.EventServiceCreateResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	f, problems := parseForm(s.now(), m.Title, m.Description, m.Location, m.StartsAt, m.GetPointsValue(), m.MaxCheckIns)
	rep, repeatProblems := parseRepeat(m.Repeat)
	if problems = append(problems, repeatProblems...); len(problems) > 0 {
		return nil, rpc.Invalid(problems...)
	}
	starts := []time.Time{f.startsAt}
	if rep != nil {
		if starts = series.Starts(f.startsAt, rep.cadence, rep.limit); len(starts) < 2 {
			return nil, badRequest("That end date leaves only one event. Pick a later date.")
		}
	}

	var created []buzz.BuzzEvent
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		created = created[:0]
		for _, startsAt := range starts {
			row, err := s.insertEvent(ctx, q, f, startsAt, caller.ID)
			if err != nil {
				return err
			}
			created = append(created, row)
		}
		first, last := created[0], created[len(created)-1]
		action := "event.create"
		after := map[string]any{"startsAt": iso(first.StartsAt), "points": first.PointsValue, "seats": seatsOf(first)}
		if rep != nil {
			seriesID, err := q.NewSeriesID(ctx)
			if err != nil {
				return err
			}
			ids := make([]string, len(created))
			for i, row := range created {
				ids[i] = row.ID
			}
			if err := q.EventSeriesAdd(ctx, buzz.EventSeriesAddParams{SeriesID: seriesID, Cadence: string(rep.cadence), EventIds: ids}); err != nil {
				return err
			}
			action = "event.create_series"
			after["cadence"], after["occurrences"], after["lastStartsAt"] = string(rep.cadence), len(created), iso(last.StartsAt)
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: action, TargetType: "event", TargetID: first.ID, TargetLabel: first.Title, After: after,
		})
	})
	if err != nil {
		return nil, err
	}
	first := created[0]
	return connect.NewResponse(&buzzv1.EventServiceCreateResponse{
		Id: first.ID, Title: first.Title, Description: textOf(first.Description), Location: textOf(first.Location),
		StartsAt: ts(first.StartsAt), PointsValue: first.PointsValue, CheckInEnabled: first.CheckInEnabled,
		MaxCheckIns: intOf(first.MaxCheckIns), CurrentCheckIns: first.CurrentCheckIns, ArchivedAt: tsOf(first.ArchivedAt),
		CreatedById: first.CreatedById, CreatedAt: ts(first.CreatedAt), UpdatedAt: tsOf(first.UpdatedAt),
		Occurrences: count(len(created)),
	}), nil
}

// lockOccurrences is the events an edit reaches, locked, in start order. One is
// the event itself. Future is it plus every later occurrence of its series; an
// event that is in no series is just itself. The row locks are taken together, in
// one order, so two officers editing the same series queue rather than deadlock.
func lockOccurrences(ctx context.Context, q *buzz.Queries, id string, scope buzzv1.EventScope) ([]buzz.BuzzEvent, error) {
	ids := []string{id}
	if scope == buzzv1.EventScope_EVENT_SCOPE_FUTURE {
		member, err := q.EventSeriesOf(ctx, []string{id})
		if err != nil {
			return nil, err
		}
		if len(member) > 0 {
			if ids, err = q.EventSeriesIDsFrom(ctx, buzz.EventSeriesIDsFromParams{SeriesID: member[0].SeriesId, Position: member[0].Position}); err != nil {
				return nil, err
			}
		}
	}
	return q.EventLockMany(ctx, ids)
}

// values is the fields of an event an update compares: text trimmed, with "" for
// none, and the start in milliseconds.
type values struct {
	title, description, location string
	startsAt                     int64
	points                       int32
	seats                        pgtype.Int4
}

func valuesOf(title string, description, location pgtype.Text, startsAt time.Time, points int32, seats pgtype.Int4) values {
	// A browser's text box turns CRLF into LF.
	clean := func(s string) string { return jstext.Trim(strings.ReplaceAll(s, "\r\n", "\n")) }
	return values{clean(title), clean(description.String), clean(location.String), startsAt.UnixMilli(), points, seats}
}

// edited is which fields of the form an update changed, against the form as it
// was opened. Every event written takes only these.
type edited struct{ title, description, location, startsAt, points, seats bool }

// formValues is a form the web sent back: as opened, or as an earlier save.
func formValues(o *buzzv1.EventOpenedForm) values {
	return valuesOf(o.Title, pgText(o.Description), pgText(o.Location), o.StartsAt.AsTime(), o.PointsValue, pgInt(o.MaxCheckIns))
}

// differs is which fields of a are not b's.
func differs(a, b values) edited {
	return edited{
		title:       a.title != b.title,
		description: a.description != b.description,
		location:    a.location != b.location,
		startsAt:    a.startsAt != b.startsAt,
		points:      a.points != b.points,
		seats:       a.seats != b.seats,
	}
}

// changedSince refuses a save over a change made to field since the form was
// opened.
func changedSince(field string) error {
	return rpc.Refuse(connect.CodeAborted, "The "+field+" changed after you opened this event. Note your changes, then open it again.")
}

// changesFrom is what the form changes of the event it was made on: what differs
// from base, or from lastSent, what the newest save of this form to land sent (base
// when none did). It refuses a change to a field that now, the event as it is,
// holds at neither lastSent nor the form's: the form's is there when an answer was
// lost and the form is sent again.
func changesFrom(base, lastSent, sent, now values) (edited, error) {
	onBase, onLast := differs(sent, base), differs(sent, lastSent)
	changed := edited{
		title:       onBase.title || onLast.title,
		description: onBase.description || onLast.description,
		location:    onBase.location || onLast.location,
		startsAt:    onBase.startsAt || onLast.startsAt,
		points:      onBase.points || onLast.points,
		seats:       onBase.seats || onLast.seats,
	}
	for _, field := range []struct {
		name     string
		conflict bool
	}{
		{"title", changed.title && now.title != lastSent.title && now.title != sent.title},
		{"description", changed.description && now.description != lastSent.description && now.description != sent.description},
		{"location", changed.location && now.location != lastSent.location && now.location != sent.location},
		{"time", changed.startsAt && now.startsAt != lastSent.startsAt && now.startsAt != sent.startsAt},
		{"points", changed.points && now.points != lastSent.points && now.points != sent.points},
		{"seats", changed.seats && now.seats != lastSent.seats && now.seats != sent.seats},
	} {
		if field.conflict {
			return edited{}, changedSince(field.name)
		}
	}
	return changed, nil
}

// edit is one event an update wrote: what it was, what it is, and who moved off
// the waitlist onto the seats it gained.
type edit struct {
	before, row buzz.BuzzEvent
	promoted    []notify.Recipient
}

// editRow is an event as an update writes it, one element of what EventEditMany
// reads: its keys are the names that query gives its columns.
type editRow struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description *string   `json:"description"`
	Location    *string   `json:"location"`
	StartsAt    time.Time `json:"startsAt"`
	PointsValue int32     `json:"pointsValue"`
	MaxCheckIns *int32    `json:"maxCheckIns"`
}

// Update edits an event, or this one and the later ones of its series. Each takes
// only what the officer changed since opening the form, so a location fixed on one
// week, or by another officer, is not undone by a new title.
func (s *Service) Update(ctx context.Context, req *connect.Request[buzzv1.EventServiceUpdateRequest]) (*connect.Response[buzzv1.EventServiceUpdateResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	f, problems := parseForm(s.now(), m.Title, m.Description, m.Location, m.StartsAt, m.GetPointsValue(), m.MaxCheckIns)
	if len(problems) > 0 {
		return nil, rpc.Invalid(problems...)
	}
	id, scope := m.Id, scopeOf(m.Scope)

	// Everything below runs in one transaction with every affected event locked,
	// so a check-in between the recount and the write cannot leave the counter
	// low, and a cancel racing a capacity change cannot leave a seat empty with
	// someone waiting.
	var results []edit
	mine := -1 // where the event named is in results
	var landed buzz.BuzzEvent
	var landedCount int32 // above 0 when this save has already landed
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		locked, err := lockOccurrences(ctx, q, id, scope)
		if err != nil {
			return err
		}
		i := indexOf(locked, id)
		if i < 0 {
			return notFound()
		}
		target := locked[i]
		now := valuesOf(target.Title, target.Description, target.Location, target.StartsAt, target.PointsValue, target.MaxCheckIns)
		// A web build that sends no opened form compares with the event as it is.
		base := now
		if o := m.Opened; o != nil {
			base = formValues(o)
		}

		// Read under the lock, which a send still in flight holds until it commits.
		saveID := m.GetSaveId()
		var newest *buzzv1.EventOpenedForm // what the newest earlier save to land sent
		if saveID != "" {
			ids := []string{saveID}
			for _, e := range m.EarlierSaves {
				ids = append(ids, e.SaveId)
			}
			rows, err := q.EventSavesLanded(ctx, buzz.EventSavesLandedParams{ActorID: caller.ID, EventID: id, SaveIds: ids})
			if err != nil {
				return err
			}
			byID := map[string]buzz.EventSavesLandedRow{}
			for _, row := range rows {
				byID[row.SaveID] = row
			}
			// A landed save writes, sends and records nothing again.
			if row, ok := byID[saveID]; ok {
				landed, landedCount = target, row.Occurrences
				return nil
			}
			for _, e := range slices.Backward(m.EarlierSaves) {
				row, ok := byID[e.SaveId]
				if !ok {
					continue
				}
				if newest == nil {
					newest = e.Sent
				}
				// The later weeks have had what a series save sent, so they move
				// on from there. A save of this event alone never reached them.
				if row.Action == "event.update_series" {
					base = formValues(e.Sent)
					break
				}
			}
		}
		lastSent := base
		if newest != nil {
			lastSent = formValues(newest)
		}

		sent := valuesOf(f.title, pgText(f.description), pgText(f.location), f.startsAt, f.points, pgInt(f.seats))
		changed, err := changesFrom(base, lastSent, sent, now)
		if err != nil {
			return err
		}
		// Later weeks move only from where the form, or a save it names, left
		// this event. Found anywhere else, even at the sent time, another save
		// may have moved the series already.
		if saveID != "" && changed.startsAt && len(locked) > 1 && now.startsAt != base.startsAt && now.startsAt != lastSent.startsAt {
			return changedSince("time")
		}
		// Later weeks take only what the form moved off base: a value put back on
		// this event alone was never theirs.
		later := differs(sent, base)
		var before []buzz.BuzzEvent // what each event written was
		var writes []editRow        // what each becomes
		for _, current := range locked {
			// The event named is written even with nothing to change: the write
			// stamps it and recounts its seats.
			next, touched := current, current.ID == id
			fields := later
			if current.ID == id {
				fields = changed
			}
			if fields.title {
				next.Title, touched = f.title, true
			}
			if fields.description {
				next.Description, touched = pgText(f.description), true
			}
			if fields.location {
				next.Location, touched = pgText(f.location), true
			}
			if fields.points {
				next.PointsValue, touched = f.points, true
			}
			if fields.seats {
				next.MaxCheckIns, touched = pgInt(f.seats), true
			}
			if fields.startsAt {
				next.StartsAt, touched = f.startsAt, true
				if current.ID != id {
					opened := time.UnixMilli(base.startsAt)
					// With no save id, an event already at the sent time may be a
					// landed save sent again, so no later week changes day.
					if saveID == "" && now.startsAt == f.startsAt.UnixMilli() {
						next.StartsAt = series.Retime(current.StartsAt, opened, f.startsAt)
					} else {
						next.StartsAt = series.ShiftLike(current.StartsAt, opened, f.startsAt)
					}
				}
			}
			if !touched {
				continue
			}
			before = append(before, current)
			writes = append(writes, editRow{
				ID: next.ID, Title: next.Title, Description: textOf(next.Description), Location: textOf(next.Location),
				StartsAt: next.StartsAt, PointsValue: next.PointsValue, MaxCheckIns: intOf(next.MaxCheckIns),
			})
		}

		// The rows stay locked until the commit, so what happens from here to it is
		// the time every scan, RSVP and officer at these events waits. Each step is
		// one statement for all the occurrences, not a few for each of them.
		//
		// Uncapped check-ins skip the counter entirely, because a shared counter is a
		// row every scanner has to serialise on. So the moment a capacity is added
		// the counter may be stale, and the gate it feeds would admit past the limit.
		// Recomputing it from the rows that actually exist, under the row lock (the
		// write does it for every event that has seats), is what makes the fast path
		// safe to turn back off.
		payload, err := json.Marshal(writes)
		if err != nil {
			return err
		}
		wrote, err := q.EventEditMany(ctx, payload)
		if err != nil {
			return err
		}
		written := make(map[string]buzz.BuzzEvent, len(wrote))
		for _, row := range wrote {
			written[row.ID] = row
		}
		rows := make([]buzz.BuzzEvent, len(before))
		for i, was := range before {
			row, ok := written[was.ID]
			if !ok {
				return pgx.ErrNoRows // the row is locked, so it cannot have gone
			}
			rows[i] = row
		}

		// Whoever has been waiting longest gets the free seats now: seats added or the
		// limit lifted, an event that had started moved to a time that has not, or
		// seats freed while it could not give them away. Nothing moves for an event
		// that is over or archived, or when no seat is free or nobody waits, so every
		// edit may ask.
		promoted, err := s.promoteManyInSavepoint(ctx, tx, rows, s.now())
		if err != nil {
			return err
		}
		for i, was := range before {
			if was.ID == id {
				mine = i
			}
			results = append(results, edit{before: was, row: rows[i], promoted: promoted[was.ID]})
		}

		return auditUpdate(ctx, q, caller.ID, saveID, results, mine, scope == buzzv1.EventScope_EVENT_SCOPE_FUTURE && len(results) > 1)
	})
	if err != nil {
		return nil, err
	}
	if landedCount > 0 {
		return updated(landed, notify.NoNotice.Proto(), landedCount, 0), nil
	}

	// Members who RSVPed have the old time or place on their calendar. Past
	// events and archived ones are left alone: nobody is planning around them,
	// and a typo fix there should not email the whole list. One Discord post per
	// edit, however many occurrences it moved. After the commit. The calendar
	// invite is the email, so a member is told once, and a failed send never
	// undoes the edit. Whether an event has started is read now, after the lock
	// wait and the commit, as the TypeScript's Date.now() is.
	now := s.now()
	var movedRows []buzz.BuzzEvent
	var movedPromoted [][]notify.Recipient
	for _, r := range results {
		shifted := r.before.StartsAt.UnixMilli() != r.row.StartsAt.UnixMilli() || r.before.Location != r.row.Location
		if !shifted || r.row.ArchivedAt.Valid || r.row.StartsAt.UnixMilli() <= now.UnixMilli() {
			continue
		}
		movedRows, movedPromoted = append(movedRows, r.row), append(movedPromoted, r.promoted)
	}
	moved := s.toldOf(movedRows, movedPromoted)
	// Every member the edit moved is told, however long the mail server takes: the
	// handler keeps sending past the web's 15 s abort. One ceiling, under the
	// server's WriteTimeout, ends a server that hung. The members who got a seat are
	// told first, and with the rest through one set of senders, so a slow promotion
	// of one occurrence does not hold up the others.
	ctx, cancel := s.notify.WithCeiling(ctx)
	defer cancel()
	var promoted int32
	var seated []notify.Promotion
	for _, r := range results {
		promoted += count(len(r.promoted))
		seated = append(seated, notify.Promotion{Event: inviteEvent(r.row), Members: r.promoted})
	}
	invites := notify.NoNotice
	if len(moved) > 0 || promoted > 0 {
		invites = s.notify.EventChange(ctx, s.q, notify.Moved, moved, seated, true)
	}

	return updated(results[mine].row, invites.Proto(), count(len(results)), promoted), nil
}

// updated is Update's answer: the event named, and what the edit did.
func updated(row buzz.BuzzEvent, invites *buzzv1.Notice, occurrences, promoted int32) *connect.Response[buzzv1.EventServiceUpdateResponse] {
	return connect.NewResponse(&buzzv1.EventServiceUpdateResponse{
		Id: row.ID, Title: row.Title, Description: textOf(row.Description), Location: textOf(row.Location),
		StartsAt: ts(row.StartsAt), PointsValue: row.PointsValue, CheckInEnabled: row.CheckInEnabled,
		MaxCheckIns: intOf(row.MaxCheckIns), CurrentCheckIns: row.CurrentCheckIns, ArchivedAt: tsOf(row.ArchivedAt),
		CreatedById: row.CreatedById, CreatedAt: ts(row.CreatedAt), UpdatedAt: tsOf(row.UpdatedAt),
		Invites: invites, Occurrences: occurrences, Promoted: promoted,
	})
}

func indexOf(rows []buzz.BuzzEvent, id string) int {
	for i, r := range rows {
		if r.ID == id {
			return i
		}
	}
	return -1
}

// auditUpdate writes what an edit changed of the event it was made on, nothing
// when nothing the log names changed there or on a later occurrence. The row
// keeps the save's id, which is how EventSavesLanded knows it again.
func auditUpdate(ctx context.Context, q *buzz.Queries, actor, saveID string, results []edit, at int, wholeSeries bool) error {
	before, after := map[string]any{}, map[string]any{}
	pair := func(key string, from, to any) { before[key], after[key] = from, to }
	nullable := func(t pgtype.Text) any {
		if t.Valid {
			return t.String
		}
		return nil
	}
	was, row := results[at].before, results[at].row
	if was.Title != row.Title {
		pair("title", was.Title, row.Title)
	}
	if was.Location != row.Location {
		pair("location", nullable(was.Location), nullable(row.Location))
	}
	if was.StartsAt.UnixMilli() != row.StartsAt.UnixMilli() {
		pair("startsAt", iso(was.StartsAt), iso(row.StartsAt))
	}
	if was.PointsValue != row.PointsValue {
		pair("points", was.PointsValue, row.PointsValue)
	}
	if was.MaxCheckIns != row.MaxCheckIns {
		pair("seats", seatsOf(was), seatsOf(row))
	}
	if was.Description != row.Description {
		pair("description", nil, "changed")
	}
	// The event named can already hold what its later occurrences are now given.
	later := slices.ContainsFunc(results, func(r edit) bool {
		return r.row.ID != row.ID && (r.before.Title != r.row.Title || r.before.Description != r.row.Description ||
			r.before.Location != r.row.Location || !r.before.StartsAt.Equal(r.row.StartsAt) ||
			r.before.PointsValue != r.row.PointsValue || r.before.MaxCheckIns != r.row.MaxCheckIns)
	})
	if len(before) == 0 && !later {
		return nil
	}
	action := "event.update"
	if wholeSeries {
		action = "event.update_series"
		after["occurrences"] = len(results)
	}
	if saveID != "" {
		after[audit.SaveIDKey] = saveID
	}
	return audit.Record(ctx, q, audit.Entry{
		ActorID: actor, Action: action, TargetType: "event", TargetID: row.ID, TargetLabel: row.Title,
		Before: before, After: after,
	})
}

// SetCheckInEnabled opens or closes the door. It refuses to open one whose event
// ended more than a day ago.
func (s *Service) SetCheckInEnabled(ctx context.Context, req *connect.Request[buzzv1.EventServiceSetCheckInEnabledRequest]) (*connect.Response[buzzv1.EventServiceSetCheckInEnabledResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, enabled := req.Msg.Id, req.Msg.GetEnabled()
	if enabled {
		startsAt, err := s.q.EventStartsAt(ctx, id)
		if noRows(err) {
			return nil, notFound()
		}
		if err != nil {
			return nil, err
		}
		if checkInClosed(startsAt, s.now()) {
			return nil, badRequest("Check-in closes a day after an event starts. This one has ended.")
		}
	}

	var row buzz.EventSetCheckInRow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		if row, err = q.EventSetCheckIn(ctx, buzz.EventSetCheckInParams{ID: id, Enabled: enabled}); noRows(err) {
			return notFound()
		} else if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			ActorID: caller.ID, Action: "event.set_check_in", TargetType: "event", TargetID: row.ID, TargetLabel: row.Title,
			After: map[string]any{"checkInEnabled": row.CheckInEnabled},
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&buzzv1.EventServiceSetCheckInEnabledResponse{Id: row.ID, CheckInEnabled: row.CheckInEnabled}), nil
}

// SetArchived cancels an event, or restores it, or this one and the later ones of
// its series. Archiving an event that has not started is how an officer cancels
// it, so members who RSVPed are told, and told again if it is restored. A past
// event, or one already in the state asked for, tells nobody.
func (s *Service) SetArchived(ctx context.Context, req *connect.Request[buzzv1.EventServiceSetArchivedRequest]) (*connect.Response[buzzv1.EventServiceSetArchivedResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, archive, scope := req.Msg.Id, req.Msg.GetArchived(), scopeOf(req.Msg.Scope)

	var shown buzz.BuzzEvent
	var changes []buzz.BuzzEvent
	var promoted [][]notify.Recipient // who a restore moved onto seats, for each of changes
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		locked, err := lockOccurrences(ctx, q, id, scope)
		if err != nil {
			return err
		}
		i := indexOf(locked, id)
		if i < 0 {
			return notFound()
		}
		target := locked[i]

		for _, current := range locked {
			// Already in the state asked for: nothing to write, nobody to tell.
			if current.ArchivedAt.Valid == archive {
				continue
			}
			// The moment of the archive is read after the lock wait, row by row, as
			// the TypeScript's new Date() is.
			var archivedAt pgtype.Timestamptz
			if archive {
				archivedAt = pgtype.Timestamptz{Time: s.now(), Valid: true}
			}
			row, err := q.EventSetArchivedAt(ctx, buzz.EventSetArchivedAtParams{ID: current.ID, ArchivedAt: archivedAt})
			if err != nil {
				return err
			}
			changes = append(changes, row)
		}

		// A cancel while it was archived freed seats it could not give away, so a
		// restore gives them to whoever has waited longest. The rows stay locked
		// until the commit, so as in Update the line of every occurrence is moved by
		// one statement in one savepoint, once all of them are written.
		promoted = make([][]notify.Recipient, len(changes))
		if !archive && len(changes) > 0 {
			moved, err := s.promoteManyInSavepoint(ctx, tx, changes, s.now())
			if err != nil {
				return err
			}
			for i, row := range changes {
				promoted[i] = moved[row.ID]
			}
		}

		if len(changes) > 0 {
			action, after := "event.archive", map[string]any{"archived": archive}
			if scope == buzzv1.EventScope_EVENT_SCOPE_FUTURE && len(changes) > 1 {
				action, after["occurrences"] = "event.archive_series", len(changes)
			}
			if err := audit.Record(ctx, q, audit.Entry{
				ActorID: caller.ID, Action: action, TargetType: "event", TargetID: target.ID, TargetLabel: target.Title, After: after,
			}); err != nil {
				return err
			}
		}
		shown = target
		if j := indexOf(changes, id); j >= 0 {
			shown = changes[j]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	now := s.now()
	change := notify.Restored
	if archive {
		change = notify.Cancelled
	}
	var toldRows []buzz.BuzzEvent
	var toldPromoted [][]notify.Recipient
	for i, row := range changes {
		if row.StartsAt.UnixMilli() <= now.UnixMilli() {
			continue
		}
		toldRows, toldPromoted = append(toldRows, row), append(toldPromoted, promoted[i])
	}
	told := s.toldOf(toldRows, toldPromoted)
	// Every member is told, as in Update: one ceiling, and the promotions first and
	// through the same senders.
	ctx, cancel := s.notify.WithCeiling(ctx)
	defer cancel()
	var seated []notify.Promotion
	for i, row := range changes {
		seated = append(seated, notify.Promotion{Event: inviteEvent(row), Members: promoted[i]})
	}
	invites := notify.NoNotice
	if len(told) > 0 || slices.ContainsFunc(promoted, func(m []notify.Recipient) bool { return len(m) > 0 }) {
		invites = s.notify.EventChange(ctx, s.q, change, told, seated, true)
	}
	return connect.NewResponse(&buzzv1.EventServiceSetArchivedResponse{
		Id: shown.ID, ArchivedAt: tsOf(shown.ArchivedAt), Occurrences: count(len(changes)), Invites: invites.Proto(),
	}), nil
}

// RegenerateCode is revocation: drawing a new stored key kills a photographed
// poster, and every code made from the old one, at once.
func (s *Service) RegenerateCode(ctx context.Context, req *connect.Request[buzzv1.EventServiceRegenerateCodeRequest]) (*connect.Response[buzzv1.EventServiceRegenerateCodeResponse], error) {
	caller, err := rpc.CallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limit.Assert(ctx, "regenerate-code:"+caller.ID, ratelimit.RegenerateCode); err != nil {
		return nil, err
	}
	for range attempts {
		key, err := s.newKey()
		if err != nil {
			return nil, err
		}
		var row buzz.EventRekeyRow
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			var err error
			if row, err = q.EventRekey(ctx, buzz.EventRekeyParams{ID: req.Msg.Id, CheckInCode: key}); noRows(err) {
				return notFound()
			} else if err != nil {
				return err
			}
			return audit.Record(ctx, q, audit.Entry{
				ActorID: caller.ID, Action: "event.revoke_codes", TargetType: "event", TargetID: row.ID, TargetLabel: row.Title,
			})
		})
		switch {
		case err == nil:
			return connect.NewResponse(&buzzv1.EventServiceRegenerateCodeResponse{Id: row.ID}), nil
		case uniqueViolation(err):
			continue // the key is taken: the transaction rolled back, so draw another
		default:
			return nil, err
		}
	}
	return nil, rpc.Refuse(connect.CodeInternal, "Could not revoke that code.")
}

// PresentCode is the code to show on the projector. It stays the same until
// RegenerateCode draws a new key. Only an officer is sent it, because it admits
// whoever reads it. The window fields are deprecated and kept only for
// oldTabWindow.
func (s *Service) PresentCode(ctx context.Context, req *connect.Request[buzzv1.EventServicePresentCodeRequest]) (*connect.Response[buzzv1.EventServicePresentCodeResponse], error) {
	ev, err := s.q.EventPresentKey(ctx, req.Msg.Id)
	if noRows(err) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	codes, err := checkincode.New(s.authSecret())
	if err != nil {
		// Fail closed: a constant in its place would make every code forgeable.
		return nil, rpc.Refuse(connect.CodeInternal, "Check-in is not configured on this deployment.")
	}
	res := &buzzv1.EventServicePresentCodeResponse{Code: codes.For(ev.ID, ev.CheckInCode)}
	setOldTabWindow(res, s.now())
	return connect.NewResponse(res), nil
}

// setOldTabWindow fills the deprecated fields of PresentCode. It is the one place
// that touches them, so it is the one place that silences staticcheck.
//
//nolint:staticcheck // SA1019: deprecated on purpose, still answered for oldTabWindow.
func setOldTabWindow(res *buzzv1.EventServicePresentCodeResponse, now time.Time) {
	res.WindowEndsAt = float64(now.Add(oldTabWindow).UnixMilli())
	res.WindowMs = int32(oldTabWindow / time.Millisecond)
	res.ServerNow = float64(now.UnixMilli())
}
