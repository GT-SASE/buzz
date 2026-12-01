import { describe, expect, it } from "bun:test";

import {
  failureLines,
  guardTestDatabase,
  planChecks,
  runChecks,
} from "../../packages/mcp/src/checks";
import { find } from "../../packages/mcp/src/find";
import {
  ciStatus,
  formatCiRun,
  formatMain,
  latestVercelStatuses,
  versionMismatches,
} from "../../packages/mcp/src/project";

const prod = "postgresql://u:p@localhost:5432/prod";

describe("guardTestDatabase", () => {
  it("refuses when TEST_DATABASE_URL is missing", () => {
    expect(guardTestDatabase({}, undefined).ok).toBe(false);
  });

  it("refuses neon.tech", () => {
    const r = guardTestDatabase(
      { TEST_DATABASE_URL: "postgresql://u:p@localhost/x?host=a.neon.tech" },
      undefined,
    );
    expect(r.ok).toBe(false);
  });

  it("refuses a non-local host", () => {
    const r = guardTestDatabase(
      { TEST_DATABASE_URL: "postgresql://u:p@db.example.com:5432/x" },
      undefined,
    );
    expect(r.ok).toBe(false);
  });

  it("refuses a fragment, which parsers read differently", () => {
    for (const url of [
      "postgresql://u@db.example.com#@localhost/x",
      "postgresql://u@localhost:5544/x#sslmode=disable",
    ]) {
      const r = guardTestDatabase({ TEST_DATABASE_URL: url }, undefined);
      expect(r).toEqual({
        ok: false,
        reason: "TEST_DATABASE_URL has a # in it.",
      });
    }
  });

  it("judges the string as the child reads it: no whitespace, no trimming", () => {
    for (const url of [
      " postgresql://u@localhost:5544/x",
      "postgresql://u@localhost:5544/x\n",
      "postgresql://u@localhost:5544/x host=db.example.com",
      " ",
    ]) {
      const r = guardTestDatabase({ TEST_DATABASE_URL: url }, undefined);
      expect(r).toEqual({
        ok: false,
        reason: "TEST_DATABASE_URL has whitespace in it.",
      });
    }
  });

  it("reads the scheme case-sensitively, as pgconn does", () => {
    for (const url of [
      "POSTGRES://u@localhost:5544/x",
      "Postgresql://u@localhost:5544/x",
    ]) {
      const r = guardTestDatabase({ TEST_DATABASE_URL: url }, undefined);
      expect(r).toEqual({
        ok: false,
        reason: "TEST_DATABASE_URL is not a postgres:// URL.",
      });
    }
  });

  it("refuses an empty host and a list of hosts", () => {
    expect(
      guardTestDatabase({ TEST_DATABASE_URL: "postgresql:///x" }, undefined),
    ).toEqual({
      ok: false,
      reason: "TEST_DATABASE_URL names no host, or an empty one.",
    });
    for (const url of [
      "postgresql://localhost,db.example.com/x",
      "postgresql://db.example.com,localhost/x",
      "postgresql://localhost:5544,db.example.com:5432/x",
    ]) {
      const r = guardTestDatabase({ TEST_DATABASE_URL: url }, undefined);
      expect(r.ok).toBe(false);
    }
  });

  it("refuses neon.tech however it is escaped", () => {
    const r = guardTestDatabase(
      {
        TEST_DATABASE_URL:
          "postgresql://u@localhost/x?application_name=%6Eeon.tech",
      },
      undefined,
    );
    expect(r).toEqual({
      ok: false,
      reason: "TEST_DATABASE_URL points at neon.tech.",
    });
  });

  it("refuses a query it cannot read strictly, and an @ in it", () => {
    for (const [query, reason] of [
      ["a=1;host=db.example.com", "has a query that cannot be read."],
      ["a=%zz", "has a query that cannot be read."],
      ["a=u@db.example.com", "has an @ in its query."],
    ] as const) {
      const r = guardTestDatabase(
        { TEST_DATABASE_URL: `postgresql://u@localhost:5544/x?${query}` },
        undefined,
      );
      expect(r).toEqual({ ok: false, reason: `TEST_DATABASE_URL ${reason}` });
    }
  });

  it("refuses an override whatever its case or escaping", () => {
    for (const name of ["HOST", "Host", "%68ost", "d%62name"]) {
      const r = guardTestDatabase(
        { TEST_DATABASE_URL: `postgresql://u@localhost:5544/x?${name}=y` },
        undefined,
      );
      expect(r.ok).toBe(false);
    }
  });

  it("refuses anything but a postgres URL", () => {
    for (const url of ["mysql://u@localhost/x", "http://localhost/x"]) {
      const r = guardTestDatabase({ TEST_DATABASE_URL: url }, undefined);
      expect(r).toEqual({
        ok: false,
        reason: "TEST_DATABASE_URL is not a postgres:// URL.",
      });
    }
    for (const scheme of ["postgres", "postgresql"]) {
      const r = guardTestDatabase(
        { TEST_DATABASE_URL: `${scheme}://u@localhost:5544/x` },
        undefined,
      );
      expect(r.ok).toBe(true);
    }
  });

  it("refuses a query that overrides the host or the database", () => {
    // pgx and libpq read these over the URL, so a local-looking URL can dial anywhere.
    for (const param of [
      "host=db.example.com",
      "hostaddr=10.0.0.5",
      "dbname=buzz",
      "database=buzz",
      "service=prod",
    ]) {
      const r = guardTestDatabase(
        { TEST_DATABASE_URL: `postgresql://u@localhost:5544/x?${param}` },
        undefined,
      );
      expect(r.ok).toBe(false);
    }
    expect(
      guardTestDatabase(
        {
          TEST_DATABASE_URL: "postgresql://u@localhost:5544/x?sslmode=disable",
        },
        undefined,
      ).ok,
    ).toBe(true);
  });

  it("refuses the URL from the repo .env", () => {
    const r = guardTestDatabase({ TEST_DATABASE_URL: prod }, prod);
    expect(r).toEqual({
      ok: false,
      reason: "TEST_DATABASE_URL equals DATABASE_URL in the repo .env.",
    });
  });

  it("accepts a local scratch database", () => {
    for (const host of ["localhost", "127.0.0.1", "[::1]"]) {
      const r = guardTestDatabase(
        { TEST_DATABASE_URL: `postgresql://u:p@${host}:5544/scratch` },
        prod,
      );
      expect(r.ok).toBe(true);
    }
  });
});

describe("latestVercelStatuses", () => {
  it("keeps only the newest status per context", () => {
    const rows = [
      { context: "Vercel", state: "success", description: "done" },
      { context: "ci/other", state: "success", description: "" },
      { context: "Vercel", state: "pending", description: "deploying" },
    ];
    expect(latestVercelStatuses(rows)).toEqual([rows[0]!]);
  });
});

describe("bot check tasks", () => {
  it("maps bot tasks to the bot's turbo tasks", () => {
    expect(planChecks(["bot:test", "bot:test:db"], true)).toEqual([
      ["x", "turbo", "run", "test", "test:db", "--force"],
    ]);
  });

  it("runs the concurrency suite as its own command, never via turbo", () => {
    expect(planChecks(["bot:test:db:concurrency"])).toEqual([
      ["run", "--cwd", "sites/discord-bot", "test:db:concurrency"],
    ]);
  });

  it("refuses bot tasks without a scratch TEST_DATABASE_URL", async () => {
    const saved = process.env.TEST_DATABASE_URL;
    delete process.env.TEST_DATABASE_URL;
    try {
      for (const t of [
        "bot:test",
        "bot:test:db",
        "bot:test:db:concurrency",
      ] as const) {
        const r = await runChecks([t]);
        expect(r.ok).toBe(false);
        expect(r.output).toStartWith("Refused: TEST_DATABASE_URL is not set");
      }
    } finally {
      if (saved !== undefined) process.env.TEST_DATABASE_URL = saved;
    }
  });

  it("guards CONCURRENCY_DATABASE_URL like TEST_DATABASE_URL", async () => {
    const saved = { ...process.env };
    process.env.TEST_DATABASE_URL = "postgresql://u:p@localhost:5544/x";
    process.env.CONCURRENCY_DATABASE_URL = "postgresql://u:p@x.neon.tech/x";
    try {
      const r = await runChecks(["bot:test:db:concurrency"]);
      expect(r).toEqual({
        ok: false,
        output: "Refused: CONCURRENCY_DATABASE_URL points at neon.tech.",
      });
    } finally {
      process.env = saved;
    }
  });
});

describe("ciStatus", () => {
  const run = {
    conclusion: "failure",
    status: "completed",
    headSha: "a".repeat(40),
    url: "https://github.com/GT-SASE/buzz/actions/runs/1",
  };

  it("reports a red run as not green", () => {
    expect(formatCiRun([run])).toContain("CI: failure");
    expect(formatCiRun([run])).toContain("NOT GREEN");
    expect(formatCiRun([{ ...run, conclusion: "success" }])).not.toContain(
      "NOT GREEN",
    );
  });

  it("flags a run for an older commit than main", () => {
    expect(formatCiRun([run], "b".repeat(40))).toContain("not main's bbbbbbb");
  });

  it("uses status while a run is in progress and handles none", () => {
    expect(
      formatCiRun([{ ...run, conclusion: null, status: "in_progress" }]),
    ).toContain("in_progress");
    expect(formatCiRun([])).toContain("no runs found");
  });

  it("degrades when gh is missing", async () => {
    const out = await ciStatus(() =>
      Promise.reject(new Error("spawn gh ENOENT\nmore")),
    );
    expect(out).toBe("CI: unavailable (spawn gh ENOENT)");
  });

  it("parses gh's JSON", async () => {
    const out = await ciStatus(() => Promise.resolve(JSON.stringify([run])));
    expect(out).toContain("failure");
  });
});

describe("status line", () => {
  it("shows Vercel as ok, or the state and a cut description", () => {
    const sha = "a".repeat(40);
    const ok = [{ context: "Vercel", state: "success", description: "x" }];
    expect(formatMain(sha, "subject", ok, "CI: success")).toBe(
      "main aaaaaaa subject; vercel ok; CI: success",
    );
    const bad = [
      { context: "Vercel", state: "failure", description: "d".repeat(200) },
    ];
    expect(formatMain(sha, "s", bad, "CI: success")).toContain(
      `failure (${"d".repeat(80)})`,
    );
    expect(formatMain(sha, "s", [], "CI: success")).toContain("vercel none");
  });

  it("shows a status with no description as its bare state", () => {
    const sha = "a".repeat(40);
    // GitHub sends null for a pending status that has no description yet.
    const pending = [
      { context: "Vercel", state: "pending", description: null },
    ];
    expect(formatMain(sha, "s", pending, "CI: success")).toBe(
      "main aaaaaaa s; vercel pending; CI: success",
    );
  });
});

describe("failureLines", () => {
  it("keeps failing test names and error lines, not the passing output", () => {
    const out = [
      "bun test v1.4",
      ...Array.from({ length: 50 }, (_, i) => `(pass) suite > case ${i}`),
      "(fail) page router > rejects a bad slug [1.2ms]",
      "error: expect(received).toBe(expected)",
      "\u001b[31mapps/x.ts(3,1): error TS2322: bad type\u001b[0m",
    ].join("\n");
    expect(failureLines(out)).toBe(
      [
        "(fail) page router > rejects a bad slug [1.2ms]",
        "error: expect(received).toBe(expected)",
        "apps/x.ts(3,1): error TS2322: bad type",
      ].join("\n"),
    );
  });

  it("is not filled by passing tests whose names mention an error", () => {
    const out = [
      ...Array.from(
        { length: 20 },
        (_, i) => `(pass) suite > fails on an error ${i}`,
      ),
      "(fail) suite > rejects a bad slug [1.2ms]",
    ].join("\n");
    expect(failureLines(out)).toBe("(fail) suite > rejects a bad slug [1.2ms]");
  });

  it("reads lint, format, go and turbo failure lines", () => {
    const out = [
      "//:test: (pass) handles an error 1",
      "@buzz/api:lint:   12:5  error  Unexpected any  no-explicit-any",
      "//:format:check: [warn] src/a.ts",
      "backend:test: --- FAIL: TestX (0.00s)",
      "//#test:  ERROR  command exited (1)",
      "Failed:    //#test",
    ];
    expect(failureLines(out.join("\n"))).toBe(out.slice(1).join("\n"));
  });

  it("puts a Node-style error before turbo's summary lines", () => {
    const out = [
      "//:test: Error: boom",
      "//:test:     at run (a.ts:1:1)",
      '//:test: error: script "test" exited with code 1',
      "//#test:  ERROR  command (C:\\repo) bun.exe run test exited (1)",
      " Tasks:    0 successful, 1 total",
      "Failed:    //#test",
      " ERROR  run failed: command  exited (1)",
    ];
    const lines = failureLines(out.join("\n")).split("\n");
    expect(lines[0]).toBe("//:test: Error: boom");
    expect(lines).toContain("Failed:    //#test");
    expect(
      failureLines("TypeError: x is not a function\nFailed:    //#test"),
    ).toBe("TypeError: x is not a function\nFailed:    //#test");
  });

  it("drops turbo's summary lines when real errors fill the cap", () => {
    const out = [
      ...Array.from({ length: 20 }, (_, i) => `error: case ${i}`),
      "Failed:    //#test",
    ].join("\n");
    const lines = failureLines(out).split("\n");
    expect(lines).toHaveLength(15);
    expect(lines.at(-1)).toBe("error: case 14");
  });

  it("falls back to a line that mentions an error, when none is a marker", () => {
    expect(failureLines("starting\nthe run hit an error\ndone")).toBe(
      "the run hit an error",
    );
    // With only turbo's summary and no other line, the last lines show.
    expect(failureLines("a\nFailed:    //#test")).toBe("a\nFailed:    //#test");
  });

  it("hides the user and password of a URL, even one the cut would split", () => {
    // Passwords of 3 characters stay under the gitleaks rule's 4-character floor.
    const out = [
      "error: connect failed postgres://postgres:pw1@127.0.0.1:5544/x",
      // The 160-character cut would land inside `u:pw2`.
      `error: ${"x".repeat(137)} postgres://u:pw2@h/db`,
    ].join("\n");
    const r = failureLines(out);
    expect(r.split("\n")[0]).toBe(
      "error: connect failed postgres://***@127.0.0.1:5544/x",
    );
    expect(r).not.toContain("pw");
  });

  it("falls back to the last lines and caps the line count and width", () => {
    const quiet = Array.from({ length: 30 }, (_, i) => `line ${i}`).join("\n");
    expect(failureLines(quiet).split("\n")).toHaveLength(10);
    const noisy = Array.from({ length: 80 }, () => `error: ${"x".repeat(300)}`);
    const lines = failureLines(noisy.join("\n")).split("\n");
    expect(lines).toHaveLength(15);
    expect(lines[0]).toHaveLength(160);
  });
});

describe("workspace versions and migrations", () => {
  it("finds no workspace off the site version and lists both migration sets", async () => {
    expect(versionMismatches()).toEqual([]);
    expect(await find("00001_baseline.sql", "migration")).toBe(
      "sites/backend/db/migrations/buzz/00001_baseline.sql",
    );
    expect(await find("bot/00001_baseline.sql", "migration")).toBe(
      "sites/backend/db/migrations/bot/00001_baseline.sql",
    );
  });
});
