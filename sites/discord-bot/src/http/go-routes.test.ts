/**
 * GO_ROUTES is what the endpoint forwards to Go, so it has to name every route this
 * service's own router has, and nothing Go does not answer. The first is read off
 * ROUTER, so a new command or button cannot be added here and left on the TypeScript
 * side by accident. The second is read off the file Go writes of its own router
 * (`go test ./internal/bot/handlers -run TestRoutesGolden -update` from
 * sites/backend), which a Go test keeps exactly what its router answers.
 */

import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";
import { ROUTER } from "../handlers/registry.ts";
import { GO_ROUTES } from "./go-routes.ts";

/**
 * Routes the TypeScript router answers on purpose, while they are moved back from Go (a
 * command's path, or a custom_id prefix). Take them out of GO_ROUTES and name them here
 * in the same change; the tests that want every route listed then accept them. "all" is
 * the full rollback, with both lists of GO_ROUTES empty.
 */
const HELD_BACK = [] as readonly string[] | "all";

const heldBack = (key: string): boolean =>
  HELD_BACK === "all" || HELD_BACK.includes(key);

interface Golden {
  readonly commands: readonly string[];
  readonly autocomplete: readonly string[];
  readonly components: readonly string[];
  readonly modals: readonly string[];
}

const GOLDEN = JSON.parse(
  readFileSync(
    new URL(
      "../../../backend/internal/bot/handlers/testdata/routes.golden.json",
      import.meta.url,
    ),
    "utf8",
  ),
) as Golden;

function keysOf(surface: string): string[] {
  return ROUTER.routes
    .filter((route) => route.surface === surface)
    .map((route) => route.key);
}

const commands = keysOf("command");
const autocomplete = keysOf("autocomplete");
const components = keysOf("component");
const modals = keysOf("modal");

// A command and its picker share one path in GO_ROUTES, and a button and a modal one
// kind of prefix.
const listed = {
  commands: GO_ROUTES.commands,
  customIds: GO_ROUTES.customIdPrefixes,
};

describe("GO_ROUTES", () => {
  it.each<[string, readonly string[], readonly string[]]>([
    ["command", commands, listed.commands],
    ["autocomplete path", autocomplete, listed.commands],
    ["button or select prefix", components, listed.customIds],
    ["modal prefix", modals, listed.customIds],
  ])("lists every %s of the TypeScript router", (_kind, routes, inGoRoutes) => {
    expect(
      routes.filter((key) => !inGoRoutes.includes(key) && !heldBack(key)),
    ).toEqual([]);
  });

  it("lists nothing it holds back", () => {
    expect([...listed.commands, ...listed.customIds].filter(heldBack)).toEqual(
      [],
    );
  });

  it("names only what Go's router answers", () => {
    expect(
      listed.commands.filter((path) => !GOLDEN.commands.includes(path)),
    ).toEqual([]);
    expect(
      listed.customIds.filter(
        (prefix) =>
          !GOLDEN.components.includes(prefix) &&
          !GOLDEN.modals.includes(prefix),
      ),
    ).toEqual([]);
  });

  // Go answering a prefix as a modal does not answer the button of the same name, and
  // a command without its picker would leave the member typing into nothing.
  it.each<[string, readonly string[], readonly string[]]>([
    ["command", commands, GOLDEN.commands],
    ["autocomplete path", autocomplete, GOLDEN.autocomplete],
    ["button or select prefix", components, GOLDEN.components],
    ["modal prefix", modals, GOLDEN.modals],
  ])(
    "has Go answer every %s of the TypeScript router, on the same surface",
    (_kind, routes, answeredByGo) => {
      expect(
        routes.filter(
          (key) =>
            [...listed.commands, ...listed.customIds].includes(key) &&
            !answeredByGo.includes(key),
        ),
      ).toEqual([]);
    },
  );
});
