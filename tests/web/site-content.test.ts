/**
 * The loader of the text officers edit: the code's text until a section is
 * saved, the saved text after, and an error when the database fails.
 */
import {
  afterAll,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";

import defaultsGolden from "../../sites/backend/internal/rpc/sitecontent/testdata/defaults.golden.json";
import storedGolden from "../../sites/backend/internal/rpc/sitecontent/testdata/stored.golden.json";
import { committeeDiscordHref } from "../../sites/web/src/data/committees";
import { programs, sponsorTiers } from "../../sites/web/src/data/content";
import { faqs } from "../../sites/web/src/data/faq";
import { seattlePhotos } from "../../sites/web/src/data/photos-seattle";
import { site } from "../../sites/web/src/data/site";
import { faqSchema, jsonLd } from "../../sites/web/src/lib/seo";
import { httpsHref, packetHref } from "../../sites/web/src/lib/site-content";

mock.module("server-only", () => ({}));

const calls: unknown[][] = [];
let cacheOptions: { tags?: string[]; revalidate?: number } | undefined;
mock.module("next/cache", () => ({
  unstable_cache: (
    fn: unknown,
    _key: unknown,
    options: { tags?: string[]; revalidate?: number },
  ) => {
    cacheOptions = options;
    return fn;
  },
  updateTag: (...args: unknown[]) => calls.push(["tag", ...args]),
  revalidatePath: (...args: unknown[]) => calls.push(["path", ...args]),
}));

let officer = true;
mock.module("../../sites/web/src/app/portal/_lib/session.ts", () => ({
  requireOfficer: async (from: string) => {
    calls.push(["officer", from]);
    if (!officer) throw new Error("NEXT_REDIRECT");
    return { user: { role: "ADMIN" } };
  },
}));

const rows = new Map<string, unknown>();
let failure: (Error & { code?: string }) | null = null;
const query = mock(async (_sql: string, [section]: string[]) => {
  if (failure) throw failure;
  const content = rows.get(section!);
  return { rows: content === undefined ? [] : [{ content }] };
});
mock.module("@buzz/auth/db", () => ({ pool: { query }, db: {} }));

const content = await import("../../sites/web/src/data/site-content");
const { revalidateSiteContent } =
  await import("../../sites/web/src/app/portal/(member)/admin/site-content/revalidate-site-content");

const getters = [
  content.getFaqs,
  content.getSponsorTiers,
  content.getSponsors,
  content.getLinks,
  content.getPrograms,
  content.getGallery,
];

const savedUrl = process.env.DATABASE_URL;

beforeAll(() => {
  // The loader returns early without a database URL; the pool above is the fake.
  process.env.DATABASE_URL = "postgres://app@db.example.test/buzz";
});

afterAll(() => {
  if (savedUrl === undefined) delete process.env.DATABASE_URL;
  else process.env.DATABASE_URL = savedUrl;
});

beforeEach(() => {
  rows.clear();
  failure = null;
  officer = true;
  calls.length = 0;
  query.mockClear();
});

/** Every section, as the site has always shown it. */
async function expectTheCodesText() {
  expect(await content.getFaqs()).toEqual(faqs.map((faq) => ({ ...faq })));
  expect(await content.getSponsorTiers()).toEqual(sponsorTiers);
  expect(await content.getSponsors()).toEqual({ sponsors: [], packet: null });
  const links = await content.getLinks();
  expect(links.socials).toEqual(site.socials.map((social) => ({ ...social })));
  expect(links.discord?.href).toBe("https://discord.gg/vTBgABKf8J");
  expect(links.instagram?.label).toBe("Instagram");
  expect(links.committeeDiscord).toBe(committeeDiscordHref);
  expect(await content.getPrograms()).toEqual(
    programs.map((program) => ({ ...program })),
  );
  const gallery = await content.getGallery();
  expect(gallery.heading).toBe("Seattle, October 2026.");
  expect(gallery.photos).toEqual(
    seattlePhotos.map(({ src, alt }) => ({ src, alt })),
  );
}

describe("a section nobody has saved", () => {
  it("shows the text in the code", async () => {
    await expectTheCodesText();
  });

  it("shows it with no database, without asking one", async () => {
    delete process.env.DATABASE_URL;
    try {
      await expectTheCodesText();
      expect(query).not.toHaveBeenCalled();
    } finally {
      process.env.DATABASE_URL = "postgres://app@db.example.test/buzz";
    }
  });

  it("shows it on a database that has not made the table yet", async () => {
    failure = Object.assign(new Error('relation "buzz_site_content"'), {
      code: "42P01",
    });
    await expectTheCodesText();
  });
});

describe("a database error", () => {
  it("throws for every section, and never answers with the code's text", async () => {
    failure = new Error("connect ECONNREFUSED 127.0.0.1:5432");
    for (const get of getters) {
      await expect(get()).rejects.toThrow("ECONNREFUSED");
    }
  });

  it("throws for any other SQL error too", async () => {
    failure = Object.assign(new Error("permission denied"), { code: "42501" });
    for (const get of getters) {
      await expect(get()).rejects.toThrow("permission denied");
    }
  });
});

describe("a saved empty list", () => {
  it("is shown as empty, not replaced by the code's text", async () => {
    rows.set("faq", { items: [] });
    rows.set("sponsorTiers", { tiers: [] });
    rows.set("sponsors", { sponsors: [], packet: "" });
    rows.set("links", { socials: [], committeeDiscord: "" });
    rows.set("gallery", { heading: "Trip", lead: "", photos: [] });

    expect(await content.getFaqs()).toEqual([]);
    expect(await content.getSponsorTiers()).toEqual([]);
    expect(await content.getSponsors()).toEqual({ sponsors: [], packet: null });
    const links = await content.getLinks();
    expect(links.socials).toEqual([]);
    expect(links.discord).toBeUndefined();
    expect(links.committeeDiscord).toBe("");
    expect((await content.getGallery()).photos).toEqual([]);
  });

  it("leaves the programs, which the code names, with the code's text", async () => {
    rows.set("programs", { programs: [] });
    expect(await content.getPrograms()).toEqual(
      programs.map((program) => ({ ...program })),
    );
  });
});

// Go's tests hold the same two files: what it stores, and its limits.
describe("the names and the built-in text Go and the web share", () => {
  it("reads every field of every section as Go stores it", async () => {
    for (const [section, row] of Object.entries(storedGolden)) {
      rows.set(section, row);
    }
    const { faq, sponsorTiers: tiers, sponsors, links } = storedGolden;

    expect(await content.getFaqs()).toEqual(faq.items);
    expect(await content.getSponsorTiers()).toEqual(tiers.tiers);
    expect(await content.getSponsors()).toEqual({
      sponsors: sponsors.sponsors,
      packet: { href: sponsors.packet },
    });
    const shown = await content.getLinks();
    expect(shown.socials).toEqual(links.socials);
    expect(shown.discord).toEqual(links.socials[0]);
    expect(shown.committeeDiscord).toBe(links.committeeDiscord);
    expect(
      (await content.getPrograms()).find(({ slug }) => slug === "socials"),
    ).toMatchObject(storedGolden.programs.programs[0]!);
    expect(await content.getGallery()).toEqual(storedGolden.gallery);
  });

  it("starts each form from the text Go can store as it is", () => {
    expect(defaultsGolden as unknown).toEqual(content.siteContentDefaults);
  });
});

// A row from an older or a later release, or edited by hand.
describe("a stored document in another shape", () => {
  it("has the default for a field it does not hold", async () => {
    rows.set("faq", {});
    rows.set("sponsorTiers", { tiers: [{ tier: "Gold", later: true }] });
    rows.set("sponsors", { sponsors: null });
    rows.set("links", { socials: [{ id: "discord", label: "No address" }] });
    rows.set("programs", {
      programs: [{ slug: "socials", body: "New body." }],
    });
    rows.set("gallery", { heading: "Trip" });

    expect(await content.getFaqs()).toEqual([]);
    expect(await content.getSponsorTiers()).toEqual([
      { tier: "Gold", amount: "", perks: [] },
    ]);
    expect(await content.getSponsors()).toEqual({ sponsors: [], packet: null });
    const links = await content.getLinks();
    expect(links.socials).toEqual([]);
    expect(links.committeeDiscord).toBe("");
    const socials = (await content.getPrograms()).find(
      ({ slug }) => slug === "socials",
    );
    expect(socials?.body).toBe("New body.");
    expect(socials?.detail).toBe(
      programs.find(({ slug }) => slug === "socials")!.detail,
    );
    expect(await content.getGallery()).toEqual({
      heading: "Trip",
      lead: "",
      photos: [],
    });
  });

  it("shows the code's text where it does not fit, and logs that once", async () => {
    const logged = spyOn(console, "error").mockImplementation(() => undefined);
    try {
      rows.set("faq", { items: "gone" });
      rows.set("sponsorTiers", []);
      rows.set("sponsors", { sponsors: [null] });
      rows.set("links", "text");
      rows.set("programs", { programs: {} });
      rows.set("gallery", { heading: 7 });

      await expectTheCodesText();
      await expectTheCodesText();
      expect(logged).toHaveBeenCalledTimes(6);
    } finally {
      logged.mockRestore();
    }
  });
});

describe("a saved section", () => {
  it("replaces a program's text by slug and ignores one the code does not name", async () => {
    rows.set("programs", {
      programs: [
        { slug: "socials", body: "New body.", detail: "New detail." },
        { slug: "gone", body: "x", detail: "y" },
      ],
    });
    const shown = await content.getPrograms();
    expect(shown.map((program) => program.slug)).toEqual(
      programs.map((program) => program.slug),
    );
    expect(shown.find((program) => program.slug === "socials")).toMatchObject({
      title: "Socials",
      body: "New body.",
      detail: "New detail.",
    });
    expect(shown[0]?.body).toBe(programs[0].body);
  });

  it("keeps a bundled photo's import and passes an upload's address on", async () => {
    rows.set("gallery", {
      heading: "Trip",
      lead: "Two photos.",
      photos: [
        { src: "/photos/seattle-fountain.jpg", alt: "Fountain" },
        { src: "/page-image/abc-123", alt: "Upload" },
      ],
    });
    expect((await content.getGallery()).photos).toEqual([
      { src: seattlePhotos[4].src, alt: "Fountain" },
      { src: "/page-image/abc-123", alt: "Upload" },
    ]);
  });

  // Go checks these before it stores them; the page checks them again.
  it("drops a link or picture that is not what Go lets in", async () => {
    rows.set("links", {
      socials: [
        { id: "discord", label: "Bad", href: "javascript:alert(1)" },
        { id: "instagram", label: "Good", href: "https://example.com/a" },
        { id: "engage", label: "Plain", href: "http://example.com" },
      ],
      committeeDiscord: "data:text/html,x",
    });
    rows.set("sponsors", {
      sponsors: [
        { name: "Elsewhere", logo: "https://evil.example/a.png", href: "" },
        { name: "Acme", logo: "/page-image/a1", href: "http://acme.example" },
      ],
      packet: "javascript:alert(1)",
    });
    rows.set("gallery", {
      heading: "Trip",
      lead: "",
      photos: [{ src: "https://evil.example/a.jpg", alt: "x" }],
    });

    const links = await content.getLinks();
    expect(links.socials.map((social) => social.label)).toEqual(["Good"]);
    expect(links.discord).toBeUndefined();
    expect(links.committeeDiscord).toBe("");
    expect(await content.getSponsors()).toEqual({
      sponsors: [{ name: "Acme", logo: "/page-image/a1", href: undefined }],
      packet: null,
    });
    expect((await content.getGallery()).photos).toEqual([]);
  });

  it("cannot close its JSON-LD script", async () => {
    rows.set("faq", {
      items: [
        {
          id: "a",
          q: "</script><script>alert(1)</script>?",
          a: "No.",
          group: "joining",
          onJoin: true,
        },
      ],
    });
    const { __html } = jsonLd(faqSchema(await content.getFaqs()));
    expect(__html).not.toContain("<");
    const graph = JSON.parse(__html) as { mainEntity: { name: string }[] };
    expect(graph.mainEntity[0]?.name).toContain("</script>");
  });
});

describe("links", () => {
  it("are https with no user name, or nothing", () => {
    for (const href of [
      "http://a.example",
      "javascript:alert(1)",
      "mailto:a@a.example",
      "//a.example",
      "/events",
      "https://user@a.example",
      "https://",
      "",
    ]) {
      expect(httpsHref(href)).toBe("");
    }
    expect(httpsHref("https://a.example/x?y=1")).toBe(
      "https://a.example/x?y=1",
    );
    expect(packetHref("/sponsors/packet.pdf")).toBe("/sponsors/packet.pdf");
    expect(packetHref("/portal")).toBe("");
  });
});

describe("revalidateSiteContent", () => {
  it("expires the sections at once, then every prerendered public page", async () => {
    await revalidateSiteContent();

    expect(calls).toEqual([
      ["officer", "/portal/admin/site-content"],
      ["tag", content.SITE_CONTENT_TAG],
      ["path", "/", "layout"],
    ]);
  });

  it("revalidates nothing for a caller who is not an officer", async () => {
    officer = false;

    await expect(revalidateSiteContent()).rejects.toThrow("NEXT_REDIRECT");
    expect(calls.filter(([kind]) => kind !== "officer")).toEqual([]);
  });

  it("caches the loader under the tag it revalidates, for at most an hour", () => {
    expect(cacheOptions?.tags).toEqual([content.SITE_CONTENT_TAG]);
    expect(cacheOptions?.revalidate).toBeLessThanOrEqual(3600);
  });
});
