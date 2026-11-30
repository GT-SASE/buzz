import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";

import { AUDIT_ACTIONS, POINTS_SOURCES } from "../../packages/db/src/schema";

const read = (path: string) =>
  readFileSync(new URL(`../../${path}`, import.meta.url), "utf8");

/** Every `in: [...]` list the proto gives the string field `name`, in file order. */
function listsOf(proto: string, name: string): string[][] {
  const pattern = new RegExp(
    `optional string ${name} = \\d+ \\[\\(buf\\.validate\\.field\\)\\.string = \\{\\s*in: \\[([^\\]]*)\\]`,
    "g",
  );
  return [...proto.matchAll(pattern)].map((match) =>
    [...match[1]!.matchAll(/"([^"]+)"/g)].map((quoted) => quoted[1]!),
  );
}

const audit = read("packages/contract/proto/buzz/v1/audit.proto");
const chapter = read("packages/contract/proto/buzz/v1/chapter.proto");

/**
 * The audit page's filters and the dashboard's period are string lists in
 * `packages/db/src/schema.ts` and `packages/api/src/periods.ts`, and lists in
 * protovalidate rules in the contract. They are strings and not enums because
 * the facade maps an enum to its name without the prefix, which is not what
 * `member.set_role`, `check_in` or `30d` are. Until the TypeScript backend is
 * gone a feature may add a name to the TypeScript list, and the Go service
 * would refuse it, so a name added to one side and not the other fails here,
 * in that PR.
 */
describe("the lists in the contract", () => {
  it("audit.log's action filter is AUDIT_ACTIONS", () => {
    expect(listsOf(audit, "action")).toEqual([[...AUDIT_ACTIONS]]);
  });

  it("audit.ledger's source filter is POINTS_SOURCES", () => {
    expect(listsOf(audit, "source")).toEqual([[...POINTS_SOURCES]]);
  });

  it("the period of chapter.attendance and chapter.turnout is Period", () => {
    const union = /export type Period = ([^;]+);/.exec(
      read("packages/api/src/periods.ts"),
    )![1]!;
    const names = [...union.matchAll(/"([^"]+)"/g)].map((quoted) => quoted[1]!);
    expect(names).toEqual(["30d", "90d", "semester", "all"]);
    expect(listsOf(chapter, "period")).toEqual([names, names]);
  });
});
