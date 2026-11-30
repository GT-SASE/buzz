package ratelimit

import (
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// A limit is a number of hits a minute, and the TypeScript and Go routers count
// into one row while a router moves, so the number has to be the same on both
// sides. This reads rate-limit.ts and requires each limit this package has to be
// the one it names.
func TestLimitsAreTheTypeScripts(t *testing.T) {
	src, err := os.ReadFile("../../../../packages/api/src/rate-limit.ts")
	if err != nil {
		t.Fatal(err)
	}
	perMinute := map[string]int{}
	for _, m := range regexp.MustCompile(`export const (\w+_LIMIT) = perMinute\((\d+)\)`).FindAllStringSubmatch(string(src), -1) {
		n, _ := strconv.Atoi(m[2])
		perMinute[m[1]] = n
	}
	for name, got := range map[string]Options{
		"CHECK_IN_LIMIT":           CheckIn,
		"RSVP_LIMIT":               RSVP,
		"MANUAL_CHECK_IN_LIMIT":    ManualCheckIn,
		"REGENERATE_CODE_LIMIT":    RegenerateCode,
		"EXPORT_ATTENDANCE_LIMIT":  ExportAttendance,
		"MENTORSHIP_ENROLL_LIMIT":  MentorshipEnroll,
		"RESUME_UPLOAD_LIMIT":      ResumeUpload,
		"NOTIFICATION_PREFS_LIMIT": NotificationPrefs,
		"HEADSHOT_UPLOAD_LIMIT":    HeadshotUpload,
		"PAGE_IMAGE_UPLOAD_LIMIT":  PageImageUpload,
	} {
		want, ok := perMinute[name]
		if !ok {
			t.Errorf("rate-limit.ts has no %s", name)
			continue
		}
		if got != (Options{Limit: want, Interval: time.Minute}) {
			t.Errorf("%s: Go has %+v, TypeScript %d a minute", name, got, want)
		}
	}
}
