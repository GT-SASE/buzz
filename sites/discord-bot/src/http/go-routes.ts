/**
 * What the Go service answers (docs/go-backend.md, "The bot's endpoint"). After the
 * endpoint has checked an interaction, one whose command path or custom_id prefix is
 * listed here is forwarded to Go, and everything else is answered by this service as
 * before. Every command and every custom_id prefix of the TypeScript router is listed,
 * so Go answers every interaction; the TypeScript router stays in the tree as the
 * rollback.
 *
 * A command path is the router's key: `name`, or `name sub` for a subcommand, and an
 * autocomplete request for it goes with it. A custom_id prefix is what comes before
 * the first `:` of a button, select or modal.
 *
 * Moving a command back is removing its path, and its panel's prefixes, in one change,
 * and naming them in HELD_BACK in go-routes.test.ts, which otherwise fails for a route
 * the TypeScript router has and this list lacks. Moving one over again is the reverse.
 * Go must answer every prefix a command's reply can carry before the command is listed,
 * or a click on one would find no route: the same test reads Go's own list of routes
 * (sites/backend/internal/bot/handlers/testdata/routes.golden.json) and fails for an
 * entry here that Go does not answer. A fixed list and not a setting, so a move is a
 * reviewed change that deploys with its tests.
 */
export interface GoRoutes {
  readonly commands: readonly string[];
  readonly customIdPrefixes: readonly string[];
}

export const GO_ROUTES: GoRoutes = {
  commands: [
    "config",
    "event assign",
    "event close",
    "event create",
    "event delete",
    "event link",
    "event list",
    "event pickup",
    "event status",
    "event unassign",
    "event undo",
    "mytasks",
    "ping",
    "setup",
    "task assign",
    "task delete",
    "task done",
    "task edit",
    "task reopen",
  ],
  customIdPrefixes: [
    "config.add",
    "config.reminders-off",
    "config.reminders-on",
    "config.remove",
    "config.remove-yes",
    "config.view",
    "event.budget-ok",
    "event.delete.confirm",
    "event.engage-done",
    "event.picture-done",
    "event.sheet-done",
    "event.slides-done",
    "event.slides-off",
    "setup.confirm",
    "task.delete-yes",
    "task.done",
  ],
};
