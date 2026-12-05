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

func TestCheckStopsAVercelDeployWithNoOrigin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		wantErr bool
	}{
		{"production with nothing", map[string]string{"VERCEL_ENV": "production"}, true},
		{"preview with nothing", map[string]string{"VERCEL_ENV": "preview"}, true},
		{"production with a blank SITE_URL", map[string]string{"VERCEL_ENV": "production", "SITE_URL": " "}, true},
		{"production with SITE_URL", map[string]string{"VERCEL_ENV": "production", "SITE_URL": "https://site.example"}, false},
		{"preview with the production domain", map[string]string{"VERCEL_ENV": "preview", "VERCEL_PROJECT_PRODUCTION_URL": "chapter.example.edu"}, false},
		{"VERCEL=1 with no VERCEL_ENV and nothing", map[string]string{"VERCEL": "1"}, true},
		{"VERCEL=1 with no VERCEL_ENV and SITE_URL", map[string]string{"VERCEL": "1", "SITE_URL": "https://site.example"}, false},
		{"vercel dev with nothing", map[string]string{"VERCEL_ENV": "development"}, false},
		{"vercel dev with VERCEL=1 and nothing", map[string]string{"VERCEL": "1", "VERCEL_ENV": "development"}, false},
		{"off Vercel with nothing", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Check(func(k string) string { return tc.env[k] })
			if (err != nil) != tc.wantErr {
				t.Errorf("Check = %v, want an error: %v", err, tc.wantErr)
			}
		})
	}
}
