/**
 * What the Go service answers while the bot moves there (docs/go-backend.md, "The
 * bot's endpoint"). After the endpoint has checked an interaction, one whose command
 * path or custom_id prefix is listed here is forwarded to Go, and everything else is
 * answered by this service as before. Empty, nothing is forwarded.
 *
 * A command path is the router's key: `name`, or `name sub` for a subcommand, and an
 * autocomplete request for it goes with it. A custom_id prefix is what comes before
 * the first `:` of a button, select or modal.
 *
 * Moving a command is adding its path, and its panel's prefixes, in one change; moving
 * it back is removing them. Go must answer every prefix a command's reply can carry
 * before the command is listed, or a click on one would find no route. A fixed list
 * and not a setting, so a move is a reviewed change that deploys with its tests.
 */
export interface GoRoutes {
  readonly commands: readonly string[];
  readonly customIdPrefixes: readonly string[];
}

export const GO_ROUTES: GoRoutes = {
  commands: [],
  customIdPrefixes: [],
};
