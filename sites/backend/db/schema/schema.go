// Package schema embeds the derived schema dump that the test databases are
// built from. sqlc reads the same file.
package schema

import _ "embed"

// Buzz is db/schema/buzz.sql: the public schema, as the Drizzle migrations
// leave it.
//
//go:embed buzz.sql
var Buzz string
