package siteurl

import "testing"

func TestOrigin(t *testing.T) {
	for _, tc := range []struct {
		name       string
		env        map[string]string
		configured string
		fromEnv    string
	}{
		{"nothing set", nil, "", Dev},
		{"blank values", map[string]string{"SITE_URL": " ", "VERCEL_PROJECT_PRODUCTION_URL": ""}, "", Dev},
		{"vercel production domain", map[string]string{"VERCEL_PROJECT_PRODUCTION_URL": "chapter.example.edu"}, "https://chapter.example.edu", "https://chapter.example.edu"},
		{"SITE_URL wins", map[string]string{"SITE_URL": "https://site.example/", "VERCEL_PROJECT_PRODUCTION_URL": "chapter.example.edu"}, "https://site.example", "https://site.example"},
		{"trailing slashes", map[string]string{"SITE_URL": "http://localhost:4000//"}, "http://localhost:4000", "http://localhost:4000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(k string) string { return tc.env[k] }
			if got := Configured(getenv); got != tc.configured {
				t.Errorf("Configured = %q, want %q", got, tc.configured)
			}
			if got := FromEnv(getenv); got != tc.fromEnv {
				t.Errorf("FromEnv = %q, want %q", got, tc.fromEnv)
			}
		})
	}
}
