// Writes commands.golden.json: the slash commands the TypeScript bot registers with
// Discord, as `bun run commands:register` sends them. discord_test.go requires every
// command the Go router registers to match its entry here byte for byte, and
// sites/discord-bot/scripts/commands-golden.test.ts requires this file to be what the
// TypeScript registry gives, so it cannot drift from the bot.
//
// Run from sites/backend with `bun cmd/buzzctl/testdata/gen-golden.ts`. It needs only
// bun, and the bot's source at sites/discord-bot. Once the TypeScript is gone,
// commands.golden.json stays the spec.

import { writeFileSync } from "node:fs";
import { COMMANDS } from "../../../../discord-bot/src/handlers/registry.ts";

writeFileSync(
  new URL("commands.golden.json", import.meta.url),
  `${JSON.stringify(COMMANDS, null, 2)}\n`,
);
