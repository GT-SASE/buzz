package sitecontent

import (
	"embed"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"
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

func TestCheckRefuses(t *testing.T) {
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
		"too many questions": {faq(slices.Repeat([]*buzzv1.FaqItem{question("a")}, 41)...), []string{"Keep the list to 40 questions or fewer."}},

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

		// A character nobody sees, in a one-line text or an address.
		"a name of only a zero-width space": {sponsors("", &buzzv1.Sponsor{Name: "\u200b", Logo: "/page-image/a1"}),
			[]string{"Retype the name of sponsor 1: it has a character that does not show."}},
		"a label written backwards": {links("", link("other", "gol\u202eB", "https://x.example")),
			[]string{"Retype the label of link 1: it has a character that does not show."}},
		"an address with a zero-width space": {links("", link("other", "Blog", "https://x\u200b.example")),
			[]string{"Retype the address of link 1: it has a character that does not show."}},
		"an invite with a direction mark": {links("https://discord.example/\u200f"),
			[]string{"Retype the committee Discord invite: it has a character that does not show."}},
		"a heading with a word joiner": {gallery("Tr\u2060ip"),
			[]string{"Retype the gallery heading: it has a character that does not show."}},
		"a NUL in a question": {faq(&buzzv1.FaqItem{Id: "a", Q: "Why\x00?", A: "So.", Group: "joining"}),
			[]string{"Retype question 1: it has a character that does not show."}},
		"a NUL in an answer": {faq(&buzzv1.FaqItem{Id: "a", Q: "Why?", A: "So\x00.", Group: "joining"}),
			[]string{"Retype the answer to question 1: it has a character that does not show."}},
	} {
		_, err := check(tc.content)
		if got := violations(t, err); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

// An emoji is several characters joined by one that does not show on its own.
func TestLongTextKeepsEmojiJoiners(t *testing.T) {
	const family = "\U0001F468\u200d\U0001F469\u200d\U0001F467"
	if _, err := check(faq(&buzzv1.FaqItem{Id: "a", Q: "Who?", A: family, Group: "joining"})); err != nil {
		t.Errorf("an answer: %v", err)
	}
	if _, err := check(programs(&buzzv1.ProgramText{Slug: "socials", Body: family, Detail: family})); err != nil {
		t.Errorf("a program: %v", err)
	}
}

// One violation, not one per item: a request cannot make the answer as long as
// the list it sent.
func TestAListOverItsLimitIsOneViolation(t *testing.T) {
	over := func(n int) []*buzzv1.FaqItem { return slices.Repeat([]*buzzv1.FaqItem{{}}, n) }
	for want, content := range map[string]*buzzv1.SiteContent{
		"Keep the list to 40 questions or fewer.": faq(over(41)...),
		"Keep the list to 8 tiers or fewer.":      tiers(slices.Repeat([]*buzzv1.SponsorTier{{}}, 9)...),
		"Keep the list to 12 perks in a tier or fewer.": tiers(&buzzv1.SponsorTier{Tier: "Gold", Amount: "$1", Perks: make([]string, 13)},
			&buzzv1.SponsorTier{}),
		"Keep the list to 60 sponsors or fewer.": sponsors("", slices.Repeat([]*buzzv1.Sponsor{{}}, 61)...),
		"Keep the list to 12 links or fewer.":    links("", slices.Repeat([]*buzzv1.SocialLink{{}}, 13)...),
		"Keep the list to 20 programs or fewer.": programs(slices.Repeat([]*buzzv1.ProgramText{{}}, 21)...),
		"Keep the list to 30 photos or fewer.":   gallery("Trip", slices.Repeat([]*buzzv1.GalleryPhoto{{}}, 31)...),
	} {
		_, err := check(content)
		if got := violations(t, err); !slices.Equal(got, []string{want}) {
			t.Errorf("got %d violations, first %q, want only %q", len(got), got[0], want)
		}
	}
}

//go:embed testdata/*.golden.json
var goldens embed.FS

// golden reads a file of testdata: each section as it is stored, by its key. The
// web's tests read the same files, so the names are held on both sides.
func golden(t *testing.T, name string) map[string]json.RawMessage {
	t.Helper()
	raw, err := goldens.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 6 {
		t.Fatalf("%s holds %d sections, want all 6", name, len(out))
	}
	return out
}

// defaults.golden.json is the text built into the web app, which a form starts
// from, so each section of it has to be saveable as it is. stored.golden.json
// has something in every field.
func TestTheGoldenSectionsAreStoredAsTheyAre(t *testing.T) {
	for _, file := range []string{"defaults.golden.json", "stored.golden.json"} {
		ada, pool, _ := officer(t)
		for section, raw := range golden(t, file) {
			content, doc := empty(section)
			if err := protojson.Unmarshal(raw, doc); err != nil {
				t.Fatalf("%s %s: %v", file, section, err)
			}
			if _, err := save(ada, t, 0, content); err != nil {
				t.Fatalf("%s %s: %v %q", file, section, err, violations(t, err))
			}
			var same bool
			var stored string
			err := pool.QueryRow(t.Context(), `SELECT content = $2::jsonb, content::text FROM buzz_site_content WHERE section = $1`,
				section, string(raw)).Scan(&same, &stored)
			if err != nil || !same {
				t.Errorf("%s %s: stored %s, %v", file, section, stored, err)
			}
		}
	}
}

// Invalid saves count too, so they cannot be repeated without end.
func TestTheRateLimitComesBeforeValidation(t *testing.T) {
	ada, _, _ := officer(t)
	for range 20 {
		_, err := save(ada, t, 0, gallery(""))
		violations(t, err)
	}
	_, err := save(ada, t, 0, gallery(""))
	rpctest.Refused(t, "the 21st save in a minute", err, connect.CodeResourceExhausted, "Too many requests. Try again shortly.")
}

// Every save is kept: the newest is live, and before walks back one at a time.
func TestEverySaveIsKept(t *testing.T) {
	ada, pool, _ := officer(t)
	answer := func(a string) *buzzv1.SiteContent {
		return faq(&buzzv1.FaqItem{Id: "cost", Q: "Dues?", A: a, Group: "joining"})
	}
	for i, a := range []string{"first text", "second text", "third text"} {
		if _, err := save(ada, t, int32(i), answer(a)); err != nil {
			t.Fatal(err)
		}
	}
	for before, want := range map[int32]struct {
		version int32
		answer  string
	}{0: {3, "third text"}, 3: {2, "second text"}, 2: {1, "first text"}, 1: {0, ""}} {
		res, err := ada.Get(t.Context(), connect.NewRequest(&buzzv1.SiteContentServiceGetRequest{Section: "faq", Before: before}))
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if items := res.Msg.Content.GetFaq().GetItems(); len(items) > 0 {
			got = items[0].A
		}
		if res.Msg.Version != want.version || got != want.answer {
			t.Errorf("before %d: got version %d %q, want %d %q", before, res.Msg.Version, got, want.version, want.answer)
		}
	}

	_, err := save(ada, t, 9, answer("from a version that never was"))
	rpctest.Refused(t, "save ahead of the live version", err, connect.CodeAborted, stale)

	var rows int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM buzz_site_content WHERE section = 'faq'`).Scan(&rows); err != nil || rows != 3 {
		t.Errorf("rows = %d, %v", rows, err)
	}
	var logged string
	err = pool.QueryRow(t.Context(), `SELECT string_agg(concat(before, after), ' ') FROM buzz_audit_log WHERE action = 'site_content.update'`).Scan(&logged)
	if err != nil || strings.Contains(logged, "text") {
		t.Errorf("the audit log holds content: %q, %v", logged, err)
	}
}

// A row a later or earlier release wrote in another shape: the form gets no
// content, as for a section never saved, and a save replaces it.
func TestAStoredDocumentThatCannotBeReadCanBeSavedOver(t *testing.T) {
	ada, pool, _ := officer(t)
	_, err := pool.Exec(t.Context(), `INSERT INTO buzz_site_content (section, version, content) VALUES ('faq', 3, '{"items":"gone"}')`)
	if err != nil {
		t.Fatal(err)
	}
	if got := get(ada, t, "faq"); got.Version != 3 || got.Content != nil {
		t.Errorf("got %v", got)
	}
	if version, err := save(ada, t, 3, faq()); err != nil || version != 4 {
		t.Fatalf("save: %d, %v", version, err)
	}
	if got := get(ada, t, "faq"); got.Content == nil {
		t.Errorf("after the save got %v", got)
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
