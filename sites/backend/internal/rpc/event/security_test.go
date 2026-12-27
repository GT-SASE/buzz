// ports: tests/integration/check-in.integration.test.ts "never carries
// checkInCode in myEvents, myStats, upcoming or home", and the fields
// publicEventColumns leaves out of event.ts. No method of the service sends the
// stored key but PresentCode, which sends the code made from it (the key and a
// MAC), to an officer, and nothing else.
package event

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/GT-SASE/buzz/sites/backend/internal/checkincode"
	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// keyless are the methods that must never send a check-in key: the reads, and
// every write but PresentCode. The writes read the whole row of an event (it is
// what UPDATE ... RETURNING gives), so a response that spread it would send the
// key without anyone seeing it in a diff.
var keyless = []protoreflect.Name{
	"ListAll", "GetById", "ExportAttendance", "MyEvents", "MyStats", "MyRsvps", "RsvpState", "Upcoming", "Peek", "Home",
	"Create", "Update", "SetCheckInEnabled", "SetArchived", "RegenerateCode", "ManualCheckIn", "RemoveCheckIn",
	"CheckIn", "Rsvp", "CancelRsvp", "PendingFeedback", "SubmitFeedback", "Feedback",
}

// No response of such a method has a field that could hold the key: a message
// that is sent cannot be spread from a row that has it.
func TestNoMessageOfAKeylessMethodHasAFieldForTheCheckInKey(t *testing.T) {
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
	for _, name := range keyless {
		m := svc.Methods().ByName(name)
		if m == nil {
			t.Fatalf("EventService has no %s", name)
		}
		walk(name, m.Output())
	}
	// Every method is one or the other, so a new one has to be put in a list.
	if n := svc.Methods().Len(); n != len(keyless)+1 {
		t.Errorf("the service has %d methods, %d of them keyless: PresentCode is the only other", n, len(keyless))
	}
}

// Only the queries that find the event a code names (EventByCheckInKey, which
// Peek uses and never sends on), draw a key (EventInsert, EventRekey) and read
// the key a projector's code is made from (EventPresentKey) name the column. A
// query that feeds a response and names it is how the key would reach one.
func TestOnlyTheQueriesThatNeedTheCheckInKeyNameIt(t *testing.T) {
	allowed := map[string]bool{"EventByCheckInKey": true, "EventInsert": true, "EventRekey": true, "EventPresentKey": true}
	found := map[string]bool{}
	for _, file := range []string{"event_read.sql", "event_write.sql"} {
		src, err := os.ReadFile("../../../db/queries/buzz/" + file) //nolint:gosec // G304: one of the two query files named above.
		if err != nil {
			t.Fatal(err)
		}
		queries := regexp.MustCompile(`(?m)^-- name: (\w+) `).Split(string(src), -1)
		names := regexp.MustCompile(`(?m)^-- name: (\w+) `).FindAllStringSubmatch(string(src), -1)
		if len(queries) != len(names)+1 || len(names) < 10 {
			t.Fatalf("%s: found %d queries", file, len(names))
		}
		for i, n := range names {
			if strings.Contains(sqlOf(queries[i+1]), "checkInCode") {
				found[n[1]] = true
				if !allowed[n[1]] {
					t.Errorf("%s names checkInCode", n[1])
				}
			}
		}
	}
	for name := range allowed {
		if !found[name] {
			t.Errorf("%s does not name checkInCode: this list is stale", name)
		}
	}
}

// Every write is asked to do its work on events whose keys are in the database
// under names no title could be mistaken for, and not one answer, audit row or log
// line contains one, old or new.
func TestNoWriteReturnsOrLogsTheStoredKey(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "a", key: "ZQXKEY27", startsAt: clock.Add(day), seats: 2})
	f.event(spec{id: "b", key: "ZQXKEY28", startsAt: clock.Add(-hour)})
	f.event(spec{id: "c", key: "ZQXKEY29", startsAt: clock.Add(2 * day)})
	f.checkIn("b", "ada", 10, clock)
	f.rsvp("a", "ada", clock)
	officer := f.as("officer")
	yes := true

	var answers []proto.Message
	created := create(t, officer, newEvent("Made now"))
	answers = append(answers, created)
	keys := []string{"ZQXKEY27", "ZQXKEY28", "ZQXKEY29", f.storedKey(created.Id)}
	answers = append(answers, update(t, officer, &buzzv1.EventServiceUpdateRequest{Id: "a", Title: "A moved", Location: ptr("Elsewhere"), StartsAt: stamp(clock.Add(2 * day)), PointsValue: ptr(int32(10)), MaxCheckIns: ptr(int32(3))}))
	answers = append(answers, setArchived(t, officer, "c", true, 0))
	if res, err := officer.SetCheckInEnabled(t.Context(), req(&buzzv1.EventServiceSetCheckInEnabledRequest{Id: "c", Enabled: &yes})); err != nil {
		t.Fatal(err)
	} else {
		answers = append(answers, res.Msg)
	}
	if res, err := officer.RegenerateCode(t.Context(), req(&buzzv1.EventServiceRegenerateCodeRequest{Id: "c"})); err != nil {
		t.Fatal(err)
	} else {
		answers = append(answers, res.Msg)
	}
	keys = append(keys, f.storedKey("c"))
	if res, err := manualCheckIn(officer, "a", "bob@gatech.edu"); err != nil {
		t.Fatal(err)
	} else {
		answers = append(answers, res)
	}
	if res, err := removeCheckIn(officer, "b", "ada"); err != nil {
		t.Fatal(err)
	} else {
		answers = append(answers, res)
	}
	// The member's own writes: the door, a seat, and giving one up.
	bob := f.as("bob")
	if res, err := checkIn(bob, live(t, "b", "ZQXKEY28")); err != nil {
		t.Fatal(err)
	} else {
		answers = append(answers, res)
	}
	if res, err := rsvp(bob, "a"); err != nil {
		t.Fatal(err)
	} else {
		answers = append(answers, res)
	}
	if res, err := cancelRsvp(f.as("ada"), "a"); err != nil {
		t.Fatal(err)
	} else {
		answers = append(answers, res)
	}

	var text []string
	for _, a := range answers {
		text = append(text, protojson.MarshalOptions{EmitUnpopulated: true}.Format(a))
	}
	for _, action := range []string{"event.create", "event.update", "event.set_check_in", "event.archive", "event.revoke_codes", "event.manual_check_in", "event.remove_check_in"} {
		for _, row := range f.audit(action, "") {
			text = append(text, fmt.Sprint(row))
		}
	}
	text = append(text, f.srv.Log.String())
	if len(text) < 17 {
		t.Fatalf("%d texts checked, so the writes did not all run", len(text))
	}
	for i, tx := range text {
		for _, key := range keys {
			if strings.Contains(tx, key) {
				t.Errorf("text %d contains the check-in key %s:\n%s", i, key, tx)
			}
		}
	}
}

// PresentCode sends the code, which is the key and a MAC of the event and so
// admits whoever reads it, to an officer. It is not the key alone, which admits
// nobody, and not what a member may read.
func TestPresentCodeSendsTheCodeNotTheKeyAlone(t *testing.T) {
	f := setup(t)
	f.event(spec{id: "a", key: "ZQXKEY27", startsAt: clock})
	res, err := f.as("officer").PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: "a"}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Code == "ZQXKEY27" || len(res.Msg.Code) != 8+checkincode.MACLength || !strings.HasPrefix(res.Msg.Code, "ZQXKEY27") {
		t.Errorf("code = %q, want the key and a MAC", res.Msg.Code)
	}
	// A member who asks is told nothing of it.
	_, err = f.as("ada").PresentCode(t.Context(), req(&buzzv1.EventServicePresentCodeRequest{Id: "a"}))
	if connect.CodeOf(err) != connect.CodePermissionDenied || strings.Contains(err.Error(), "ZQXKEY27") {
		t.Errorf("a member got %v", err)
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
	peeked, err := ada.Peek(t.Context(), req(&buzzv1.EventServicePeekRequest{Code: live(t, "open", keys[1])}))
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
