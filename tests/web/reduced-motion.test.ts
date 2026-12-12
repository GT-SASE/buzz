import { describe, expect, it } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";

const css = readFileSync(
  join(import.meta.dir, "../../sites/web/src/styles/globals.css"),
  "utf8",
).replace(/\/\*[\s\S]*?\*\//g, "");

/** The body of every top-level `@media (prefers-reduced-motion: reduce)`. */
function topLevelReduceBlocks(source: string) {
  const header = "@media (prefers-reduced-motion: reduce) {";
  const bodies: string[] = [];
  let depth = 0;
  for (let i = 0; i < source.length; i++) {
    if (depth === 0 && source.startsWith(header, i)) {
      let end = i + header.length;
      for (let open = 1; open > 0; end++) {
        if (source[end] === "{") open++;
        if (source[end] === "}") open--;
      }
      bodies.push(source.slice(i + header.length, end - 1));
      i = end - 1;
      continue;
    }
    if (source[i] === "{") depth++;
    if (source[i] === "}") depth--;
  }
  return bodies;
}

/** Selector lists and their declarations, for a body with no nested blocks. */
function rules(body: string) {
  return [...body.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((match) => ({
    selectors: match[1]!.split(",").map((selector) => selector.trim()),
    declarations: match[2]!
      .split(";")
      .map((line) => line.trim().replace(/\s+/g, " ")),
  }));
}

const reduce = topLevelReduceBlocks(css).flatMap(rules);

/**
 * A visitor who asks the OS for reduced motion gets no slide or fade anywhere
 * on the site. The blanket rule at the end of globals.css does it with
 * `*, *::before, *::after`, which reaches no other pseudo-element, so the two
 * the site animates are named there. Measured in Chrome 159 before the rules
 * existed: the menu sheet's `::backdrop` still faded for 300 ms and a FAQ
 * row's `::details-content` still slid open for 200 ms.
 */
describe("reduced motion", () => {
  it("shortens every animation and transition on elements and their ::before and ::after", () => {
    const blanket = reduce.find((rule) => rule.selectors.includes("*"));
    expect(blanket?.selectors).toEqual(["*", "*::before", "*::after"]);
    expect(blanket?.declarations).toContain(
      "animation-duration: 0.01ms !important",
    );
    expect(blanket?.declarations).toContain(
      "transition-duration: 0.01ms !important",
    );
    expect(blanket?.declarations).toContain("scroll-behavior: auto !important");
  });

  it("ends the menu sheet's backdrop fade at once", () => {
    const rule = reduce.find((candidate) =>
      candidate.selectors.includes("::backdrop"),
    );
    // Alone in its rule: a browser that lacks one pseudo-element drops the
    // whole selector list it sits in.
    expect(rule?.selectors).toEqual(["::backdrop"]);
    expect(rule?.declarations).toContain(
      "transition-duration: 0.01ms !important",
    );
    expect(rule?.declarations).toContain(
      "animation-duration: 0.01ms !important",
    );
  });

  it("opens and shuts a <details> panel at once", () => {
    const rule = reduce.find((candidate) =>
      candidate.selectors.includes("::details-content"),
    );
    expect(rule?.selectors).toEqual(["::details-content"]);
    expect(rule?.declarations).toContain(
      "transition-duration: 0.01ms !important",
    );
  });

  it("leaves smooth scrolling to visitors who have no preference", () => {
    // Smooth scrolling is declared in a no-preference query, so a reduce
    // visitor jumps to an anchor instead of gliding.
    expect(css).toMatch(
      /@media \(prefers-reduced-motion: no-preference\) \{\s*html \{\s*scroll-behavior: smooth;/,
    );
  });
});
