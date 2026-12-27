import { afterAll, describe, expect, it } from "bun:test";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { gzipSync } from "node:zlib";
import {
  measureHtml,
  measureManifest,
  paintsWithoutScript,
} from "../../scripts/bundle-budget.mjs";

// A miniature .next folder: one prerendered page and one portal page that
// render the same way the real ones do, with chunks of distinct content.
const dir = mkdtempSync(path.join(tmpdir(), "bundle-budget-"));
afterAll(() => rmSync(dir, { recursive: true, force: true }));

const chunk = (name: string) =>
  `${name}:${Array.from({ length: 300 }, (_, i) => i * name.length).join(",")}`;
const gz = (name: string) => gzipSync(chunk(name)).length;
const write = (file: string, content: string) => {
  mkdirSync(path.dirname(path.join(dir, file)), { recursive: true });
  writeFileSync(path.join(dir, file), content);
};

for (const name of [
  "main",
  "polyfill",
  "layout",
  "shared",
  "page",
  "other-page",
]) {
  write(`static/chunks/${name}.js`, chunk(name));
}
write("static/chunks/site.css", chunk("site"));
write(
  "build-manifest.json",
  JSON.stringify({
    polyfillFiles: ["static/chunks/polyfill.js"],
    rootMainFiles: ["static/chunks/main.js"],
  }),
);
write(
  "server/app/index.html",
  [
    `<link rel="stylesheet" href="/_next/static/chunks/site.css"/>`,
    `<script src="/_next/static/chunks/main.js" async=""></script>`,
    `<script src="/_next/static/chunks/polyfill.js" noModule=""></script>`,
    `<script>self.__next_f.push([1,"/_next/static/chunks/page.js /_next/static/chunks/main.js"])</script>`,
  ].join(""),
);
write(
  "server/app/portal/(member)/admin/page_client-reference-manifest.js",
  `(globalThis.__RSC_MANIFEST ??= {})["/portal/(member)/admin/page"] = ${JSON.stringify(
    {
      entryJSFiles: {
        "[project]/app/layout": [
          "static/chunks/layout.js",
          "static/chunks/shared.js",
        ],
        "[project]/app/portal/(member)/admin/page": [
          "static/chunks/shared.js",
          "static/chunks/page.js",
        ],
      },
      entryCSSFiles: {
        "[project]/app/layout": [
          { path: "static/chunks/site.css", inlined: false },
        ],
        "[project]/app/portal/(member)/admin/page": [
          { path: "static/chunks/site.css", inlined: false },
        ],
      },
    },
  )};`,
);

const next = pathToFileURL(`${dir}/`);

describe("bundle budget measure", () => {
  it("counts what a prerendered page's HTML names, once, without the nomodule polyfill", () => {
    expect(measureHtml(next, "index.html")).toEqual({
      bytes: gz("site") + gz("main") + gz("page"),
      files: 3,
    });
  });

  it("counts the root runtime, layouts and page of a page that has no HTML, each file once", () => {
    expect(measureManifest(next, "/portal/(member)/admin/page")).toEqual({
      bytes: gz("main") + gz("layout") + gz("shared") + gz("page") + gz("site"),
      files: 5,
    });
  });
});

describe("paintsWithoutScript", () => {
  it("fails a page whose heading waits in a hidden boundary", () => {
    write("server/app/shown.html", `<main><h1>About</h1></main>`);
    write(
      "server/app/hidden.html",
      `<main>Loading</main><div hidden id="S:0"><h1>About</h1></div>`,
    );
    const root = pathToFileURL(`${dir}/`);
    expect(paintsWithoutScript(root, "shown.html")).toBe(true);
    expect(paintsWithoutScript(root, "hidden.html")).toBe(false);
  });
});
