package lib

import "regexp"

var snowflake = regexp.MustCompile(`^[1-9][0-9]{16,19}$`)

// IsSnowflake checks the shape of a Discord ID. It says nothing about whether it
// exists.
func IsSnowflake(s string) bool {
	return snowflake.MatchString(s)
}
