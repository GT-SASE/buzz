# 5. Task commands

Status: Accepted. Implemented for `/task assign`, `edit`, `delete`, `done` and `reopen`, the Mark done button on task notices and reminders, `/mytasks` and the overview refresh.

## Why

The bot pings people with text an officer typed. That makes a task the best place for a phishing message, and repeated assignment the easiest way to flood someone. The Mark done button also sits on a message that everyone in the post can click.

## Decision

**Limits.** They are set only in `internal/db/bot/task_rules.go`. Normal use should not reach them. The reply does not give the number.

| Limit | Value | Counts |
| --- | --- | --- |
| Tasks on one event | 100 | Tasks not deleted, done ones included |
| Pings by one officer in one server | 50 in 24 hours | New tasks and reassignments. Deleted tasks count, so deleting makes no room |

Locks stop two writes at once from passing a limit together. They work only at the isolation level Read Committed, so the code refuses any other.

**Links.** A plain URL is allowed, and shown as text nobody can click. Server invites and masked links are refused, because they hide where they go or bring people somewhere new.

**Closed events are frozen.** A task on a closed or deleted event cannot be assigned, edited, deleted or marked done. It leaves `/mytasks` and the pickers. Its row stays.

**Editing and deleting.** An edit is refused if the task changed since the bot read it. A delete's Confirm button is refused if the task changed since it was shown, so nobody deletes text they never saw. A new due date restarts the task's reminders.

**Reopening.** `/task reopen` brings the reminders back, and adds a line to the post that pings nobody.

**The Mark done button.** Anyone can click it. The bot checks the clicker and answers privately, without touching the public message. A message holds at most 5 tasks, one button each.

**One read before the reply.** The first 3 seconds allow one database read, which is the server's settings. So a task command checks only the tier at first (`TierOnly`), then loads the row and calls `Authorize` in the deferred work. The router refuses a `TierOnly` route that has no deferred work, because no row would be checked.

**The task is saved before the post is sent.** The officer is told if:

- the send failed, or there is no post: the person was not mentioned, so tell them yourself
- Discord gave no clear answer: the person may not have been mentioned, so check the post
- the person cannot view the forum, or the forum is no longer managed: the task is kept, and `/mytasks` shows it
- the overview could not be redrawn: the change is still saved

**Typed text.** Discord can send typed text instead of a picker choice. A whole short ID finds its row, and is then checked as usual. Other text gets a reply asking for a choice.

## Consequences

- A reassignment counts towards the 50 even if the edit then fails.
- The bot takes its locks in the order given in `internal/db/bot/store.go`. If two writes still block each other, Postgres cancels one whole, and that person sees the failure reply.
- An officer can still ping someone with a plain URL. It can be copied. Only a person can judge such text.
- Slow autocomplete shows no choices. Nothing else is lost.
- `/mytasks` reads up to 100 tasks and shows as many as fit in one message.
- Each officer account has its own limit of 50. The limit per event covers them all.
- The server owner may get a needless warning that they cannot view a forum.

## Checks against real Discord

Are escaped URLs unclickable on desktop and mobile, and how do they copy?
