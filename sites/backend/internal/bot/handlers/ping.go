package handlers

import (
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// pingHandler checks that the endpoint answers. It needs no setup and no database.
//
// ports: sites/discord-bot/src/handlers/ping.ts.
func pingHandler() Handler {
	return Handler{
		Commands: []CommandDefinition{{Name: "ping", Description: "Check that the bot is responding"}},
		Routes: []*Route{CommandRoute(CommandInput{
			Path: "ping",
			Gate: NoRow(lib.ActionPing),
			Reply: func(*RouteContext) (discord.Body[discord.DirectResponse], error) {
				return discord.NewEphemeralReply(discord.MessageInput{Content: lit("Pong!")})
			},
		})},
	}
}
