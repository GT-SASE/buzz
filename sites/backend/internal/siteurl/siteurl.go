// Package siteurl is the deployment's public origin, the one the web app reads
// as SITE_URL (sites/web/public-config.ts): links in messages and the live site
// the MCP status reads.
package siteurl

import (
	"errors"
	"strings"
)

// Dev is the origin of the web app's dev server.
const Dev = "http://localhost:3000"

// Configured is SITE_URL, or the production domain Vercel sends, as an origin
// with no trailing slash. It is empty when neither is set.
func Configured(getenv func(string) string) string {
	if v := strings.TrimRight(strings.TrimSpace(getenv("SITE_URL")), "/"); v != "" {
		return v
	}
	if v := strings.TrimSpace(getenv("VERCEL_PROJECT_PRODUCTION_URL")); v != "" {
		return "https://" + v
	}
	return ""
}

// Check is an error when the process is a Vercel deploy and nothing names its
// origin: FromEnv would answer Dev, and member email and Discord posts would
// link to localhost. The server stops at start instead, as the web build does
// (sites/web/public-config.ts). A deploy has a VERCEL_ENV (production or
// preview), or at least VERCEL=1; `vercel dev` (VERCEL_ENV=development) is dev.
func Check(getenv func(string) string) error {
	kind := strings.TrimSpace(getenv("VERCEL_ENV"))
	deploy := kind != "development" && (kind != "" || getenv("VERCEL") == "1")
	if deploy && Configured(getenv) == "" {
		return errors.New("SITE_URL is not set and Vercel sent no VERCEL_PROJECT_PRODUCTION_URL")
	}
	return nil
}

// FromEnv is Configured, or Dev when nothing is set.
func FromEnv(getenv func(string) string) string {
	if v := Configured(getenv); v != "" {
		return v
	}
	return Dev
}
