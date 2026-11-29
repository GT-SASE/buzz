// The lock order of the mentorship calls: the group, then the member's signup,
// then their seat, in every call that takes more than one. Calls that held a
// later row and waited for an earlier one (an award held the signup and wanted
// the seat while leaveGroup held the seat and wanted the signup) could deadlock
// with each other. These run such pairs at once, many times, and fail on any
// error Postgres would answer a deadlock with (SQLSTATE 40P01), which the
// service logs, and on a result that no order of the two calls could leave.
package mentorship

import (
	"strings"
	"sync"
	"testing"
)

// atOnce runs each call in its own goroutine, released together, and answers
// what each returned.
func atOnce(calls ...func() error) []error {
	errs := make([]error, len(calls))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, f := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = f()
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

// sent is whether a call answered, or the service refused it with one of the
// messages for a caller. Anything else (an internal error is what a deadlock, a
// failed foreign key or a serialization failure looks like) is a failure.
func sent(err error, refusals ...string) bool {
	if err == nil {
		return true
	}
	for _, message := range refusals {
		if strings.HasSuffix(err.Error(), message) {
			return true
		}
	}
	return false
}

func TestLockOrder(t *testing.T) {
	const rounds = 15

	r := newRig(t)
	boss := r.officer(t, "boss")
	boss2 := r.officer(t, "boss2")
	ada := r.member(t, "ada", "Ada")
	r.member(t, "bea", "Bea")
	r.group(t, "g1", "Hive", r.term, nil, true)
	r.group(t, "g2", "Comb", r.term, nil, true)

	// reset puts ada and bea in g1, enrolled, with no points, and the ledger, the
	// audit log and the limiter empty.
	reset := func(t *testing.T) {
		t.Helper()
		r.exec(t, `DELETE FROM buzz_kin_membership`)
		r.exec(t, `DELETE FROM buzz_mentorship_enrollment`)
		r.exec(t, `DELETE FROM buzz_points_ledger`)
		r.exec(t, `DELETE FROM buzz_audit_log`)
		r.exec(t, `DELETE FROM buzz_rate_limit`)
		r.exec(t, `INSERT INTO buzz_kin_group (id, year, semester, name, "updatedAt") VALUES ('g1', $1, $2, 'Hive', now()) ON CONFLICT DO NOTHING`, r.year, r.term)
		for _, id := range []string{"ada", "bea"} {
			r.signedUp(t, id, "mentee", "enrolled", 0)
			r.seat(t, id, r.term, "g1", 0)
		}
	}
	award := func(c client, id string) func() error {
		return func() error { _, err := awardPoints(t, c, id, 3); return err }
	}
	awardGroupOf := func(c client, id string) func() error {
		return func() error { _, err := awardGroup(t, c, id, 2); return err }
	}
	status := func(id string) string {
		var s string
		check(t, r.pool.QueryRow(t.Context(), `SELECT status FROM buzz_mentorship_enrollment WHERE "userId" = $1 AND year = $2`, id, r.year).Scan(&s))
		return s
	}
	noDeadlock := func(t *testing.T) {
		t.Helper()
		if log := r.srv.Log.String(); strings.Contains(log, "deadlock") || strings.Contains(log, "40P01") {
			t.Fatalf("a call deadlocked:\n%s", log)
		}
	}
	// each runs the pair rounds times, and checks the rows they leave.
	each := func(t *testing.T, calls func() []func() error, accepted [][]string, check func(t *testing.T, errs []error)) {
		t.Helper()
		for round := range rounds {
			reset(t)
			errs := atOnce(calls()...)
			for i, err := range errs {
				if !sent(err, accepted[i]...) {
					t.Fatalf("round %d, call %d: %v", round, i, err)
				}
			}
			noDeadlock(t)
			check(t, errs)
			if t.Failed() {
				return
			}
		}
	}
	none := func(n int) [][]string { return make([][]string, n) }

	t.Run("awardPoints and leaveGroup for one member", func(t *testing.T) {
		each(t, func() []func() error {
			return []func() error{award(boss, "ada"), func() error { _, err := leave(t, ada); return err }}
		}, none(2), func(t *testing.T, _ []error) {
			if r.seated(t, "ada") != "" || status("ada") != "interested" || r.total(t, "ada") != 3 ||
				len(r.ledger(t)) != 1 || len(r.audit(t, "mentorship.award_points")) != 1 {
				t.Errorf("seat %q, status %s, total %d, %d ledger rows; want left, interested, 3, 1", r.seated(t, "ada"), status("ada"), r.total(t, "ada"), len(r.ledger(t)))
			}
		})
	})

	t.Run("awardPoints and setStatus for one member", func(t *testing.T) {
		each(t, func() []func() error {
			return []func() error{award(boss, "ada"), func() error { _, err := setStatus(t, boss2, "ada", withdrawn); return err }}
		}, none(2), func(t *testing.T, _ []error) {
			if r.seated(t, "ada") != "" || status("ada") != "withdrawn" || r.total(t, "ada") != 3 {
				t.Errorf("seat %q, status %s, total %d; want none, withdrawn, 3", r.seated(t, "ada"), status("ada"), r.total(t, "ada"))
			}
		})
	})

	t.Run("awardPoints and assignGroup, to another group and to none", func(t *testing.T) {
		for name, to := range map[string]*string{"another group": str("g2"), "none": nil} {
			t.Run(name, func(t *testing.T) {
				each(t, func() []func() error {
					return []func() error{award(boss, "ada"), func() error { _, err := assign(t, boss2, "ada", to); return err }}
				}, none(2), func(t *testing.T, _ []error) {
					want, wantStatus := "", "interested"
					if to != nil {
						want, wantStatus = *to, "enrolled"
					}
					if r.seated(t, "ada") != want || status("ada") != wantStatus || r.total(t, "ada") != 3 {
						t.Errorf("seat %q, status %s, total %d; want %q, %s, 3", r.seated(t, "ada"), status("ada"), r.total(t, "ada"), want, wantStatus)
						return
					}
					// The seat's points move with the member, the award landing before or after.
					if want != "" && r.seatPoints(t, "ada", r.term) != 3 {
						t.Errorf("the seat has %d points, want 3", r.seatPoints(t, "ada", r.term))
					}
				})
			})
		}
	})

	t.Run("awardGroupPoints and leaveGroup", func(t *testing.T) {
		each(t, func() []func() error {
			return []func() error{awardGroupOf(boss, "g1"), func() error { _, err := leave(t, ada); return err }}
		}, none(2), func(t *testing.T, _ []error) {
			// Ada is paid if her seat was still there when the group was, and never twice.
			paid := r.total(t, "ada") == 2
			if r.total(t, "ada") != 0 && !paid || r.total(t, "bea") != 2 || r.seated(t, "ada") != "" || status("ada") != "interested" {
				t.Errorf("ada %d, bea %d, seat %q, status %s", r.total(t, "ada"), r.total(t, "bea"), r.seated(t, "ada"), status("ada"))
				return
			}
			want := 1
			if paid {
				want = 2
			}
			audit := r.audit(t, "mentorship.award_group_points")
			if len(r.ledger(t)) != want || len(audit) != 1 || audit[0].After["members"] != float64(want) {
				t.Errorf("%d ledger rows, audit %+v; want %d each", len(r.ledger(t)), audit, want)
			}
		})
	})

	t.Run("awardGroupPoints and awardPoints for a member of the group", func(t *testing.T) {
		each(t, func() []func() error {
			return []func() error{awardGroupOf(boss, "g1"), award(boss2, "ada")}
		}, none(2), func(t *testing.T, _ []error) {
			if r.total(t, "ada") != 5 || r.total(t, "bea") != 2 || r.seatPoints(t, "ada", r.term) != 5 || len(r.ledger(t)) != 3 {
				t.Errorf("ada %d, bea %d, %d ledger rows; want 5, 2, 3", r.total(t, "ada"), r.total(t, "bea"), len(r.ledger(t)))
			}
		})
	})

	t.Run("two awardGroupPoints for one group", func(t *testing.T) {
		each(t, func() []func() error {
			return []func() error{awardGroupOf(boss, "g1"), awardGroupOf(boss2, "g1")}
		}, none(2), func(t *testing.T, _ []error) {
			if r.total(t, "ada") != 4 || r.total(t, "bea") != 4 || len(r.ledger(t)) != 4 {
				t.Errorf("ada %d, bea %d, %d ledger rows; want 4, 4, 4", r.total(t, "ada"), r.total(t, "bea"), len(r.ledger(t)))
			}
		})
	})

	t.Run("awardGroupPoints and assignGroup taking a member out", func(t *testing.T) {
		each(t, func() []func() error {
			return []func() error{awardGroupOf(boss, "g1"), func() error { _, err := assign(t, boss2, "ada", nil); return err }}
		}, none(2), func(t *testing.T, _ []error) {
			if total := r.total(t, "ada"); total != 0 && total != 2 || r.total(t, "bea") != 2 || r.seated(t, "ada") != "" {
				t.Errorf("ada %d, bea %d, seat %q", r.total(t, "ada"), r.total(t, "bea"), r.seated(t, "ada"))
			}
		})
	})

	t.Run("awardGroupPoints and deleteGroup", func(t *testing.T) {
		each(t, func() []func() error {
			return []func() error{awardGroupOf(boss, "g1"), func() error { return deleteGroup(t, boss2, "g1") }}
		}, [][]string{{"Kin group not found."}, nil}, func(t *testing.T, errs []error) {
			// Paid before the delete, or the group was already gone: never a half.
			total, paid := r.total(t, "ada"), errs[0] == nil
			if paid && total != 2 || !paid && total != 0 || status("ada") != "interested" || status("bea") != "interested" ||
				r.count(t, `SELECT count(*) FROM buzz_kin_group WHERE id = 'g1'`) != 0 || r.count(t, `SELECT count(*) FROM buzz_kin_membership`) != 0 {
				t.Errorf("paid %v, ada %d, statuses %s %s", paid, total, status("ada"), status("bea"))
			}
		})
	})

	t.Run("joinGroup and deleteGroup", func(t *testing.T) {
		cy := r.member(t, "cy", "Cy")
		each(t, func() []func() error {
			r.exec(t, `DELETE FROM buzz_mentorship_enrollment WHERE "userId" = 'cy'`)
			r.signedUp(t, "cy", "mentee", "interested", 0)
			return []func() error{
				func() error { _, err := join(t, cy, "g1"); return err },
				func() error { return deleteGroup(t, boss2, "g1") },
			}
		}, [][]string{{"Kin group not found."}, nil}, func(t *testing.T, _ []error) {
			if r.seated(t, "cy") != "" || status("cy") != "interested" || r.count(t, `SELECT count(*) FROM buzz_kin_group WHERE id = 'g1'`) != 0 {
				t.Errorf("cy sits in %q with status %s after the group was deleted", r.seated(t, "cy"), status("cy"))
			}
		})
	})

	t.Run("a double click on leaveGroup", func(t *testing.T) {
		each(t, func() []func() error {
			leaveOnce := func() error { _, err := leave(t, ada); return err }
			return []func() error{leaveOnce, leaveOnce}
		}, [][]string{{"You are not in a kin group."}, {"You are not in a kin group."}}, func(t *testing.T, errs []error) {
			if (errs[0] == nil) == (errs[1] == nil) || r.seated(t, "ada") != "" || status("ada") != "interested" {
				t.Errorf("got %v and %v, seat %q; want one to leave and one to be told it is not in a group", errs[0], errs[1], r.seated(t, "ada"))
			}
		})
	})

	t.Run("withdraw and joinGroup for one member", func(t *testing.T) {
		cy := r.member(t, "cy2", "Cy")
		each(t, func() []func() error {
			r.exec(t, `DELETE FROM buzz_mentorship_enrollment WHERE "userId" = 'cy2'`)
			r.signedUp(t, "cy2", "mentee", "interested", 0)
			return []func() error{
				func() error { _, err := join(t, cy, "g1"); return err },
				func() error { _, err := withdraw(t, cy); return err },
			}
		}, [][]string{{"Sign up as a mentor or mentee first."}, {"You are in a kin group this semester. Leave it first."}}, func(t *testing.T, errs []error) {
			// A withdrawn member never sits in a group, and a member in one is never withdrawn.
			seat, s := r.seated(t, "cy2"), status("cy2")
			if seat != "" && s != "enrolled" || seat == "" && s != "withdrawn" {
				t.Errorf("seat %q with status %s after join %v and withdraw %v", seat, s, errs[0], errs[1])
			}
		})
	})

	t.Run("expressInterest and joinGroup for one member", func(t *testing.T) {
		cy := r.member(t, "cy3", "Cy")
		each(t, func() []func() error {
			r.exec(t, `DELETE FROM buzz_mentorship_enrollment WHERE "userId" = 'cy3'`)
			r.signedUp(t, "cy3", "mentee", "interested", 0)
			return []func() error{
				func() error { _, err := join(t, cy, "g1"); return err },
				func() error { _, err := express(t, cy, mentor, nil); return err },
			}
		}, [][]string{nil, {"You are in a kin group this semester. Leave it first."}}, func(t *testing.T, errs []error) {
			// A member in a group keeps the role they joined as.
			var role string
			check(t, r.pool.QueryRow(t.Context(), `SELECT role FROM buzz_mentorship_enrollment WHERE "userId" = 'cy3'`).Scan(&role))
			if r.seated(t, "cy3") != "" && errs[1] == nil && role != "mentor" {
				t.Errorf("role %s", role)
			}
			if errs[1] != nil && role != "mentee" {
				t.Errorf("a refused change of role changed it to %s", role)
			}
		})
	})
}
