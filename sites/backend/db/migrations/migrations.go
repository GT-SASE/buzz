// Package migrations embeds the goose migrations of the two schemas and the SQL
// they make, as text. The files are the one source of the schema: sqlc reads
// the directories, `buzzctl migrate` applies them, and the database tests build
// their databases from them.
package migrations

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed buzz bot
var files embed.FS

// DrizzleBuzz and DrizzleBot are what pg_dump writes for a database that the Drizzle
// migrations built: the schema production has, which `buzzctl migrate adopt` compares
// a dump of the database with. Derived, never edited.
//
//go:embed drizzle-dump/buzz.sql
var DrizzleBuzz string

//go:embed drizzle-dump/bot.sql
var DrizzleBot string

var (
	// Buzz is the buzz migrations: buzz's tables in the public schema.
	Buzz = sub("buzz")
	// Bot is the bot's migrations: the discord_bot schema, its role's grants and
	// row policies.
	Bot = sub("bot")

	// BuzzSQL and BotSQL are what every Up section of the set makes, in version
	// order, as one script that a plain connection can run.
	BuzzSQL = Text(Buzz)
	BotSQL  = Text(Bot)
)

func sub(dir string) fs.FS {
	fsys, err := fs.Sub(files, dir)
	if err != nil {
		panic(err) // dir is one of the two embedded above.
	}
	return fsys
}

// Up is the Up section of a goose migration file: all of it up to the line
// that starts the Down section, or to the end. goose's own directives are SQL
// comments, so the text runs on a plain connection as it is.
func Up(file string) string {
	if before, _, found := strings.Cut(file, "\n-- +goose Down"); found {
		return before + "\n"
	}
	return file
}

// Text is the Up sections of every file of fsys, in file name order.
func Text(fsys fs.FS) string {
	names, err := fs.Glob(fsys, "*.sql") // Glob returns the names sorted.
	if err != nil {
		panic(err) // The pattern is fixed and well formed.
	}
	var out strings.Builder
	for _, name := range names {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			panic(err) // The files are embedded.
		}
		out.WriteString(Up(string(data)))
	}
	return out.String()
}
