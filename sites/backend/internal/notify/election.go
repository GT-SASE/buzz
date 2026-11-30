package notify

import (
	"context"
	"regexp"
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

// addressLike is what looks like an email address in a line of text.
var addressLike = regexp.MustCompile(`[^\s<>"'(),;:\[\]]+@[^\s<>"'(),;:\[\]]+`)

// redactAddresses is s with each address in it replaced: a mail server's reply
// to a refused recipient echoes the address, and a log is not where a member's
// address belongs.
func redactAddresses(s string) string { return addressLike.ReplaceAllString(s, "<address>") }

// sendElection emails one member the message of a phase. It reports whether it
// went out, and logs why when it did not; with no mail account it did not.
func (n *Notifier) sendElection(ctx context.Context, to, subject, text string) bool {
	if n.Mail == nil {
		return false
	}
	if err := n.Mail.Send(ctx, to, headerBreaks.ReplaceAllString(subject, " "), text); err != nil {
		n.log().ErrorContext(ctx, "Election email failed", "err", redactAddresses(err.Error()))
		return false
	}
	return true
}

// ElectionEmails emails each of to the message of phase (notifyElectionPhase's
// send), at most five at a time, and counts what went out and what did not. Who is
// told, the opt-outs, and the place kept between batches are the caller's: the
// election flow's drain. Nothing here runs inside a transaction.
func (n *Notifier) ElectionEmails(ctx context.Context, title, phase string, to []Recipient) (sent, failed int32) {
	subject, text, ok := electionCopy(phase, title)
	if !ok {
		return 0, 0
	}
	return inBatches(to, func(r Recipient) bool { return n.sendElection(ctx, r.Email, subject, text) })
}

// ElectionPost posts the announcement of phase to the chapter's channel: the
// subject, a line break and the link to the portal.
func (n *Notifier) ElectionPost(ctx context.Context, title, phase string) Channel {
	subject, _, ok := electionCopy(phase, title)
	if !ok {
		return ChannelOff
	}
	return n.PostToChannel(ctx, subject+"\n"+electionLink)
}
