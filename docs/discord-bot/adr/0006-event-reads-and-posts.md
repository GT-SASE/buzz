# 6. Event reads and what happens to a post

Status: Accepted. Implemented: `/event`.

## Why

The bot can see every managed forum, and an officer may not. Working out what each officer can see would take the server's roles and every forum's overwrites on each read.

A closed or deleted event still has a post. The bot is not granted Manage Threads, so it cannot archive, lock or delete one.

## Decision

**Reads.** Officers see every event in the server through the private commands, even in forums they cannot open in Discord, and in forums no longer managed. They can also make the bot post in a managed forum they cannot see. The officer role is the boundary.

**Close.** Reminders stop. The post stays, gets a line saying who closed it, and its overview shows it as closed. An event with no post cannot be closed: finish creating it, or delete it. No command reopens an event, but the maintainer can [do it by hand](../RECOVERY.md#undoing-a-change).

**Delete.** It needs a Confirm click, which is checked again. If the event or its tasks changed since they were shown, nothing is deleted. The post stays, with a line saying who deleted the event. The post can then be linked to a new event.

**A failed post never undoes a change.** The change is saved first, and the private reply says what could not be posted. Running `/event close` again redraws the overview. Nothing is posted in a forum that is no longer managed.

**A deleted post.** The next send or overview edit marks the event `missing`, and its reminders stop. Its tasks cannot move to another event, so the same event gets a new post:

- `/event create` with the same name, date and forum makes one.
- `/event link` inside a replacement post takes the event with that title and date, or the one chosen in its event option. The post must be in the event's forum. The stored name does not change.
- A closed event is not taken up. If two events match, none is chosen.

**Names.** A name is tidied, not refused, if anything usable remains: `@everyone party` becomes `everyone party`. Linking a post applies the same rule to its title, but does not rename the post.

## Consequences

- An officer learns the names, dates and assignees of events in forums hidden from them. Giving someone the officer role means trusting them with this.
- A locked post keeps an old overview, and the officer is told. A deleted event's overview stays visible in its post.
- A second event with the same name, date and forum is refused while the first has a post. Two made at the same moment can both succeed. Delete one.
- **If Discord does not confirm a new post, the bot never tries again,** because the post may exist. The reply says to run `/event link` in it, or in a post you make.
- Two replacements for a deleted post at the same moment can make a spare post. The reply names it, so a moderator can remove it.
- `/event link` can leave two overviews in a post. This is accepted: finding the old one needs Read Message History, which the bot does not have.
- Lists are capped, with active events and open tasks first.
- Similar names are told apart by date and short ID. Nothing checks for lookalike names.

## Checks against real Discord

- A forum that requires tags refuses the bot's post, with code 40067, before any post exists.
- Does Discord's answer to a new post name its first message? If not, the bot takes the overview's ID to be the post's.
- Which AutoMod code a blocked post gets: 200000 for its text, 200001 for its title, 240000 for a harmful link. Also 40066 when only moderators can set tags, and 160006 at the limit on active posts.
- Sending to or editing in a deleted post answers 404 with code 10003. Editing an old overview's ID in a replacement post answers 10008.

## When to revisit

- Work out access per forum if the club wants forums that some officers must not read about through the bot.
- Grant Manage Threads and archive closed posts if members find them confusing.
