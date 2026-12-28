package committee

import (
	"slices"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
	"github.com/GT-SASE/buzz/sites/backend/internal/terms"
)

// committeeIDs is the canonical order of COMMITTEE_IDS in
// packages/api/src/committee-cycle.ts. The strings are what the columns hold.
var committeeIDs = []string{"events", "marketing", "treasury", "website"}

// lockedStatuses are the statuses whose answers an applicant can no longer
// change: an officer has moved the row out of the inbox.
var lockedStatuses = []string{"interviewing", "accepted", "declined"}

func isLocked(status string) bool { return slices.Contains(lockedStatuses, status) }

// isCycleOpen is true until the close instant, exclusive.
func isCycleOpen(closesAt, now time.Time) bool { return now.Before(closesAt) }

// CurrentCycle is the cycle members apply to at now: the newest one open
// (createdAt <= now < closesAt), else the one named for the next semester if it
// has been opened (one that closed before its semester starts still shows its
// applicants where they stand), else the one named for the current semester (a
// closed cycle still shows its result), else none. Looking up Semester(now)
// alone loses a spring cycle opened in December the moment January starts.
// Of two cycles created at the same instant the earlier in cycles wins.
func CurrentCycle(cycles []buzz.BuzzCommitteeCycle, now time.Time) *buzz.BuzzCommitteeCycle {
	var newest *buzz.BuzzCommitteeCycle
	for i := range cycles {
		c := &cycles[i]
		if c.CreatedAt.After(now) || !isCycleOpen(c.ClosesAt, now) {
			continue
		}
		if newest == nil || c.CreatedAt.After(newest.CreatedAt) {
			newest = c
		}
	}
	if newest != nil {
		return newest
	}
	current := terms.Semester(now)
	next := terms.NextSemester(current)
	for i := range cycles {
		if cycles[i].ID == next && !cycles[i].CreatedAt.After(now) {
			return &cycles[i]
		}
	}
	for i := range cycles {
		if cycles[i].ID == current {
			return &cycles[i]
		}
	}
	return nil
}

// picks is which committees an application wants, in committeeIDs order.
type picks [4]bool

func picksOf(a buzz.BuzzCommitteeApplication) picks {
	return picks{a.WantsEvents, a.WantsMarketing, a.WantsTreasury, a.WantsWebsite}
}

// closedPicks are the committees picked in input that the cycle is not taking.
// A pick the member already saved stays allowed, so closing a committee
// mid-cycle does not block edits to the rest of their application.
func closedPicks(input picks, open []string, saved *picks) []string {
	var closed []string
	for i, id := range committeeIDs {
		if input[i] && !slices.Contains(open, id) && (saved == nil || !saved[i]) {
			closed = append(closed, id)
		}
	}
	return closed
}

// openable are the semesters an officer may open applications for at now: the
// current one and the next.
func openable(now time.Time) []string {
	current := terms.Semester(now)
	return []string{current, terms.NextSemester(current)}
}
