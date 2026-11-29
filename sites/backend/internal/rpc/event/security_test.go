// ports: tests/integration/check-in.integration.test.ts "never carries
// checkInCode in myEvents, myStats, upcoming or home", and the fields
// publicEventColumns leaves out of event.ts. The reads of this file's service
// are the ones named in reads below: a write added later (create, regenerate)
// answers an officer for itself.
package event

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// reads are the methods that only read, and so must never send a check-in key.
var reads = []protoreflect.Name{
	"ListAll", "GetById", "ExportAttendance", "MyEvents", "MyStats", "MyRsvps", "RsvpState", "Upcoming", "Peek", "Home",
}

// No response of a read has a field that could hold the key: a message that is
// sent cannot be spread from a row that has it, which is how a bearer
// credential leaks without anyone seeing it in a diff.
func TestNoMessageOfAReadHasAFieldForTheCheckInKey(t *testing.T) {
	svc := buzzv1.File_buzz_v1_event_proto.Services().ByName("EventService")
	seen := map[protoreflect.FullName]bool{}
	var walk func(method protoreflect.Name, md protoreflect.MessageDescriptor)
	walk = func(method protoreflect.Name, md protoreflect.MessageDescriptor) {
		if seen[md.FullName()] {
			return
		}
		seen[md.FullName()] = true
		for i := range md.Fields().Len() {
			f := md.Fields().Get(i)
			if n := string(f.Name()); strings.Contains(n, "check_in_code") || strings.Contains(n, "check_in_key") || strings.HasSuffix(n, "_key") || n == "key" {
				t.Errorf("%s: %s.%s could hold the check-in key", method, md.FullName(), n)
			}
			if f.Message() != nil {
				walk(method, f.Message())
			}
		}
	}
	for _, name := range reads {
		m := svc.Methods().ByName(name)
		if m == nil {
			t.Fatalf("EventService has no %s", name)
		}
		walk(name, m.Output())
	}
}

// Only EventByCheckInKey, which Peek uses to find the event a code names and
// never sends on, selects the column. A query that feeds a response and names it
// is how it would reach one.
func TestOnlyTheDoorLookupSelectsTheCheckInKey(t *testing.T) {
	src, err := os.ReadFile("../../../db/queries/buzz/event_read.sql")
	if err != nil {
		t.Fatal(err)
	}
	queries := regexp.MustCompile(`(?m)^-- name: (\w+) `).Split(string(src), -1)
	names := regexp.MustCompile(`(?m)^-- name: (\w+) `).FindAllStringSubmatch(string(src), -1)
	if len(queries) != len(names)+1 || len(names) < 10 {
		t.Fatalf("found %d queries", len(names))
	}
	for i, n := range names {
		if strings.Contains(sqlOf(queries[i+1]), "checkInCode") && n[1] != "EventByCheckInKey" {
			t.Errorf("%s selects checkInCode", n[1])
		}
	}
}

// sqlOf is a query without its comment lines, which may name the column.
func sqlOf(query string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(query, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// The key is in the database under a name no title or description could be
// mistaken for. Every read, as an officer and as a member, is asked about every
// event, and not one answer contains it.
func TestNoReadReturnsTheCheckInKey(t *testing.T) {
	f := setup(t)
	keys := []string{"ZQXKEY27", "ZQXKEY28", "ZQXKEY29", "ZQXKEY30"}
	f.event(spec{id: "past", key: keys[0], startsAt: clock.Add(-3 * day), location: "CULC"})
	f.event(spec{id: "open", key: keys[1], startsAt: clock.Add(-hour), seats: 2})
	f.event(spec{id: "later", key: keys[2], startsAt: clock.Add(day), seats: 1})
	f.event(spec{id: "hidden", key: keys[3], startsAt: clock.Add(-hour), archived: true})
	f.exec(`INSERT INTO buzz_event_series_member ("eventId", "seriesId", cadence, "position") VALUES ('later', 'sr', 'weekly', 1)`)
	f.checkIn("past", "ada", 10, clock.Add(-3*day))
	f.checkIn("open", "ada", 10, clock.Add(-30*time.Minute))
	f.checkIn("open", "bob", 10, clock.Add(-20*time.Minute))
	f.rsvp("later", "ada", clock)
	f.wait("later", "bob", clock)
	eventIDs := []string{"past", "open", "later", "hidden"}

	var answers []proto.Message
	office, ada := f.as("officer"), f.as("ada")
	answers = append(answers, listAll(t, office, nil, nil))
	for _, id := range eventIDs {
		answers = append(answers, getByID(t, office, id))
	}
	for _, id := range eventIDs {
		res, err := office.ExportAttendance(t.Context(), req(&buzzv1.EventServiceExportAttendanceRequest{Id: id}))
		if err != nil {
			t.Fatal(err)
		}
		answers = append(answers, res.Msg)
	}
	answers = append(answers,
		&buzzv1.EventServiceMyEventsResponse{Events: myEvents(t, ada)},
		stats(t, ada),
		rsvpState(t, ada, eventIDs...),
		&buzzv1.EventServiceUpcomingResponse{Events: upcoming(t, ada)},
		home(t, ada),
	)
	rsvps, err := ada.MyRsvps(t.Context(), req(&buzzv1.EventServiceMyRsvpsRequest{EventIds: eventIDs}))
	if err != nil {
		t.Fatal(err)
	}
	answers = append(answers, rsvps.Msg)
	// The member holds a valid code, which starts with the key: what comes
	// back names the event and not the key.
	peeked, err := ada.Peek(t.Context(), req(&buzzv1.EventServicePeekRequest{Code: live(t, "open", keys[1], clock)}))
	if err != nil {
		t.Fatal(err)
	}
	if peeked.Msg.Event == nil {
		t.Fatal("the code did not name the event, so this checks nothing")
	}
	answers = append(answers, peeked.Msg)

	// A read that found nothing would prove nothing, so check that the answers
	// that list events and people name some.
	var text []string
	for _, a := range answers {
		text = append(text, protojson.MarshalOptions{EmitUnpopulated: true}.Format(a))
	}
	for i, tx := range text {
		for _, key := range keys {
			if strings.Contains(tx, key) {
				t.Errorf("%T contains the check-in key %s:\n%s", answers[i], key, tx)
			}
		}
	}
	for i, want := range map[int]string{
		0:  "Event hidden",   // listAll
		2:  "bob@gatech.edu", // getById("open")
		5:  "ada@gatech.edu", // exportAttendance("past")
		9:  "Event past",     // myEvents
		12: "Event later",    // upcoming
		15: "Event open",     // peek
	} {
		if !strings.Contains(text[i], want) {
			t.Errorf("answer %d (%T) does not name %q, so it is not checking real rows:\n%s", i, answers[i], want, text[i])
		}
	}
}
