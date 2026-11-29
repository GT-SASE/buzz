package lib

import (
	"os"
	"regexp"
	"strings"
)

// Access to required settings. Each one is read and checked when it is called,
// so importing this package never fails and a route only depends on the
// settings it uses. Errors name the setting and never include its value.

// ConfigError is returned when a required setting is missing or malformed. The
// message names the setting and never includes its value, because the value may
// be a secret and this message may reach the logs.
type ConfigError struct {
	Setting string
	Reason  string
}

func (e *ConfigError) Error() string {
	return "Invalid configuration for " + e.Setting + ": " + e.Reason
}

var (
	ed25519PublicKeyHex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	botToken            = regexp.MustCompile(`^[\x21-\x7e]+$`)
)

func readRequired(name string) (string, error) {
	value := trim(os.Getenv(name))
	if value == "" {
		return "", &ConfigError{Setting: name, Reason: "must be set"}
	}
	return value, nil
}

// GetDatabaseURL is the bot's own role (`bot_app`). It is not `DATABASE_URL`:
// the web app that hosts the bot uses that name for its own role.
func GetDatabaseURL() (string, error) {
	return readRequired("DISCORD_BOT_DATABASE_URL")
}

func GetDiscordAppID() (string, error) {
	value, err := readRequired("DISCORD_APP_ID")
	if err != nil {
		return "", err
	}
	if !IsSnowflake(value) {
		return "", &ConfigError{Setting: "DISCORD_APP_ID", Reason: "must be a Discord ID"}
	}
	return value, nil
}

func GetDiscordBotToken() (string, error) {
	value, err := readRequired("DISCORD_BOT_TOKEN")
	if err != nil {
		return "", err
	}
	// Anything else cannot go in a header, and HTTP clients quote the rejected
	// header in their errors, which would print the token.
	if !botToken.MatchString(value) {
		return "", &ConfigError{
			Setting: "DISCORD_BOT_TOKEN",
			Reason:  "must contain only printable ASCII with no spaces",
		}
	}
	return value, nil
}

func GetDiscordPublicKey() (string, error) {
	value, err := readRequired("DISCORD_PUBLIC_KEY")
	if err != nil {
		return "", err
	}
	if !ed25519PublicKeyHex.MatchString(value) {
		return "", &ConfigError{Setting: "DISCORD_PUBLIC_KEY", Reason: "must be 64 hex characters"}
	}
	return value, nil
}

// GetAllowedGuildIDs returns the allowed servers as a set. A malformed entry
// fails the whole list, so a typo cannot widen access. Each call returns a new
// map.
func GetAllowedGuildIDs() (map[string]struct{}, error) {
	list, err := readRequired("ALLOWED_GUILD_IDS")
	if err != nil {
		return nil, err
	}
	ids := make(map[string]struct{})
	for _, id := range strings.Split(list, ",") {
		id = trim(id)
		if !IsSnowflake(id) {
			return nil, &ConfigError{
				Setting: "ALLOWED_GUILD_IDS",
				Reason:  "must be a comma-separated list of Discord IDs",
			}
		}
		ids[id] = struct{}{}
	}
	return ids, nil
}
