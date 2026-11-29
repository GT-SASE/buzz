// ports: sites/discord-bot/src/lib/env.test.ts
//
// The isCronAuthorized cases of that file stay with cron-auth.ts, which is not
// in this package.

package lib

import (
	"errors"
	"os"
	"strings"
	"testing"
)

var (
	guildA = strings.Repeat("1", 18)
	guildB = strings.Repeat("2", 18)
)

func unsetEnv(t *testing.T, name string) {
	t.Helper()
	t.Setenv(name, "")
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
}

func discard[T any](read func() (T, error)) func() error {
	return func() error {
		_, err := read()
		return err
	}
}

func TestRequiredSettings(t *testing.T) {
	for _, row := range []struct {
		name string
		read func() error
	}{
		{"DISCORD_APP_ID", discard(GetDiscordAppID)},
		{"DISCORD_BOT_TOKEN", discard(GetDiscordBotToken)},
		{"DISCORD_PUBLIC_KEY", discard(GetDiscordPublicKey)},
		{"ALLOWED_GUILD_IDS", discard(GetAllowedGuildIDs)},
		{"DISCORD_BOT_DATABASE_URL", discard(GetDatabaseURL)},
	} {
		t.Run("refuses a missing or blank "+row.name, func(t *testing.T) {
			var configErr *ConfigError

			unsetEnv(t, row.name)
			if err := row.read(); !errors.As(err, &configErr) {
				t.Errorf("missing: got %v, want a ConfigError", err)
			}

			t.Setenv(row.name, "   ")
			if err := row.read(); !errors.As(err, &configErr) {
				t.Errorf("blank: got %v, want a ConfigError", err)
			}
		})
	}

	for _, row := range []struct {
		name  string
		read  func() error
		value string
	}{
		{"DISCORD_APP_ID", discard(GetDiscordAppID), "not a valid value"},
		{"DISCORD_BOT_TOKEN", discard(GetDiscordBotToken), "head\ntail"},
		{"DISCORD_PUBLIC_KEY", discard(GetDiscordPublicKey), strings.Repeat("ab", 31)},
		{"ALLOWED_GUILD_IDS", discard(GetAllowedGuildIDs), guildA + ",not-an-id"},
	} {
		t.Run("names "+row.name+" when its value is rejected", func(t *testing.T) {
			t.Setenv(row.name, row.value)

			err := row.read()
			var configErr *ConfigError
			if !errors.As(err, &configErr) {
				t.Fatalf("got %v, want a ConfigError", err)
			}
			if !strings.Contains(err.Error(), row.name) || configErr.Setting != row.name {
				t.Errorf("message %q does not name %s", err, row.name)
			}
			if strings.Contains(err.Error(), row.value) {
				t.Errorf("message %q includes the value", err)
			}
		})
	}
}

func TestAcceptedValues(t *testing.T) {
	t.Run("trims the bot token and the database URL", func(t *testing.T) {
		t.Setenv("DISCORD_BOT_TOKEN", "abc.DEF-123_~\n")
		t.Setenv("DISCORD_BOT_DATABASE_URL", " postgresql://example.test/bot\n")

		token, err := GetDiscordBotToken()
		if err != nil || token != "abc.DEF-123_~" {
			t.Errorf("token = %q, %v", token, err)
		}
		url, err := GetDatabaseURL()
		if err != nil || url != "postgresql://example.test/bot" {
			t.Errorf("url = %q, %v", url, err)
		}
	})

	t.Run("splits and trims the guild list", func(t *testing.T) {
		t.Setenv("ALLOWED_GUILD_IDS", guildA+", "+guildB)

		ids, err := GetAllowedGuildIDs()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := ids[guildA]; !ok || len(ids) != 2 {
			t.Errorf("ids = %v", ids)
		}
		if _, ok := ids[guildB]; !ok {
			t.Errorf("ids = %v", ids)
		}
	})
}

// Go only: the settings that need no case of their own in the TypeScript.
func TestAcceptedValuesGoOnly(t *testing.T) {
	t.Run("reads the app ID and the public key", func(t *testing.T) {
		key := strings.Repeat("aB", 32)
		t.Setenv("DISCORD_APP_ID", " "+guildA+"\n")
		t.Setenv("DISCORD_PUBLIC_KEY", key)

		if id, err := GetDiscordAppID(); err != nil || id != guildA {
			t.Errorf("app ID = %q, %v", id, err)
		}
		if got, err := GetDiscordPublicKey(); err != nil || got != key {
			t.Errorf("public key = %q, %v", got, err)
		}
	})

	t.Run("trims what JavaScript trims", func(t *testing.T) {
		// U+FEFF is trimmed and U+0085 is not, the reverse of strings.TrimSpace.
		t.Setenv("DISCORD_BOT_DATABASE_URL", "\xef\xbb\xbf\xc2\xa0\xe2\x80\xa8x\xe2\x80\xa9")
		if got, err := GetDatabaseURL(); err != nil || got != "x" {
			t.Errorf("got %q, %v", got, err)
		}
		t.Setenv("DISCORD_BOT_DATABASE_URL", "\u0085x")
		if got, err := GetDatabaseURL(); err != nil || got != "\u0085x" {
			t.Errorf("got %q, %v", got, err)
		}
	})

	t.Run("refuses an empty entry in the guild list", func(t *testing.T) {
		for _, list := range []string{guildA + ",", guildA + ",,", "," + guildA} {
			t.Setenv("ALLOWED_GUILD_IDS", list)
			if _, err := GetAllowedGuildIDs(); err == nil {
				t.Errorf("accepted %q", list)
			}
		}
	})
}
