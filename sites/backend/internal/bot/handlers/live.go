package handlers

import (
	"context"
	"errors"
	"log/slog"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord/client"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
	"github.com/GT-SASE/buzz/sites/backend/internal/db/bot"
)

// managedChannels is the check the client makes before a send. Only an active row
// counts, so a removed forum stops getting posts at once. A failed read says nothing
// about the forum, so it is an error: the client still refuses the send, and reports a
// failed check and not an unmanaged forum.
//
// ports: sites/discord-bot/src/handlers/dependencies.ts managedChannelCheck.
type managedChannels struct{ store *bot.Store }

func (m managedChannels) IsManaged(ctx context.Context, guildID, channelID string) (bool, error) {
	row, err := m.store.GetManagedChannel(ctx, guildID, channelID)
	if err != nil {
		// The error itself is not looked at, and is not passed on.
		return false, errors.New("managed channel check failed")
	}
	return row != nil && row.Status == bot.DiscordBotManagedChannelStatusActive, nil
}

// LiveDependencies are the real database and Discord client. The client is built from
// the environment on each use, and a store of nil, for a process with no
// DISCORD_BOT_DATABASE_URL, fails only the routes that read the database.
func LiveDependencies(store *bot.Store, log *slog.Logger) Dependencies {
	if store == nil {
		notSet := &lib.ConfigError{Setting: "DISCORD_BOT_DATABASE_URL", Reason: "must be set"}
		db := func() (*bot.Store, error) { return nil, notSet }
		// The client's managed channel check reads the same database.
		noClient := func() (client.Client, error) { return nil, notSet }
		return Dependencies{DB: db, FinishDB: db, Discord: noClient, Log: log}
	}
	short := store.WithDeadline(bot.InteractionDeadline)
	return Dependencies{
		DB:       func() (*bot.Store, error) { return short, nil },
		FinishDB: func() (*bot.Store, error) { return store, nil },
		Discord: func() (client.Client, error) {
			return client.New(client.Options{Check: managedChannels{store}})
		},
		Log: log,
	}
}
