// ports: tests/api/announcement-router.test.ts
// ports: tests/integration/announcement.integration.test.ts (the banner's own
// cases; its page list, sitemap and /{slug} cases belong to the page router)
package announcement

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// serve mounts the service behind the real Mux. A nil pool is for a test that
// must be refused before the handler: a handler that ran would dereference it,
// and the call would answer Internal.
func serve(t *testing.T, pool *pgxpool.Pool) *rpctest.Server {
	t.Helper()
	return rpctest.Start(t, func(o ...connect.HandlerOption) (string, http.Handler) {
		return buzzv1connect.NewAnnouncementServiceHandler(New(pool), o...)
	})
}

func as(srv *rpctest.Server, id, role string) buzzv1connect.AnnouncementServiceClient {
	return buzzv1connect.NewAnnouncementServiceClient(http.DefaultClient, srv.URL, rpctest.As(id, role))
}

func set(enabled bool, message, label, href string) *connect.Request[buzzv1.AnnouncementServiceSetRequest] {
	return connect.NewRequest(&buzzv1.AnnouncementServiceSetRequest{Enabled: enabled, Message: message, LinkLabel: label, LinkHref: href})
}

// A member is refused on both methods before anything is read, and a visitor
// with no session before that.
func TestRefusesAMemberBeforeReading(t *testing.T) {
	srv := serve(t, nil)
	member := as(srv, "grace", "MEMBER")
	_, err := member.Get(t.Context(), connect.NewRequest(&buzzv1.AnnouncementServiceGetRequest{}))
	rpctest.Refused(t, "get as a MEMBER", err, connect.CodePermissionDenied, "Officer access required.")
	_, err = member.Set(t.Context(), set(true, "Spring kickoff is Thursday.", "See the calendar", "/events"))
	rpctest.Refused(t, "set as a MEMBER", err, connect.CodePermissionDenied, "Officer access required.")

	anonymous := buzzv1connect.NewAnnouncementServiceClient(http.DefaultClient, srv.URL)
	_, err = anonymous.Get(t.Context(), connect.NewRequest(&buzzv1.AnnouncementServiceGetRequest{}))
	rpctest.Refused(t, "get with no session", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
}

const startTheLink = "Start the link with / for a page on this site or https:// for another site."

// violations are what a refused Set names, as "field: message" and the message
// alone for a problem with the request as a whole.
func violations(t *testing.T, err error) []string {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
		t.Fatalf("got %v, want an invalid_argument error", err)
	}
	var out []string
	for _, d := range ce.Details() {
		v, derr := d.Value()
		if derr != nil {
			t.Fatal(derr)
		}
		for _, x := range v.(*validate.Violations).Violations {
			field := ""
			if e := x.GetField().GetElements(); len(e) > 0 {
				field = e[0].GetFieldName() + ": "
			}
			out = append(out, field+x.GetMessage())
		}
	}
	return out
}

// Each of these is refused before the handler touches the database, with the
// violations zod would have listed: the field limits, then the one about the
// link as a whole.
func TestSetRefusesBeforeWriting(t *testing.T) {
	srv := serve(t, nil)
	officer := as(srv, "ada", "ADMIN")
	long := strings.Repeat("x", 41)
	for name, tc := range map[string]struct {
		message, label, href string
		want                 []string
	}{
		"an empty message":            {"   ", "See the calendar", "/events", []string{"message: Enter a message."}},
		"a message over the limit":    {strings.Repeat("x", 201), "See the calendar", "/events", []string{"message: Keep the message to 200 characters or fewer."}},
		"a label without an address":  {"Hi", "See the calendar", "", []string{"Give the link both a label and an address, or neither."}},
		"an address without a label":  {"Hi", "", "/events", []string{"Give the link both a label and an address, or neither."}},
		"a label over the limit":      {"Hi", long, "/events", []string{"link_label: Keep the link label to 40 characters or fewer."}},
		"a javascript: address":       {"Hi", "Go", "javascript:alert(1)", []string{startTheLink}},
		"a protocol-relative address": {"Hi", "Go", "//evil.example/x", []string{startTheLink}},
		"a plain http address":        {"Hi", "Go", "http://example.com", []string{startTheLink}},
		"a backslash after the slash": {"Hi", "Go", `/\evil.example`, []string{startTheLink}},
		"an address with a space":     {"Hi", "Go", "/events now", []string{"The link cannot contain spaces."}},
		"a malformed https address":   {"Hi", "Go", "https://", []string{"That link is not a valid URL."}},
		// Beyond the cases of announcement-router.test.ts.
		"an address over the limit": {"Hi", "Go", "/" + strings.Repeat("x", 500), []string{"link_href: Keep the link to 500 characters or fewer."}},
		"every problem at once": {"", long, "http://example.com", []string{
			"message: Enter a message.",
			"link_label: Keep the link label to 40 characters or fewer.",
			startTheLink,
		}},
	} {
		_, err := officer.Set(t.Context(), set(true, tc.message, tc.label, tc.href))
		if got := violations(t, err); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

// zod trims first and counts code points, so the limits are checked on what is
// stored and an emoji counts once, though it is two UTF-16 units.
// protovalidate counts code points but cannot trim.
func TestParseTrimsAndCountsCodePoints(t *testing.T) {
	ok := func(message, label, href string) error {
		_, err := parse(&buzzv1.AnnouncementServiceSetRequest{Message: message, LinkLabel: label, LinkHref: href})
		return err
	}
	for name, err := range map[string]error{
		"padding does not count":     ok("  "+strings.Repeat("x", 200)+"\t\n", "", ""),
		"200 emoji":                  ok(strings.Repeat("🚀", 200), "", ""),
		"a label of 40 emoji":        ok("Hi", strings.Repeat("🚀", 40), "/a"),
		"a label of 40 characters":   ok("Hi", strings.Repeat("x", 40), "/a"),
		"an address of 500 emoji":    ok("Hi", "Go", "/"+strings.Repeat("🚀", 499)),
		"an address of 500 units":    ok("Hi", "Go", "/"+strings.Repeat("x", 499)),
		"padding around the address": ok("Hi", " Go ", "  /events  "),
		// strings.TrimSpace would drop a NEL, and String.prototype.trim keeps it.
		"a NEL is not white space": ok("\u0085", "", ""),
	} {
		if err != nil {
			t.Errorf("%s: %v, want it accepted", name, err)
		}
	}
	for name, err := range map[string]error{
		"201 emoji":               ok(strings.Repeat("🚀", 201), "", ""),
		"a label of 41 emoji":     ok("Hi", strings.Repeat("🚀", 41), "/a"),
		"an address of 501 emoji": ok("Hi", "Go", "/"+strings.Repeat("🚀", 500)),
		"a BOM is white space":    ok("\xef\xbb\xbf\xef\xbb\xbf", "", ""),
		"an ideographic space":    ok("Hi", "Go", "/a\xe3\x80\x80b"),
		"a line separator inside": ok("Hi", "Go", "/a\xe2\x80\xa8b"),
	} {
		if err == nil {
			t.Errorf("%s: accepted, want it refused", name)
		}
	}
}

func TestHrefProblem(t *testing.T) {
	// The accepted values of announcement-router.test.ts.
	for _, href := range []string{"", "/", "/events", "/events#past", "https://example.com/a?b=1"} {
		if got := hrefProblem(href); got != "" {
			t.Errorf("hrefProblem(%q) = %q, want none", href, got)
		}
	}
	for href, want := range map[string]string{
		"/a b":                 "The link cannot contain spaces.",
		"/a\tb":                "The link cannot contain spaces.",
		"//evil.example/x":     startTheLink,
		`/\evil.example`:       startTheLink, // a browser reads it as //evil.example
		"javascript:alert(1)":  startTheLink,
		"http://example.com":   startTheLink,
		"HTTPS://example.com":  startTheLink,
		"events":               startTheLink,
		"https://":             "That link is not a valid URL.",
		"https://exa mple.com": "The link cannot contain spaces.",
	} {
		if got := hrefProblem(href); got != want {
			t.Errorf("hrefProblem(%q) = %q, want %q", href, got, want)
		}
	}
}

// Each value is what `new URL(value)` does under Node for an https address.
func TestValidURL(t *testing.T) {
	for href, want := range map[string]bool{
		"https://example.com":            true,
		"https://example.com/a?b=1#c":    true,
		"https://example.com:8443/x":     true,
		"https://example.com:":           true,
		"https://example.com:65535":      true,
		"https://example.com:65536":      false,
		"https://example.com:99999":      false,
		"https://example.com:80a":        false,
		"https://":                       false,
		"https:///":                      false,
		"https://:80":                    false,
		"https://?q=1":                   false,
		"https:///example.com":           true, // the parser skips extra slashes
		`https://\example.com`:           true,
		`https://example.com\path`:       true,
		"https://user@example.com":       true,
		"https://user:pw@example.com":    true,
		"https://@example.com":           true,
		"https://user@":                  false,
		"https://[::1]":                  true,
		"https://[::1]:8080/x":           true,
		"https://[::1":                   false,
		"https://[::1]x":                 false,
		"https://[1.2.3.4]":              false,
		"https://[fe80::1%eth0]":         false,
		"https://exa<mple.com":           false,
		"https://exa|mple.com":           false,
		"https://exa^mple.com":           false,
		"https://ex%41mple.com":          true,
		"https://exa%mple.com":           false,
		"https://exa%2fmple.com":         false,
		"https://example.com/<>|^%zz":    true,
		"https://münchen.example/straße": true,
	} {
		if got := validURL(href); got != want {
			t.Errorf("validURL(%q) = %v, want %v", href, got, want)
		}
	}
}

type row struct {
	title, description, body, createdByID string
	published                             bool
	updatedAt                             time.Time
}

func bannerRows(t *testing.T, pool *pgxpool.Pool) (rows []row) {
	t.Helper()
	res, err := pool.Query(t.Context(), `SELECT title, description, body, published, "createdById", "updatedAt" FROM buzz_page WHERE slug = 'site-banner'`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	for res.Next() {
		var r row
		if err := res.Scan(&r.title, &r.description, &r.body, &r.published, &r.createdByID, &r.updatedAt); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r)
	}
	if err := res.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestSetStoresTheBannerInThePageRow(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "ada", "ADMIN")
	officer := as(serve(t, pool), "ada", "ADMIN")

	res, err := officer.Set(t.Context(), set(true, "  Spring kickoff is Thursday.  ", "See the calendar", "/events"))
	if err != nil {
		t.Fatal(err)
	}
	rows := bannerRows(t, pool)
	if len(rows) != 1 {
		t.Fatalf("%d rows under the slug, want 1", len(rows))
	}
	want := row{title: "Spring kickoff is Thursday.", description: "See the calendar", body: "/events", published: true, createdByID: "ada"}
	got := rows[0]
	if got.title != want.title || got.description != want.description || got.body != want.body || got.published != want.published || got.createdByID != want.createdByID {
		t.Errorf("row = %+v, want %+v", got, want)
	}
	if !res.Msg.UpdatedAt.AsTime().Equal(got.updatedAt) {
		t.Errorf("the reply's updatedAt %v is not the row's %v", res.Msg.UpdatedAt.AsTime(), got.updatedAt)
	}
}

func TestSetSavesASwitchedOffBannerWithoutALink(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "ada", "ADMIN")
	officer := as(serve(t, pool), "ada", "ADMIN")

	if _, err := officer.Set(t.Context(), set(false, "Back in August.", "", "")); err != nil {
		t.Fatal(err)
	}
	rows := bannerRows(t, pool)
	if len(rows) != 1 || rows[0].published || rows[0].description != "" || rows[0].body != "" {
		t.Errorf("rows = %+v, want one that is off with no link", rows)
	}
}

func TestGetBeforeAndAfterASave(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "ada", "ADMIN")
	officer := as(serve(t, pool), "ada", "ADMIN")
	get := func() *buzzv1.AnnouncementServiceGetResponse {
		t.Helper()
		res, err := officer.Get(t.Context(), connect.NewRequest(&buzzv1.AnnouncementServiceGetRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	// An off, empty banner before one is ever saved.
	if m := get(); m.Enabled || m.Message != "" || m.LinkLabel != "" || m.LinkHref != "" || m.UpdatedAt != nil {
		t.Errorf("before a save: %v, want an off, empty banner with no updatedAt", m)
	}

	saved, err := officer.Set(t.Context(), set(true, "Spring kickoff is Thursday.", "See the calendar", "/events"))
	if err != nil {
		t.Fatal(err)
	}
	m := get()
	if !m.Enabled || m.Message != "Spring kickoff is Thursday." || m.LinkLabel != "See the calendar" || m.LinkHref != "/events" {
		t.Errorf("after a save: %v, want the form's fields back", m)
	}
	if !m.UpdatedAt.AsTime().Equal(saved.Msg.UpdatedAt.AsTime()) {
		t.Errorf("updatedAt %v, want the save's %v", m.UpdatedAt.AsTime(), saved.Msg.UpdatedAt.AsTime())
	}

	// Switching it off keeps the text for later.
	if _, err := officer.Set(t.Context(), set(false, "Spring kickoff is Thursday.", "", "")); err != nil {
		t.Fatal(err)
	}
	if m := get(); m.Enabled || m.Message != "Spring kickoff is Thursday." {
		t.Errorf("after switching off: %v, want it off with its text kept", m)
	}
}

// Every save is a new version and the row stays one, however many saves and by
// whoever: the first saver stays its creator.
func TestEverySaveIsANewVersionOfOneRow(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "ada", "ADMIN")
	rpctest.User(t, pool, "grace", "SUPER_ADMIN")
	srv := serve(t, pool)

	first, err := as(srv, "ada", "ADMIN").Set(t.Context(), set(true, "Spring kickoff is Thursday.", "See the calendar", "/events"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	second, err := as(srv, "grace", "SUPER_ADMIN").Set(t.Context(), set(true, "Kickoff moved to Friday.", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	if !second.Msg.UpdatedAt.AsTime().After(first.Msg.UpdatedAt.AsTime()) {
		t.Errorf("second save at %v, want after the first at %v", second.Msg.UpdatedAt.AsTime(), first.Msg.UpdatedAt.AsTime())
	}
	rows := bannerRows(t, pool)
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	if rows[0].title != "Kickoff moved to Friday." || rows[0].description != "" || rows[0].createdByID != "ada" {
		t.Errorf("row = %+v, want the second text, no link, and ada as creator", rows[0])
	}
}

// A save that says what it was edited from does not replace another's.
func TestSetFromAnOpenedBanner(t *testing.T) {
	testdb.Parallel(t)
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "ada", "ADMIN")
	officer := as(serve(t, pool), "ada", "ADMIN")
	banner := func(message string) *buzzv1.AnnouncementOpenedForm {
		return &buzzv1.AnnouncementOpenedForm{Enabled: true, Message: message}
	}
	save := func(message string, opened *buzzv1.AnnouncementOpenedForm) error {
		req := set(true, message, "", "")
		req.Msg.Opened = opened
		_, err := officer.Set(t.Context(), req)
		return err
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	held := func() string {
		t.Helper()
		res, err := officer.Get(t.Context(), connect.NewRequest(&buzzv1.AnnouncementServiceGetRequest{}))
		check(err)
		return res.Msg.Message
	}

	// The first save is edited from the empty banner Get answers with.
	empty := &buzzv1.AnnouncementOpenedForm{}
	check(save("Monday", empty))
	// Sent again after a lost answer.
	check(save("Monday", empty))
	// The next save starts from the first one.
	check(save("Tuesday", banner("Monday")))

	const refusal = "Someone else saved the banner. Copy your text, then load their version."
	rpctest.Refused(t, "save over a change", save("Friday", banner("Monday")), connect.CodeAborted, refusal)
	rpctest.Refused(t, "a second first save", save("Friday", empty), connect.CodeAborted, refusal)
	if got := held(); got != "Tuesday" {
		t.Errorf("message = %q, want the refused saves to write nothing", got)
	}

	// A web build that sends no opened banner saves over anything, as before.
	check(save("Friday", nil))
	if got := held(); got != "Friday" {
		t.Errorf("message = %q", got)
	}
}
