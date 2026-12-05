// Package siteurl is the deployment's public origin, the one the web app reads
// as SITE_URL (sites/web/public-config.ts): links in messages and the live site
// the MCP status reads.
package siteurl

import "strings"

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

// FromEnv is Configured, or Dev when nothing is set.
func FromEnv(getenv func(string) string) string {
	if v := Configured(getenv); v != "" {
		return v
	}
	return Dev
}
