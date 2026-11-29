package schema

import _ "embed"

// Bot is db/schema/bot.sql: the discord_bot schema with its grants and row
// policies, as the bot's Drizzle migrations leave it. It does not create the
// bot_app role, which the grants name: the migrations make that, and so does
// testdb.
//
//go:embed bot.sql
var Bot string
