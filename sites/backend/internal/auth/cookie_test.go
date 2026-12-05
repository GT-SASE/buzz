package auth

import (
	"net/http"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/rpc"
	"github.com/GT-SASE/buzz/sites/backend/internal/siteurl"
)

// The web picks the session cookie's name by NODE_ENV in two places, the Auth.js
// config that sets it and the Connect client that reads it, and Go reads it from
// the browser's own request. A name that drifts in any of the three signs every
// member out of the upload routes, so this reads the two sources.
func TestSessionCookieNamesMatchTheWebs(t *testing.T) {
	pick := regexp.MustCompile(`process\.env\.NODE_ENV\s*===\s*"production"\s*\?\s*"([^"]+)"\s*:\s*"([^"]+)"`)
	for _, file := range []string{
		"../../../../packages/auth/src/config.ts",
		"../../../../packages/contract/src/client.ts",
	} {
		src, err := os.ReadFile(file) //nolint:gosec // G304: a fixed path of this repository.
		if err != nil {
			t.Fatal(err)
		}
		m := pick.FindSubmatch(src)
		if m == nil {
			t.Fatalf("%s: no `NODE_ENV === \"production\" ? secure : plain` pick of the cookie name", file)
		}
		secure, plain := string(m[1]), string(m[2])
		// NODE_ENV is "production" in every deployment Vercel builds, previews
		// included, and not in a local server. Anything that is not plainly http
		// reads the secure name: a cookie an http page cannot plant.
		for url, want := range map[string]string{
			"https://buzz.example":  secure,
			"https://x.vercel.app":  secure,
			"HTTPS://BUZZ.EXAMPLE":  secure,
			"":                      secure,
			"not a url":             secure,
			"http://localhost:3000": plain,
			"HTTP://LOCALHOST:3000": plain,
		} {
			if got := SessionCookieName(url); got != want {
				t.Errorf("%s: SessionCookieName(%q) = %q, the web uses %q", file, url, got, want)
			}
		}
	}
}

// The cookie is looked up as the header is: a live session is its user with their
// current role, and an unknown or expired token, or a second cookie of the same
// name behind a bad first, is anonymous (the web reads the first, too).
func TestFromRequestResolvesTheSessionCookie(t *testing.T) {
	localSite(t)
	r := newRig(t)
	s := NewSessions(r.pool)
	ada := r.user(t, "ada", "ADMIN", "Ada")
	live := r.session(t, ada, time.Hour)
	expired := r.session(t, ada, -time.Second)

	from := func(values ...string) *rpc.Caller {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range values {
			req.AddCookie(&http.Cookie{Name: plainSessionCookie, Value: v}) //nolint:gosec // G124: a request cookie of a test, which a browser would send as it is.
		}
		got, err := s.FromRequest(req)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	got := from(live)
	if got == nil || got.ID != "ada" || got.Role != "ADMIN" || got.Name == nil || *got.Name != "Ada" {
		t.Errorf("a live session: got %+v, want ada, ADMIN, Ada", got)
	}
	for name, values := range map[string][]string{
		"an expired session": {expired},
		"an unknown token":   {"not-a-session"},
		"a bad cookie first": {"not-a-session", live},
	} {
		if got := from(values...); got != nil {
			t.Errorf("%s: got %+v, want an anonymous request", name, got)
		}
	}

	if _, err := r.pool.Exec(t.Context(), `UPDATE buzz_user SET role = 'MEMBER' WHERE id = 'ada'`); err != nil {
		t.Fatal(err)
	}
	if got := from(live); got == nil || got.Role != "MEMBER" {
		t.Errorf("after a demotion: got %+v, want the role MEMBER on the next request", got)
	}
}

func TestFromRequestReadsTheDeploymentsCookieOnly(t *testing.T) {
	// No database: a request without the cookie never reaches a query.
	for site, cookie := range map[string]string{"https://buzz.example": secureSessionCookie, "http://localhost:3000": plainSessionCookie} {
		t.Setenv("SITE_URL", site)
		s := NewSessions(nil)
		other := plainSessionCookie
		if cookie == plainSessionCookie {
			other = secureSessionCookie
		}
		for name, c := range map[string]*http.Cookie{
			"none":                 nil,
			"the other deployment": {Name: other, Value: "token"}, //nolint:gosec // G124: a request cookie of a test.
			"an empty token":       {Name: cookie, Value: ""},     //nolint:gosec // G124: a request cookie of a test.
		} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			if c != nil {
				req.AddCookie(c)
			}
			// The header the Next app copies a session into is not a way in here.
			req.Header.Set(SessionHeader, "token")
			if got, err := s.FromRequest(req); got != nil || err != nil {
				t.Errorf("SITE_URL=%q, %s: got %v, %v, want an anonymous request", site, name, got, err)
			}
		}
	}
}

// localSite is a server that is not on Vercel and has no site URL: the plain cookie.
func localSite(t *testing.T) {
	t.Helper()
	t.Setenv("SITE_URL", "")
	t.Setenv("VERCEL_PROJECT_PRODUCTION_URL", "")
}

// The site is SITE_URL, else the production host Vercel sets on every deployment
// (a preview's too), else a local server; and only a plainly http site reads the
// plain cookie, so a deployment that lost its environment never trusts a cookie
// that http or a sibling subdomain can set.
func TestTheSiteURLComesFromTheEnvironmentInOrder(t *testing.T) {
	for name, tc := range map[string]struct {
		env    map[string]string
		site   string
		cookie string
	}{
		"nothing is a local server":     {nil, "http://localhost:3000", plainSessionCookie},
		"the site URL":                  {map[string]string{"SITE_URL": "https://buzz.example"}, "https://buzz.example", secureSessionCookie},
		"the production host of Vercel": {map[string]string{"VERCEL_PROJECT_PRODUCTION_URL": "buzz.vercel.app"}, "https://buzz.vercel.app", secureSessionCookie},
		"the site URL wins":             {map[string]string{"SITE_URL": "https://buzz.example", "VERCEL_PROJECT_PRODUCTION_URL": "buzz.vercel.app"}, "https://buzz.example", secureSessionCookie},
		"a local site URL wins":         {map[string]string{"SITE_URL": "http://localhost:4000", "VERCEL_PROJECT_PRODUCTION_URL": "buzz.vercel.app"}, "http://localhost:4000", plainSessionCookie},
		"VERCEL_ENV alone says nothing": {map[string]string{"VERCEL_ENV": "production"}, "http://localhost:3000", plainSessionCookie},
	} {
		getenv := func(key string) string { return tc.env[key] }
		if got := siteurl.FromEnv(getenv); got != tc.site {
			t.Errorf("%s: site = %q, want %q", name, got, tc.site)
		}
		if got := SessionCookieName(siteurl.FromEnv(getenv)); got != tc.cookie {
			t.Errorf("%s: cookie = %q, want %q", name, got, tc.cookie)
		}
	}
}

// NewSessions reads the environment of the process, and says which cookie it chose.
func TestNewSessionsChoosesTheCookieOfTheSite(t *testing.T) {
	localSite(t)
	if got := NewSessions(nil).CookieName(); got != plainSessionCookie {
		t.Errorf("a local server: %q", got)
	}
	t.Setenv("VERCEL_PROJECT_PRODUCTION_URL", "buzz.vercel.app")
	if got := NewSessions(nil).CookieName(); got != secureSessionCookie {
		t.Errorf("a Vercel deployment: %q", got)
	}
}
