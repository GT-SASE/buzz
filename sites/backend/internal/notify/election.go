package notify

import (
	"context"
	"regexp"

	"github.com/GT-SASE/buzz/sites/backend/internal/db/buzz"
)

// electionLink is where every election message points, and the second line of the
// channel post.
const electionLink = siteURL + "/portal/elections"

// electionCopy is ELECTION_COPY of notify.ts: the subject and the text of the
// message of a phase, or false for a phase nobody is told about. Closing the
// polls is not announced, and neither is reopening nominations, which is a
// correction (the flow does not call for it). The words are the TypeScript's,
// byte for byte (TestElectionCopyIsByteIdenticalToTheTypeScripts).
func electionCopy(phase, title string) (subject, text string, ok bool) {
	switch phase {
	case "nominating":
		return "Nominations are open: " + title,
			"Nominations are open for " + title + ". Put your name forward for a position in the portal.\n\n" + electionLink, true
	case "voting":
		return "Voting is open: " + title,
			"Voting is open for " + title + ". Members who have checked in to an event this school year can vote in the portal.\n\n" + electionLink, true
	case "published":
		return "Results are in: " + title,
			"The results of " + title + " are published.\n\n" + electionLink, true
	}
	return "", "", false
}

// headerBreaks are the line breaks nodemailer turns into one space each in a
// header value: `.replace(/\r?\n|\r/g, " ")`. A title may hold them (zod trims only
// its ends) and the SMTP transport refuses a Subject that does.
var headerBreaks = regexp.MustCompile(`\r?\n|\r`)

// sendElection emails one member the message of a phase. It reports whether it
// went out, and logs why when it did not; with no mail account it did not.
func (n *Notifier) sendElection(ctx context.Context, to, subject, text string) bool {
	if n.Mail == nil {
		return false
	}
	if err := n.Mail.Send(ctx, to, headerBreaks.ReplaceAllString(subject, " "), text); err != nil {
		n.log().ErrorContext(ctx, "Election email failed", "err", err)
		return false
	}
	return true
}

// ElectionPhase tells the members who can take part that an election is
// nominating, voting or published (notifyElectionPhase): an email to each of
// recipients who has not switched election emails off, in batches, and a post to
// the chapter's channel, which go out together. recipients is the flow's own rule
// for who may take part, so who is told and who may vote cannot drift apart; it is
// not called for a phase nobody is told about. Call it after the change has
// committed, never inside its transaction.
func (n *Notifier) ElectionPhase(ctx context.Context, q *buzz.Queries, title, phase string, recipients func(context.Context) ([]Recipient, error)) Notice {
	subject, text, ok := electionCopy(phase, title)
	if !ok {
		return NoNotice
	}
	// The change has committed. A request that is cancelled now must not drop the
	// messages, so the send outlives the request.
	ctx = context.WithoutCancel(ctx)

	posted := make(chan Channel, 1)
	go func() { posted <- n.PostToChannel(ctx, subject+"\n"+electionLink) }()
	notice := n.toMembers(ctx, q, CategoryElection, recipients, func(to string) bool {
		return n.sendElection(ctx, to, subject, text)
	})
	notice.Channel = <-posted
	return notice
}
