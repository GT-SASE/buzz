package ratelimit

import (
	"testing"
	"time"
)

// A limit is a number of hits a minute that a caller can see (a refusal after
// that many), so a change of one is a decision, not a side effect. This names
// each limit and its number: raising or cutting one edits this table too.
func TestLimitsArePerMinute(t *testing.T) {
	for _, c := range []struct {
		name string
		got  Options
		want int
	}{
		{"MentorshipEnroll", MentorshipEnroll, 10},
		{"MentorshipAward", MentorshipAward, 30},
		{"ResumeUpload", ResumeUpload, 8},
		{"NotificationPrefs", NotificationPrefs, 20},
		{"ExportRoster", ExportRoster, 5},
		{"MemberProfile", MemberProfile, 20},
		{"LeaderboardPref", LeaderboardPref, 20},
		{"HeadshotUpload", HeadshotUpload, 6},
		{"PageImageUpload", PageImageUpload, 12},
		{"ElectionAction", ElectionAction, 20},
		{"ExportAttendance", ExportAttendance, 5},
		{"CheckIn", CheckIn, 10},
		{"ManualCheckIn", ManualCheckIn, 30},
		{"RegenerateCode", RegenerateCode, 10},
		{"RSVP", RSVP, 20},
		{"SiteContentSave", SiteContentSave, 20},
		{"Feedback", Feedback, 10},
	} {
		if c.got != (Options{Limit: c.want, Interval: time.Minute}) {
			t.Errorf("%s: %+v, want %d a minute", c.name, c.got, c.want)
		}
	}
}

// The one limit that is not per minute: the calendar emails a member's own
// RSVPs and cancels send, which draw on the chapter's mail quota for the day.
func TestMemberInviteMailIsFourAnHour(t *testing.T) {
	if MemberInviteMail != (Options{Limit: 4, Interval: time.Hour}) {
		t.Errorf("MemberInviteMail = %+v, want 4 an hour", MemberInviteMail)
	}
}

// The notice of a seat has an hourly budget of its own, apart from the member's
// own emails, so that those cannot silence it.
func TestMemberPromotionMailIsFourAnHour(t *testing.T) {
	if MemberPromotionMail != (Options{Limit: 4, Interval: time.Hour}) {
		t.Errorf("MemberPromotionMail = %+v, want 4 an hour", MemberPromotionMail)
	}
}
