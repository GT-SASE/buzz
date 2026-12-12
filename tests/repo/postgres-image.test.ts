import { describe, expect, it } from "bun:test";
import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";

const root = path.resolve(import.meta.dirname, "../..");

// Every file that starts a Postgres: the workflows' service images and the
// script that starts the local one. Dependabot reads none of them, so a bump
// is by hand, and one file left behind would test a different server.
const workflows = ".github/workflows";
const files = [
  ...readdirSync(path.join(root, workflows))
    .filter((name) => /\.ya?ml$/.test(name))
    .sort()
    .map((name) => `${workflows}/${name}`),
  "scripts/start-database.sh",
];

// `postgres:<tag>` as an image, with or without the registry. A connection
// string is never one: its name follows `/` or `//`, and `://` has no tag.
const image =
  /(?<![\w/.@-])(?:docker\.io\/(?:library\/)?)?postgres:(\w[\w.-]*)(@sha256:[0-9a-f]{64})?/g;

type Ref = { file: string; line: number; tag: string; digest?: string };

/** Every image reference outside a comment, which may name the form it shows. */
function refs(): Ref[] {
  return files.flatMap((file) =>
    readFileSync(path.join(root, file), "utf8")
      .split("\n")
      .flatMap((text, index) =>
        text.trimStart().startsWith("#")
          ? []
          : [...text.matchAll(image)].map((m) => ({
              file,
              line: index + 1,
              tag: m[1] ?? "",
              digest: m[2],
            })),
      ),
  );
}

describe("the Postgres image", () => {
  it("is pinned by digest wherever it is named", () => {
    const loose = refs()
      .filter((ref) => !ref.digest)
      .map((ref) => `${ref.file}:${ref.line} postgres:${ref.tag}`);
    expect(loose).toEqual([]);
  });

  it("is one version and digest in every workflow and the local script", () => {
    const byImage: Record<string, string[]> = {};
    for (const ref of refs()) {
      (byImage[`postgres:${ref.tag}${ref.digest ?? ""}`] ??= []).push(
        `${ref.file}:${ref.line}`,
      );
    }
    expect(Object.keys(byImage).length, JSON.stringify(byImage, null, 2)).toBe(
      1,
    );
  });

  it("is named in the CI workflow, the bot's database workflow and the local script", () => {
    const named = new Set(refs().map((ref) => ref.file));
    for (const file of [
      `${workflows}/ci.yml`,
      `${workflows}/discord-bot-db.yml`,
      "scripts/start-database.sh",
    ]) {
      expect(named.has(file), `${file} names no Postgres image`).toBe(true);
    }
  });
});
