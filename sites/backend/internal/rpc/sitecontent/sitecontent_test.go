package sitecontent

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
	"github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1/buzzv1connect"
	"github.com/GT-SASE/buzz/sites/backend/internal/rpc/rpctest"
	"github.com/GT-SASE/buzz/sites/backend/internal/testdb"
)

// serve mounts the service behind the real Mux. A nil pool is for a test that
// must be refused before the handler touches the database.
func serve(t *testing.T, pool *pgxpool.Pool) *rpctest.Server {
	t.Helper()
	return rpctest.Start(t, func(o ...connect.HandlerOption) (string, http.Handler) {
		s := New(pool)
		if pool != nil {
			s = NewWithLimiter(pool, rpctest.Limiter(pool))
		}
		return buzzv1connect.NewSiteContentServiceHandler(s, o...)
	})
}

func as(srv *rpctest.Server, id, role string) buzzv1connect.SiteContentServiceClient {
	return buzzv1connect.NewSiteContentServiceClient(http.DefaultClient, srv.URL, rpctest.As(id, role))
}

// officer is a server over a migrated database, with the officer "ada" in it.
func officer(t *testing.T) (buzzv1connect.SiteContentServiceClient, *pgxpool.Pool, *rpctest.Server) {
	t.Helper()
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "ada", "ADMIN")
	srv := serve(t, pool)
	return as(srv, "ada", "ADMIN"), pool, srv
}

func save(c buzzv1connect.SiteContentServiceClient, t *testing.T, expected int32, content *buzzv1.SiteContent) (int32, error) {
	t.Helper()
	res, err := c.Save(t.Context(), connect.NewRequest(&buzzv1.SiteContentServiceSaveRequest{Content: content, ExpectedVersion: expected}))
	if err != nil {
		return 0, err
	}
	return res.Msg.Version, nil
}

func get(c buzzv1connect.SiteContentServiceClient, t *testing.T, section string) *buzzv1.SiteContentServiceGetResponse {
	t.Helper()
	res, err := c.Get(t.Context(), connect.NewRequest(&buzzv1.SiteContentServiceGetRequest{Section: section}))
	if err != nil {
		t.Fatalf("get %s: %v", section, err)
	}
	return res.Msg
}

func faq(items ...*buzzv1.FaqItem) *buzzv1.SiteContent {
	return &buzzv1.SiteContent{Section: &buzzv1.SiteContent_Faq{Faq: &buzzv1.FaqContent{Items: items}}}
}

func tiers(list ...*buzzv1.SponsorTier) *buzzv1.SiteContent {
	return &buzzv1.SiteContent{Section: &buzzv1.SiteContent_SponsorTiers{SponsorTiers: &buzzv1.SponsorTiersContent{Tiers: list}}}
}

func sponsors(packet string, list ...*buzzv1.Sponsor) *buzzv1.SiteContent {
	return &buzzv1.SiteContent{Section: &buzzv1.SiteContent_Sponsors{Sponsors: &buzzv1.SponsorsContent{Sponsors: list, Packet: packet}}}
}

func links(committee string, list ...*buzzv1.SocialLink) *buzzv1.SiteContent {
	return &buzzv1.SiteContent{Section: &buzzv1.SiteContent_Links{Links: &buzzv1.LinksContent{Socials: list, CommitteeDiscord: committee}}}
}

func programs(list ...*buzzv1.ProgramText) *buzzv1.SiteContent {
	return &buzzv1.SiteContent{Section: &buzzv1.SiteContent_Programs{Programs: &buzzv1.ProgramsContent{Programs: list}}}
}

func gallery(heading string, photos ...*buzzv1.GalleryPhoto) *buzzv1.SiteContent {
	return &buzzv1.SiteContent{Section: &buzzv1.SiteContent_Gallery{Gallery: &buzzv1.GalleryContent{Heading: heading, Photos: photos}}}
}

func question(id string) *buzzv1.FaqItem {
	return &buzzv1.FaqItem{Id: id, Q: "Are there dues?", A: "No.", Group: "joining"}
}

// A member is refused on both methods before anything is read, and a visitor
// with no session before that.
func TestRefusesAMemberBeforeReading(t *testing.T) {
	srv := serve(t, nil)
	member := as(srv, "grace", "MEMBER")
	_, err := member.Get(t.Context(), connect.NewRequest(&buzzv1.SiteContentServiceGetRequest{Section: "faq"}))
	rpctest.Refused(t, "get as a MEMBER", err, connect.CodePermissionDenied, "Officer access required.")
	_, err = save(member, t, 0, faq(question("cost")))
	rpctest.Refused(t, "save as a MEMBER", err, connect.CodePermissionDenied, "Officer access required.")

	anonymous := buzzv1connect.NewSiteContentServiceClient(http.DefaultClient, srv.URL)
	_, err = save(anonymous, t, 0, faq(question("cost")))
	rpctest.Refused(t, "save with no session", err, connect.CodeUnauthenticated, "UNAUTHORIZED")
}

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
			out = append(out, x.GetMessage())
		}
	}
	return out
}

// Each of these is refused before the handler touches the database.
func TestSaveRefusesBeforeWriting(t *testing.T) {
	ada := as(serve(t, nil), "ada", "ADMIN")
	long := strings.Repeat("x", 201)
	perk := func(p ...string) *buzzv1.SponsorTier {
		return &buzzv1.SponsorTier{Tier: "Gold", Amount: "$2,500", Perks: p}
	}
	sponsor := func(logo, href string) *buzzv1.Sponsor {
		return &buzzv1.Sponsor{Name: "Acme", Logo: logo, Href: href}
	}
	link := func(id, label, href string) *buzzv1.SocialLink {
		return &buzzv1.SocialLink{Id: id, Label: label, Href: href}
	}
	program := func(slug string) *buzzv1.ProgramText {
		return &buzzv1.ProgramText{Slug: slug, Body: "Short.", Detail: "Long."}
	}
	photo := func(src, alt string) *buzzv1.GalleryPhoto { return &buzzv1.GalleryPhoto{Src: src, Alt: alt} }
	badSite := []string{"Start the website of sponsor 1 with https:// and give a full address."}
	for name, tc := range map[string]struct {
		content *buzzv1.SiteContent
		want    []string
	}{
		"no section": {&buzzv1.SiteContent{}, []string{"Choose a section to save."}},

		"a blank question and answer": {faq(&buzzv1.FaqItem{Id: "a", Q: "  ", A: "", Group: "chapter"}),
			[]string{"Fill in question 1.", "Fill in the answer to question 1."}},
		"a question over the limit": {faq(&buzzv1.FaqItem{Id: "a", Q: long, A: "No.", Group: "chapter"}),
			[]string{"Keep question 1 to 200 characters or fewer."}},
		"a repeated anchor": {faq(question("cost"), question("cost")),
			[]string{"Question 2 has no anchor of its own. Remove it and add it again."}},
		"an anchor with a space": {faq(question("a b")),
			[]string{"Question 1 has no anchor of its own. Remove it and add it again."}},
		"no heading for a question": {faq(&buzzv1.FaqItem{Id: "a", Q: "Why?", A: "So.", Group: "other"}),
			[]string{"Pick a heading for question 1."}},
		"too many questions": {faq(slices.Repeat([]*buzzv1.FaqItem{question("a")}, 41)...), nil},

		"an empty perk": {tiers(perk("Logo", " ")), []string{"Fill in perk 2 of tier 1."}},
		"two tiers of one name": {tiers(perk("Logo"), perk("Logo")),
			[]string{"Two tiers are named Gold. Give each its own name."}},
		"a tier with no amount": {tiers(&buzzv1.SponsorTier{Tier: "Gold"}), []string{"Fill in the amount of tier 1."}},

		"a sponsor with no logo":     {sponsors("", sponsor("", "")), []string{"Add a logo for sponsor 1."}},
		"a logo on another site":     {sponsors("", sponsor("https://evil.example/a.png", "")), []string{"Add a logo for sponsor 1."}},
		"a logo outside its folder":  {sponsors("", sponsor("/sponsors/../x.png", "")), []string{"Add a logo for sponsor 1."}},
		"a javascript: website":      {sponsors("", sponsor("/page-image/a1", "javascript:alert(1)")), badSite},
		"a plain http website":       {sponsors("", sponsor("/page-image/a1", "http://acme.example")), badSite},
		"a mailto website":           {sponsors("", sponsor("/page-image/a1", "mailto:a@acme.example")), badSite},
		"a website with no host":     {sponsors("", sponsor("/page-image/a1", "https://")), badSite},
		"a website with a user":      {sponsors("", sponsor("/page-image/a1", "https://a@acme.example")), badSite},
		"a website with a backslash": {sponsors("", sponsor("/page-image/a1", `https://acme.example\@evil.example`)), badSite},
		"a website with a space":     {sponsors("", sponsor("/page-image/a1", "https://acme.example/a b")), badSite},
		"a packet on plain http": {sponsors("http://x.example/p.pdf"),
			[]string{"Start the sponsorship packet link with https:// and give a full address."}},
		"a packet that is not a file here": {sponsors("/portal"),
			[]string{"Start the sponsorship packet link with https:// and give a full address."}},

		"a link with no address": {links("", link("other", "Blog", "")), []string{"Fill in the address of link 1."}},
		"a link with no kind":    {links("", link("", "Blog", "https://x.example")), []string{"Choose what kind of link 1 is."}},
		"two links of one kind": {links("", link("discord", "Discord", "https://x.example"), link("discord", "Chat", "https://y.example")),
			[]string{"Link 2 repeats a kind of link. Keep one of each, or choose Other."}},
		"a plain http invite": {links("http://discord.example"),
			[]string{"Start the committee Discord invite with https:// and give a full address."}},

		"a program twice": {programs(program("socials"), program("socials")), []string{"Program 2 does not name a program of its own."}},
		"a blank program": {programs(&buzzv1.ProgramText{Slug: "socials"}),
			[]string{"Fill in the summary of program 1.", "Fill in the details of program 1."}},

		"a gallery with no heading": {gallery(""), []string{"Fill in the gallery heading."}},
		"a photo with no alt text":  {gallery("Trip", photo("/page-image/a1", " ")), []string{"Fill in the description of photo 1."}},
		"a photo from another site": {gallery("Trip", photo("https://x.example/a.jpg", "A")), []string{"Upload a picture for photo 1."}},
		"a photo twice":             {gallery("Trip", photo("/photos/a.jpg", "A"), photo("/photos/a.jpg", "B")), []string{"Photo 2 is already in the gallery."}},
	} {
		_, err := save(ada, t, 0, tc.content)
		got := violations(t, err)
		if tc.want == nil {
			if len(got) == 0 || got[0] != "Keep the list to 40 questions or fewer." {
				t.Errorf("%s: got %q", name, got)
			}
		} else if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestUnknownSectionIsRefusedByTheSchema(t *testing.T) {
	ada := as(serve(t, nil), "ada", "ADMIN")
	_, err := ada.Get(t.Context(), connect.NewRequest(&buzzv1.SiteContentServiceGetRequest{Section: "nav"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v, want invalid_argument", err)
	}
}

// Every section starts with no row, and takes an empty list, which is stored as
// [] and read back as a saved section, not as one never saved.
func TestEverySectionStartsUnsavedAndTakesAnEmptyList(t *testing.T) {
	ada, pool, _ := officer(t)
	for section, content := range map[string]*buzzv1.SiteContent{
		"faq":          faq(),
		"sponsorTiers": tiers(),
		"sponsors":     sponsors(""),
		"links":        links(""),
		"programs":     programs(),
		"gallery":      gallery("Trip"),
	} {
		if before := get(ada, t, section); before.Content != nil || before.Version != 0 {
			t.Errorf("%s: before a save got %v", section, before)
		}
		version, err := save(ada, t, 0, content)
		if err != nil || version != 1 {
			t.Fatalf("%s: save: %d, %v", section, version, err)
		}
		after := get(ada, t, section)
		if after.Version != 1 || !proto.Equal(after.Content, content) {
			t.Errorf("%s: got %v", section, after)
		}
		var stored string
		err = pool.QueryRow(t.Context(), `SELECT content::text FROM buzz_site_content WHERE section = $1`, section).Scan(&stored)
		if err != nil || !strings.Contains(stored, "[]") {
			t.Errorf("%s: stored %q, %v", section, stored, err)
		}
	}
}

// The web's loader reads these keys from the row.
func TestSaveTrimsAndStoresTheNamesTheWebReads(t *testing.T) {
	ada, pool, _ := officer(t)
	_, err := save(ada, t, 0, faq(&buzzv1.FaqItem{Id: "cost", Q: "  Dues?\n", A: " No. ", Group: "joining", OnJoin: true}))
	if err != nil {
		t.Fatal(err)
	}
	var ok bool
	err = pool.QueryRow(t.Context(), `SELECT content = $1::jsonb FROM buzz_site_content WHERE section = 'faq'`,
		`{"items":[{"id":"cost","q":"Dues?","a":"No.","group":"joining","onJoin":true}]}`).Scan(&ok)
	if err != nil || !ok {
		t.Errorf("stored row differs: %v", err)
	}
	if _, err := save(ada, t, 0, links(" https://discord.gg/x ")); err != nil {
		t.Fatal(err)
	}
	if got := get(ada, t, "links").Content.GetLinks().CommitteeDiscord; got != "https://discord.gg/x" {
		t.Errorf("committee invite = %q", got)
	}
}

const stale = "Someone else saved this section after you opened it. Load their version, then make your change again."

func TestAStaleSaveIsRefusedAndChangesNothing(t *testing.T) {
	ada, pool, _ := officer(t)
	answer := func(a string) *buzzv1.SiteContent {
		return faq(&buzzv1.FaqItem{Id: "cost", Q: "Dues?", A: a, Group: "joining"})
	}
	if _, err := save(ada, t, 0, answer("first")); err != nil {
		t.Fatal(err)
	}
	_, err := save(ada, t, 0, answer("a second first save"))
	rpctest.Refused(t, "first save of a saved section", err, connect.CodeAborted, stale)
	if version, err := save(ada, t, 1, answer("second")); err != nil || version != 2 {
		t.Fatalf("second save: %d, %v", version, err)
	}
	_, err = save(ada, t, 1, answer("from the old copy"))
	rpctest.Refused(t, "save from the old copy", err, connect.CodeAborted, stale)

	got := get(ada, t, "faq")
	if got.Version != 2 || got.Content.GetFaq().Items[0].A != "second" {
		t.Errorf("got %v", got)
	}
	var rows int
	var label string
	err = pool.QueryRow(t.Context(), `SELECT count(*), max("targetLabel") FROM buzz_audit_log WHERE action = 'site_content.update' AND "targetId" = 'faq' AND "actorId" = 'ada'`).Scan(&rows, &label)
	if err != nil || rows != 2 || label != "FAQ" {
		t.Errorf("audit rows = %d, label %q, %v; want one for each save that happened", rows, label, err)
	}
}

func TestSavesAreRateLimited(t *testing.T) {
	ada, _, _ := officer(t)
	for version := range int32(20) {
		if _, err := save(ada, t, version, faq()); err != nil {
			t.Fatalf("save %d: %v", version, err)
		}
	}
	_, err := save(ada, t, 20, faq())
	rpctest.Refused(t, "the 21st save in a minute", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
}

// A database without the table (a preview, before production has migrated) says
// so; any other database error is an error, never an empty section.
func TestDatabaseErrorsAreNotAnEmptySection(t *testing.T) {
	ada, pool, srv := officer(t)
	if _, err := pool.Exec(t.Context(), `DROP TABLE buzz_site_content`); err != nil {
		t.Fatal(err)
	}
	const notReady = "Site content is not ready yet. Try again after the next deploy."
	_, err := ada.Get(t.Context(), connect.NewRequest(&buzzv1.SiteContentServiceGetRequest{Section: "faq"}))
	rpctest.Refused(t, "get with no table", err, connect.CodeFailedPrecondition, notReady)
	_, err = save(ada, t, 0, faq())
	rpctest.Refused(t, "save with no table", err, connect.CodeFailedPrecondition, notReady)

	pool.Close()
	_, err = ada.Get(t.Context(), connect.NewRequest(&buzzv1.SiteContentServiceGetRequest{Section: "faq"}))
	rpctest.Refused(t, "get with no database", err, connect.CodeInternal, "Internal server error.")
	if !strings.Contains(srv.Log.String(), "closed pool") {
		t.Errorf("the log does not name the cause: %s", srv.Log)
	}
}
