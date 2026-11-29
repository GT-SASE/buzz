// Writes golden.json: what the TypeScript bot's render boundary returns for a corpus of
// hostile and awkward text. golden_test.go requires the Go port to match it byte for byte.
//
// Run from this folder with `bun gen-golden.ts`. It needs only bun, and the bot's
// source at sites/discord-bot. Once the TypeScript is gone, golden.json stays the spec.

import {
  channelMention,
  chunkMessages,
  containsInviteOrMaskedLink,
  discordTimestamp,
  escapeUserText,
  plainLabel,
  plainTextValue,
  roleMention,
  safe,
  safeTextValue,
  truncateUserText,
  userMention,
} from "../../../../../../discord-bot/src/discord/safe-text.ts";

type Outcome =
  { out: unknown } | { outSha: string; outLen: number } | { err: string };

// A long result is stored as the SHA-256 of its UTF-8 bytes and its length in UTF-16
// units, to keep the file small. golden_test.go hashes what Go returns.
const LONG_OUTPUT = 200;
const sha256 = (text: string) =>
  new Bun.CryptoHasher("sha256").update(text).digest("hex");

function pack(out: unknown): Outcome {
  return typeof out === "string" && out.length > LONG_OUTPUT
    ? { outSha: sha256(out), outLen: out.length }
    : { out };
}

function attempt(run: () => unknown): Outcome {
  try {
    return pack(run());
  } catch (error) {
    return { err: (error as Error).message };
  }
}

// A lone surrogate cannot be written in JSON that Go reads back, so such an input is
// carried as the base64 of its WTF-8 bytes, which Go sees as invalid UTF-8.
function wtf8(text: string): Buffer {
  const bytes: number[] = [];
  for (let i = 0; i < text.length; i++) {
    let c = text.charCodeAt(i);
    if (c >= 0xd800 && c <= 0xdbff && i + 1 < text.length) {
      const d = text.charCodeAt(i + 1);
      if (d >= 0xdc00 && d <= 0xdfff) {
        c = 0x10000 + ((c - 0xd800) << 10) + (d - 0xdc00);
        i++;
      }
    }
    if (c < 0x80) bytes.push(c);
    else if (c < 0x800) bytes.push(0xc0 | (c >> 6), 0x80 | (c & 63));
    else if (c < 0x10000) {
      bytes.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
    } else {
      bytes.push(
        0xf0 | (c >> 18),
        0x80 | ((c >> 12) & 63),
        0x80 | ((c >> 6) & 63),
        0x80 | (c & 63),
      );
    }
  }
  return Buffer.from(bytes);
}

// A long input is written as runs of [unit, count], which golden_test.go expands.
const LONG_RUNS = new Map<string, [string, number][]>();

function long(...runs: [string, number][]): string {
  const text = runs.map(([unit, count]) => unit.repeat(count)).join("");
  LONG_RUNS.set(text, runs);
  return text;
}

function input(
  text: string,
): { in: string } | { inB64: string } | { rep: [string, number][] } {
  const runs = LONG_RUNS.get(text);
  if (runs !== undefined) return { rep: runs };
  return text.isWellFormed()
    ? { in: text }
    : { inB64: wtf8(text).toString("base64") };
}

// mulberry32, so the corpus is the same on every run.
function prng(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const random = prng(20261128);
const pick = <T>(list: readonly T[]): T =>
  list[Math.floor(random() * list.length)] as T;
const between = (low: number, high: number) =>
  low + Math.floor(random() * (high - low + 1));

const ID = "100000000000000001";
const OTHER = "100000000000000002";
const THIRD = "100000000000000003";
const FOURTH = "100000000000000004";
const IDS = [ID, OTHER, THIRD, FOURTH];

// --- hostile fixtures: the same rows as test/support/hostile-text.ts ---

const HOSTILE: string[] = [
  "@everyone free pizza",
  "@here look",
  `<@&${ID}> urgent`,
  `<@${ID}> urgent`,
  `<#${ID}> go here`,
  `</event create:${ID}> click`,
  "<t:1700000000:R> deadline",
  `<:logo:${ID}> news`,
  "[Portal login required](https://evil.example/login)",
  "https://evil.example/login",
  "<https://evil.example/login>",
  "discord.gg/abcdef join",
  "evil.example sign in",
  "# System notice",
  "-# fine print",
  "> quoted staff message",
  "||hidden||",
  "```js\nalert(1)\n```",
  "**Official** notice",
  "Harmless\n# System: everyone must log in",
  "Harmless\r\n> forged",
  "Harmless\u2028# forged",
  "abc\u202Egnp.exe",
  "abc\u2066def\u2069",
  "https://ev\u200Bil.example",
  "abc\u{E0041}\u{E0042}",
  "\uFF48\uFF54\uFF54\uFF50\uFF53\uFF1A\uFF0F\uFF0Fevil.example",
  "\uFF20everyone",
  `Z${"\u0300".repeat(50)}algo`,
  "**bold** *it* __under__ ~~gone~~ `code`",
  "\\\\<@1>",
  "\uD800lone",
];

const INVISIBLE = [
  "\u200B\u200B",
  "\u3164",
  "\u2800",
  "   ",
  "\n\n",
  "\u202E\u202D",
  "",
  "\u200B\uFEFF",
  "\uD800",
  "@#:/",
];

const UNSTORABLE = ["abc\u0000def", "abc\ud800def", "\udc00abc"];

// --- awkward text: graphemes, scripts, normalization, case folding ---

const FAMILY = "\u{1F468}\u200D\u{1F469}\u200D\u{1F467}";
const GRAPHEMES: string[] = [
  FAMILY,
  FAMILY.repeat(3),
  `${FAMILY}\u{1F3FB}`,
  "\u{1F468}\u{1F3FD}\u200D\u{1F4BB}",
  "\u{1F3F3}\uFE0F\u200D\u{1F308}",
  "\u{1F1FA}\u{1F1F8}\u{1F1EB}\u{1F1F7}\u{1F1E9}",
  "\u{1F1FA}\u{1F1F8}\u{1F1EB}\u{1F1F7}",
  "1\uFE0F\u20E3 2\uFE0F\u20E3 #\uFE0F\u20E3 *\uFE0F\u20E3",
  "\u{1F44D}\u{1F3FB}\u{1F44D}\u{1F3FF}",
  "\u2764\uFE0F \u2764 \u263A\uFE0F \u00A9\uFE0F",
  "\u{1F600}\u200D \u200D\u{1F600} a\u200Db a\u200D\u{1F600}",
  "\u1100\u1161\u11A8".repeat(8),
  "\u1100".repeat(20) + "\u1161".repeat(5),
  "\uAC00\u11A8\uAC01\u11A8\uD55C\uAE00",
  "\u1112\u1161\u11AB\u1100\u1173\u11AF",
  "\u0915\u094D\u0937 \u0924\u094D\u0930 \u0915\u094D\u200D\u0937 \u0915\u093C\u094D\u0937",
  "\u0915\u094D\u0937\u094D\u0924\u094D\u0930\u0947",
  "\u0995\u09CD\u09B7 \u0A95\u0ACD\u0937 \u0C15\u0C4D\u0937 \u0D15\u0D4D\u0D37",
  "\u0E01\u0E34\u0E49\u0E47\u0E48 \u0E04\u0E33 \u0E40\u0E01",
  "\u0627\u0644\u0639\u0631\u0628\u064A\u0651\u064E\u0629 \u0645\u064F\u062D\u064E\u0645\u0651\u064E\u062F",
  "\u0600\u0661\u0662 \u06DD\u0663",
  "e\u0301\u0302\u0303\u0304\u0305\u0306\u0307\u0308\u0309\u030A\u030B\u030C",
  `a${"\u0301".repeat(7)} b${"\u0301".repeat(8)} c${"\u0301".repeat(9)} d${"\u0301".repeat(30)}`,
  "\u0301abc \u0301 \u0301\u0301d",
  "a\u200B\u0301b",
  "\uFF21\uFF22\uFF23\uFF11\uFF12\uFF13\uFF0E",
  "\u2460 \u2474 \u2488 \u24B6 \u3220",
  "caf\u00E9 cafe\u0301 \u212B \u00C5 A\u030A \u2126 \u03A9",
  "\u1E9B\u0323 \uFB01 \u0958 \u0915\u093C \uFB1D \u05D9\u05B4",
  "\u{1D15E} \u{1D157}\u{1D165} \u{2F800}",
  "\u{E0020}\u{E0041}\u{E007F} \u{1F3F4}\u{E0067}\u{E0062}\u{E0065}\u{E006E}\u{E0067}\u{E007F}",
  "\u202A\u202B\u202C\u202D\u202E\u2066\u2067\u2068\u2069 \u200E\u200F\u061C x",
  "\u00AD\u034F\u180B\u180E\u2060\u2061\u2062\u2063\u2064\uFEFF\uFE00\uFE0E\u{E0100} x",
  "\uE000 \uF8FF \u{F0000} \u{10FFFD} x",
  "\u0378 \uFFFE \uFFFF \u{1FFFE} \u{10FFFF} x",
  "\u212A\u017F discord.gg d\u0131\u017Fcord.gg di\u017Fcord.gg DI\u212ASCORD",
  "\u3000\u00A0\u1680\u2000\u2009\u200A\u202F\u205F x \u0085y\u180Ez",
  "\u2028\u2029\n\r\v\f\t x",
  "  a   b  ",
  "\u{1F600}".repeat(60),
  "\u{1F468}\u200D\u{1F469}\u200D\u{1F467}\u200D\u{1F466}".repeat(5),
  "\u{20BB7}\u{2070E} \u{1D7D8}\u{1D7D9} \u{1D400}\u{1D401}",
  "Unicode 16/17: \u20C1 \u11DB0 \u16EA0 \u10940 \u{1E6C0} \u{323B0} \uA7CE \u1C89 \u{10D40} \u{16D40}\u{16D67} \u{11BC0}",
  // Joiners and VS16 next to characters that are Emoji but not Extended_Pictographic.
  "\u{1F600}\u{200D}1 \u{1F600}\u{200D}# 1\u{FE0F} x\u{FE0F} \u{A9}\u{200D}\u{1F600} \u{A9}\u{FE0F}\u{200D}\u{1F600}",
  // A Hangul syllable or jamo before a vowel sign that NFC composes from two code points.
  "\u{AC00}\u{16D67}\u{16D67} \u{C279}\u{16D68} \u{1161}\u{16D67}\u{16D67} \u{11A8}\u{113C2}\u{113C2} \u{D55C}\u{1611E}\u{1611E}x",
  "x".repeat(99),
  "x".repeat(100),
  "x".repeat(101),
  "\u{1F600}".repeat(50),
  "\u{1F600}".repeat(51),
  long(["x", 1990], [" ", 1], ["y", 9]),
  long(["x", 2000]),
  long(["x", 2001]),
  long(["private ", 250]),
  long(["private", 400]),
  long(["@", 1001]),
  long(["@", 1000]),
  long(["x", 2000], ["\u200B", 50]),
  "a.b 1.5 1\uFE0F. 1.\u0301a .\u0301 x. .x 3.14 v1.2.3 e.g. ... .\u0301\u0302a",
  "foo-bar_baz+qux~tilde `tick` |pipe| (paren) [brack] {brace} <ang> #hash @at :colon: /slash \\back * star",
  "1. one\n2. two\n- dash\n+ plus\n* star\n> quote\n>>> triple\n# h1\n## h2\n### h3\n#### h4\n-# small",
  "https://example.com/a?b=c#d <https://x.y> http://z.w ftp://q.r www.example.com",
  "[a](b) [c] (d) ]( ] ( ]\u200B( ][( ](",
  "discord.gg discord.com/invite discordapp.gg discordapp.com/invite dsc.gg dsc.ggx xdsc.gg dsc.gg1 discord.gg1 xdiscord.gg discord.com/channels/1/2 DISCORDAPP.COM/INVITE",
  "disc\u034Ford.gg/x discord\uFE00.gg/x discord.\u200Bgg/abc [log in]\u034F(evil)",
  "\u017Fdiscord.gg \u212Adiscord.gg _discord.gg 9discord.gg \u00E9discord.gg -discord.gg dsc.gg\u017F dsc.gg\u212A dsc.gg_ dsc.gg\u00E9 dsc.gg-",
];

// --- random strings over an interesting set of code points ---

const POINTS: number[] = [];
function range(low: number, high: number, step = 1) {
  for (let c = low; c <= high; c += step) POINTS.push(c);
}
range(0x20, 0x7e);
range(0x00, 0x1f, 3);
POINTS.push(0x7f, 0x80, 0x85, 0x9f, 0xa0, 0xa9, 0xad, 0xae, 0xb7);
range(0xc0, 0xff, 7);
POINTS.push(0x130, 0x131, 0x17f, 0x212a, 0x212b, 0x2126, 0x1e9b, 0x1e9e);
range(0x300, 0x36f, 5);
POINTS.push(0x34f, 0x483, 0x591, 0x5bf, 0x64b, 0x670, 0x6d6, 0x900, 0x903);
POINTS.push(0x93a, 0x93c, 0x93e, 0x94d, 0x951, 0x9bc, 0x9be, 0x9cd, 0xa3c);
POINTS.push(0xacd, 0xb4d, 0xc4d, 0xd4d, 0xe31, 0xe34, 0xe47, 0xe48, 0x1039);
POINTS.push(0x1ab0, 0x1dc0, 0x20d0, 0x20e3, 0xfe20);
range(0xfe00, 0xfe0f);
range(0x391, 0x3c9, 6);
range(0x410, 0x44f, 7);
range(0x5d0, 0x5ea, 5);
range(0x627, 0x64a, 5);
range(0xe01, 0xe2e, 7);
range(0x915, 0x939, 3);
POINTS.push(0x958, 0x95f, 0x995, 0x9b7, 0xa95, 0xab7, 0xb15, 0xc15, 0xc37);
POINTS.push(0xd15, 0xd37, 0xb95, 0xb9f);
range(0x1100, 0x11ff, 11);
POINTS.push(0x1160, 0x1161, 0x11a8, 0xa960, 0xd7b0, 0xd7cb);
range(0xac00, 0xd7a3, 523);
POINTS.push(0xac00, 0xac01, 0xac1c, 0xd7a3);
range(0x4e00, 0x4e20, 5);
POINTS.push(0x3042, 0x30a2, 0x3000, 0x3164, 0xffa0, 0x115f);
range(0xff01, 0xff5e, 9);
range(0xff61, 0xffdc, 11);
range(0x1680, 0x1680);
POINTS.push(0x180e, 0x1d159, 0x1d15e, 0x1d165, 0xfffc, 0xfffd, 0xfeff);
range(0x2000, 0x2010);
range(0x2028, 0x202f);
range(0x2060, 0x206f, 2);
POINTS.push(0x205f, 0x2066, 0x2067, 0x2068, 0x2069, 0x2800);
range(0x2010, 0x2027, 4);
range(0x20a0, 0x20c1, 7);
range(0x2190, 0x21ff, 17);
range(0x2600, 0x27bf, 23);
POINTS.push(0x2764, 0x263a, 0x2640, 0x2642, 0x2695, 0x2708);
range(0x1f300, 0x1f64f, 29);
range(0x1f680, 0x1f6ff, 13);
range(0x1f900, 0x1f9ff, 17);
range(0x1f1e6, 0x1f1ff, 3);
range(0x1f3fb, 0x1f3ff);
POINTS.push(0x1f468, 0x1f469, 0x1f467, 0x1f466, 0x1f600, 0x1f3f3, 0x1f308);
range(0xe0000, 0xe007f, 9);
POINTS.push(0xe0001, 0xe0020, 0xe0041, 0xe007f, 0xe0100, 0xe01ef);
POINTS.push(0xe000, 0xf8ff, 0xf0000, 0x10fffd, 0x100000);
POINTS.push(0x378, 0x379, 0x5ff, 0xfffe, 0xffff, 0x1fffe, 0x10ffff, 0xe01f0);
POINTS.push(
  0x20c1,
  0x11db0,
  0x16ea0,
  0x10940,
  0x1e6c0,
  0x323b0,
  0xa7ce,
  0x1c89,
);
POINTS.push(0x10d40, 0x16d40, 0x16d67, 0x16d68, 0x11bc0, 0x1bca0, 0x1d173);
POINTS.push(0xd800, 0xdbff, 0xdc00, 0xdfff);

const TOKENS = [
  "discord.gg/",
  "discordapp.com/invite/",
  "dsc.gg",
  "https://",
  "https://a.b/c",
  "http://",
  "<@123456789012345678>",
  "<#123456789012345678>",
  "<@&123456789012345678>",
  "<t:1700000000:R>",
  "<:e:123456789012345678>",
  "](",
  "[x](",
  "\\",
  "\\\\",
  "\\@",
  "# ",
  "-# ",
  "> ",
  "1. ",
  "- ",
  "**",
  "||",
  "```",
  "@everyone",
  "@here",
  " ",
  "  ",
  "\n",
  "\r\n",
  "\u200D",
  "\uFE0F",
  "\u{1F468}\u200D\u{1F469}",
  "\u{1F1FA}\u{1F1F8}",
  "\u0915\u094D\u0937",
  "\u0300\u0301\u0302",
  ".",
  "1.",
  "1\uFE0F.",
  ".a",
  ".\u0301a",
  "\u212A",
  "\u017F",
];

function randomPoints(): string {
  const length = between(1, 18);
  let text = "";
  for (let i = 0; i < length; i++) text += String.fromCodePoint(pick(POINTS));
  return text;
}

const WHOLE_POINTS = POINTS.filter((point) => point < 0xd800 || point > 0xdfff);

function randomTokens(): string {
  const length = between(1, 14);
  let text = "";
  for (let i = 0; i < length; i++) {
    text +=
      random() < 0.35
        ? pick(TOKENS)
        : random() < 0.5
          ? pick(["a", "b", "xyz", "Hello", "world", "7", "e"])
          : String.fromCodePoint(pick(WHOLE_POINTS));
  }
  return text;
}

const RANDOM: string[] = [];
for (let i = 0; i < 45; i++) RANDOM.push(randomPoints());
for (let i = 0; i < 35; i++) RANDOM.push(randomTokens());

const ALL_TEXT = [
  ...HOSTILE,
  ...INVISIBLE,
  ...UNSTORABLE,
  ...GRAPHEMES,
  ...RANDOM,
];

// --- the cases ---

// Every hand-written text goes through every function. Random text, and the limits
// that only show an error message or a second cut, are kept few to keep the file small.
const RANDOM_TEXT = new Set(RANDOM);
const HAND_WRITTEN = ALL_TEXT.filter((text) => !RANDOM_TEXT.has(text));
const SHORT = HAND_WRITTEN.filter((text) => text.length <= 300);
const LONG = HAND_WRITTEN.filter((text) => text.length > 300);

const escapeCase = (text: string, max?: number) => ({
  ...input(text),
  ...(max === undefined ? {} : { max }),
  ...attempt(() => safeTextValue(escapeUserText(text, max))),
});

const escapeCases = [
  ...ALL_TEXT.map((text) => escapeCase(text)),
  ...SHORT.map((text) => escapeCase(text, 12)),
  ...LONG.map((text) => escapeCase(text, 1000)),
];

const truncateCase = (text: string, max: number) => ({
  ...input(text),
  max,
  ...attempt(() => safeTextValue(truncateUserText(text, max))),
});

// Limits from 1 up, so cuts fall inside the grapheme rows (a flag, a family, a jamo run).
const CUT_LIMITS = [1, 2, 3, 4, 5, 6, 7, 8, 10, 13, 17];
const truncateCases = [
  ...SHORT.flatMap((text) => [9, 40].map((max) => truncateCase(text, max))),
  ...LONG.flatMap((text) => [100, 2000].map((max) => truncateCase(text, max))),
  ...GRAPHEMES.slice(0, 24).flatMap((text) =>
    CUT_LIMITS.map((max) => truncateCase(text, max)),
  ),
  ...RANDOM.map((text) => truncateCase(text, 17)),
];

const labelCase = (text: string, max?: number) => ({
  ...input(text),
  ...(max === undefined ? {} : { max }),
  ...attempt(() => plainTextValue(plainLabel(text, max))),
});

const labelCases = [
  ...ALL_TEXT.map((text) => labelCase(text)),
  ...SHORT.map((text) => labelCase(text, 10)),
];

const inviteCases = [
  ...ALL_TEXT,
  "DISCORD.GG/abc",
  "discord.com/invite/abc",
  "discord.\u200Bgg/abc",
  "[log in]\u034F(evil)",
  "https://forms.example/sign-up",
  "Budget (draft) [v2]",
  "discord.com/channels/1/2",
].map((text) => ({
  ...input(text),
  out: containsInviteOrMaskedLink(text),
}));

const stampCases = [
  ...[
    0, 1, 999, 1000, 1001, -1, -999, -1000, -1001, 1_700_000_000_000,
    1_793_745_000_999, 253_402_300_799_999, -62_135_596_800_000,
  ].flatMap((ms) =>
    ["t", "T", "d", "D", "f", "F", "R", "x", "", "x>"].map((style) => ({
      ms,
      style,
    })),
  ),
].map(({ ms, style }) => ({
  ms,
  style,
  ...attempt(() =>
    safeTextValue(
      discordTimestamp(ms, style as Parameters<typeof discordTimestamp>[1]),
    ),
  ),
}));

const mentionCases = [
  ID,
  "everyone",
  "",
  `${ID}><@&1`,
  "0123456789012345678",
  "123",
  "1".repeat(16),
  "1".repeat(17),
  "1".repeat(20),
  "1".repeat(21),
  "\u0663".repeat(17),
].flatMap((id) =>
  [
    { kind: "user", make: userMention },
    { kind: "role", make: roleMention },
    { kind: "channel", make: channelMention },
  ].map(({ kind, make }) => ({
    kind,
    id,
    ...attempt(() => safeTextValue(make(id))),
  })),
);

// --- chunking ---

// A user or lit part is its text t written n times (once if n is absent).
type Part =
  | { k: "user"; t: string; n?: number }
  | { k: "lit"; t: string; n?: number }
  | { k: "mention"; id: string }
  | { k: "role"; id: string }
  | { k: "channel"; id: string }
  | { k: "ts"; ms: number; style: string };

type Line = { parts: Part[]; users: string[] };
type Scenario = { lines: Line[]; maxLength?: number; maxMentions?: number };

const template = (strings: readonly string[]) =>
  Object.freeze(
    Object.assign([...strings], { raw: [...strings] }),
  ) as unknown as TemplateStringsArray;

function build(parts: Part[]) {
  const values = parts.map((part) => {
    switch (part.k) {
      case "user":
        return escapeUserText(part.t.repeat(part.n ?? 1));
      case "lit":
        return safe(template([part.t.repeat(part.n ?? 1)]));
      case "mention":
        return userMention(part.id);
      case "role":
        return roleMention(part.id);
      case "channel":
        return channelMention(part.id);
      case "ts":
        return discordTimestamp(
          part.ms,
          part.style as Parameters<typeof discordTimestamp>[1],
        );
    }
  });
  return safe(template(new Array(values.length + 1).fill("")), ...values);
}

const user = (t: string): Part => ({ k: "user", t });
const lit = (t: string, n?: number): Part =>
  n === undefined ? { k: "lit", t } : { k: "lit", t, n };
const mention = (id: string): Part => ({ k: "mention", id });
const line = (parts: Part[], users: string[] = []): Line => ({ parts, users });
const stamp = (ms: number, style = "F"): Part => ({ k: "ts", ms, style });

const WELL_FORMED = HOSTILE.filter((text) => text.isWellFormed());
const scenarios: Scenario[] = [];

// Fixed scenarios, among them the ones outbound.test.ts uses.
scenarios.push(
  {
    lines: [line([user("xxxxx"), mention(ID), mention(ID)], [ID])],
    maxLength: 30,
  },
  { lines: [line([user("a".repeat(12)), lit(" # title")])], maxLength: 12 },
  {
    lines: [
      line([
        user("x".repeat(5)),
        stamp(1_793_745_000_000),
        stamp(1_793_745_000_000),
      ]),
    ],
    maxLength: 24,
  },
  { lines: [line([mention(ID)], [])] },
  { lines: [line([lit("nobody")], [ID])] },
  {
    lines: [
      line([user("Due"), ...IDS.flatMap((id) => [lit(" "), mention(id)])], IDS),
    ],
  },
  {
    lines: [
      line([user("Due"), ...IDS.flatMap((id) => [lit(" "), mention(id)])], IDS),
    ],
    maxMentions: 1,
  },
  {
    lines: [
      line([user("Due"), ...IDS.flatMap((id) => [lit(" "), mention(id)])], IDS),
    ],
    maxMentions: 2,
    maxLength: 40,
  },
  {
    lines: [
      line(
        [user("Due"), ...IDS.flatMap((id) => [lit(" "), mention(id)])],
        [ID, THIRD],
      ),
    ],
    maxMentions: 1,
    maxLength: 50,
  },
  {
    lines: [line([user("x"), mention(ID), lit(" "), mention(ID)], [ID])],
    maxLength: 25,
  },
  { lines: [line([user(FAMILY)])], maxLength: 5 },
  { lines: [line([user(FAMILY)])], maxLength: 8 },
  { lines: [line([user(FAMILY.repeat(4))])], maxLength: 20 },
  { lines: [line([user("a b c d e f g h i j k l m n o p")])], maxLength: 10 },
  { lines: [line([user("aaaaaaaa bbb ccccccccc dd")])], maxLength: 12 },
  { lines: [line([user("aaaaaaaa"), lit(" "), user("bbb")])], maxLength: 9 },
  { lines: [line([lit("word ".repeat(30))])], maxLength: 40 },
  {
    lines: [
      line([lit("1. first item that is long enough to be split into pieces")]),
    ],
    maxLength: 20,
  },
  { lines: [line([lit("aaaa bbbb 1. cccc dddd 2. eeee")])], maxLength: 10 },
  {
    lines: [line([lit("aaaa bbbb # cccc dddd ## eeee ### ffff #### gggg")])],
    maxLength: 11,
  },
  {
    lines: [
      line([
        lit(
          "aaaa bbbb - cccc dddd + eeee * ffff > gggg >> hhhh >>> iiii -# jjjj",
        ),
      ]),
    ],
    maxLength: 11,
  },
  {
    lines: [line([lit("aaaa bbbb -#x cccc -x dddd #x eeee 1.x ffff 12 gggg")])],
    maxLength: 11,
  },
  {
    lines: [
      line([
        lit(
          "see https://example.com/a/very/long/path/that/never/ends?x=1 for details and more",
        ),
      ]),
    ],
    maxLength: 30,
  },
  {
    lines: [
      line([
        lit(
          "see https://example.com/a/very/long/path/that/never/ends?x=1 for details",
        ),
      ]),
    ],
    maxLength: 20,
  },
  {
    lines: [
      line([lit("https://a.b "), lit("https://c.d/"), user("tail text here")]),
    ],
    maxLength: 16,
  },
  {
    lines: [line([user("a@b"), lit(" \\@ \\\\ \\"), user("c#d")])],
    maxLength: 8,
  },
  { lines: [line([lit("x\\")])], maxLength: 8 },
  { lines: [line([lit("\\\\\\\\\\\\\\\\\\\\")])], maxLength: 5 },
  {
    lines: [
      line(
        [
          lit(
            "a <@123456789012345678> b <#123456789012345678> c <@&123456789012345678> d",
          ),
        ],
        ["123456789012345678"],
      ),
    ],
    maxLength: 30,
  },
  {
    lines: [
      line(
        [lit("<@123456789012345678> <@123456789012345678>")],
        ["123456789012345678"],
      ),
    ],
    maxLength: 20,
  },
  {
    lines: [line([lit("<t:-5:R> <t:12:t> <t:1:x> <t:> <t:-:R>")])],
    maxLength: 10,
  },
  { lines: [line([lit("<@12a> <@> <@12 > <@12>")], ["12"])], maxLength: 8 },
  { lines: [line([user("x".repeat(40))])], maxLength: 12 },
  {
    lines: [
      line([user("x".repeat(30))]),
      line([user("y".repeat(30))]),
      line([user("z".repeat(30))]),
    ],
    maxLength: 64,
  },
  {
    lines: [
      line([lit("")]),
      line([lit("a")]),
      line([lit("")]),
      line([lit("b")]),
    ],
    maxLength: 10,
  },
  {
    lines: [
      line([lit("  a  ")]),
      line([lit("\n\nb\n")]),
      line([lit("\u00A0c\u00A0")]),
    ],
    maxLength: 10,
  },
  {
    lines: [line([lit("a")]), line([lit("b")]), line([lit("c")])],
    maxLength: 3,
  },
  {
    lines: [line([lit("a")]), line([lit("b")]), line([lit("c")])],
    maxLength: 2,
  },
  {
    lines: [line([lit("a")]), line([lit("b")]), line([lit("c")])],
    maxLength: 1,
  },
  { lines: [line([lit("aa bb cc")])], maxLength: 1 },
  { lines: [line([lit("aa")])], maxLength: 1 },
  { lines: [line([lit("a")])], maxLength: 1 },
  { lines: [line([lit("abc def ghi")])], maxLength: 4 },
  {
    lines: [
      line([mention(ID)], [ID]),
      line([mention(OTHER)], [OTHER]),
      line([mention(THIRD)], [THIRD]),
    ],
    maxMentions: 2,
  },
  {
    lines: [
      line([mention(ID)], [ID]),
      line([mention(OTHER)], [OTHER]),
      line([mention(THIRD)], [THIRD]),
    ],
    maxMentions: 1,
    maxLength: 100,
  },
  {
    lines: [
      line([mention(ID), mention(OTHER)], [ID, OTHER]),
      line([mention(OTHER), mention(ID)], [ID, OTHER]),
    ],
    maxMentions: 2,
  },
  {
    lines: [
      line([mention(OTHER), mention(ID)], [ID, OTHER]),
      line([mention(ID), mention(THIRD)], [ID, THIRD]),
    ],
    maxMentions: 3,
  },
  {
    lines: [
      line(
        [mention(ID), lit(" "), mention(OTHER), lit(" "), mention(THIRD)],
        [ID, OTHER, THIRD],
      ),
    ],
    maxMentions: 2,
    maxLength: 60,
  },
  {
    lines: [
      line([
        user("\u00E9\u0301".repeat(30)),
        lit(" "),
        user("\uD55C".repeat(10)),
      ]),
    ],
    maxLength: 16,
  },
  { lines: [line([user("\u{1F600}".repeat(30))])], maxLength: 21 },
  { lines: [line([user("\u{1F1FA}\u{1F1F8}".repeat(10))])], maxLength: 9 },
  // Chunk parts travel as plain JSON strings, which cannot hold a lone surrogate.
  {
    lines: WELL_FORMED.slice(0, 12).map((text) =>
      line([user(text.slice(0, 40))]),
    ),
    maxLength: 30,
  },
  { lines: [] },
  { lines: [line([lit("hi")])] },
  { lines: [line([lit("x", 2000)])] },
  { lines: [line([lit("x", 2001)])] },
  { lines: [line([lit("x", 1999), lit(" y")])] },
  { lines: [line([lit("x ", 1500)])] },
);

// Random scenarios.
const LITS = [
  " ",
  " ",
  " ",
  "  ",
  "\n",
  "# ",
  "- ",
  "> ",
  "1. ",
  "-# ",
  "+ ",
  "* ",
  "word",
  "a",
  "bc",
  "def",
  "https://x.y/z",
  "https://example.com/very/long/link/path",
  "\\",
  "\\\\",
  "\\@",
  ".",
  "…",
  "\u00A0",
  "<@123456789012345678>",
  "<t:1:R>",
  "<#9>",
  "**",
  "~",
  "#",
  ">",
];
const USERS = [
  "a",
  "bb ccc",
  "Hello world",
  "x".repeat(12),
  "\u00E9\u0301",
  "\uD55C\uAD6D\uC5B4",
  "\u{1F600}\u{1F468}\u200D\u{1F469}",
  "@here",
  "a.b 1.5",
  "[x](y)",
  FAMILY,
  "\u0915\u094D\u0937 \u0924\u094D\u0930",
  "a".repeat(3),
  "foo-bar baz",
];

function randomPart(): Part {
  const roll = random();
  if (roll < 0.4) return lit(pick(LITS));
  if (roll < 0.65) return user(pick(USERS));
  if (roll < 0.85) return mention(pick(IDS));
  if (roll < 0.9) return stamp(between(0, 2_000_000_000) * 1000);
  if (roll < 0.95) return { k: "role", id: pick(IDS) };
  return { k: "channel", id: pick(IDS) };
}

for (let i = 0; i < 24; i++) {
  const lines: Line[] = [];
  for (let l = between(1, 4); l > 0; l--) {
    const parts: Part[] = [];
    for (let p = between(1, 14); p > 0; p--) parts.push(randomPart());
    const users = IDS.filter(() => random() < 0.7);
    lines.push(line(parts, users));
  }
  scenarios.push({
    lines,
    maxLength: pick([6, 9, 12, 16, 24, 40, 80, 2000]),
    ...(random() < 0.5 ? { maxMentions: pick([1, 2, 3]) } : {}),
  });
}

let skipped = 0;
const chunkCases = scenarios.flatMap((scenario) => {
  const limits = {
    ...(scenario.maxLength === undefined
      ? {}
      : { maxLength: scenario.maxLength }),
    ...(scenario.maxMentions === undefined
      ? {}
      : { maxMentions: scenario.maxMentions }),
  };
  let lines;
  try {
    lines = scenario.lines.map((l) => ({
      text: build(l.parts),
      mentionUserIds: l.users,
    }));
  } catch {
    skipped++;
    return [];
  }
  return [
    {
      lines: scenario.lines,
      ...limits,
      ...attempt(() =>
        chunkMessages(lines, limits).map((chunk) => {
          const content = safeTextValue(chunk.content);
          return {
            ...(content.length > LONG_OUTPUT
              ? { cSha: sha256(content), cLen: content.length }
              : { c: content }),
            u: [...chunk.mentionUserIds],
          };
        }),
      ),
    },
  ];
});

const meta = {
  generator: "testdata/gen-golden.ts",
  bun: Bun.version,
  unicode: process.versions.unicode,
  icu: process.versions.icu,
  counts: {
    escape: escapeCases.length,
    truncate: truncateCases.length,
    label: labelCases.length,
    invite: inviteCases.length,
    stamp: stampCases.length,
    mention: mentionCases.length,
    chunk: chunkCases.length,
    chunkSkipped: skipped,
  },
};

const rows = (cases: unknown[]) =>
  `[\n${cases.map((row) => `    ${JSON.stringify(row)}`).join(",\n")}\n  ]`;

const text = `{
  "meta": ${JSON.stringify(meta)},
  "escape": ${rows(escapeCases)},
  "truncate": ${rows(truncateCases)},
  "label": ${rows(labelCases)},
  "invite": ${rows(inviteCases)},
  "stamp": ${rows(stampCases)},
  "mention": ${rows(mentionCases)},
  "chunk": ${rows(chunkCases)}
}
`;

await Bun.write(`${import.meta.dir}/golden.json`, text);
console.log(JSON.stringify(meta), `${(text.length / 1024).toFixed(0)} KiB`);
