# 3. Discord-native configuration

Status: Accepted. Implemented: `/setup` and `/config`.

## Decision

- Configure the bot inside Discord, not on a website. `/config` covers managed forums, reminders on or off, and the last 5 changes. `/setup` chooses the club's five roles.
- The club has no separate admin role, so `/setup` also saves the E-board role as the admin role.
- Save every settings change with a version check and an audit row, in one transaction. Two open panels then cannot overwrite each other. Past: a Postgres function did this. It is now Go, in `internal/db/bot/guild_config.go`.
- Removing a forum stops all posts there, reminders included, and keeps its data. Adding it back resumes, and redraws its 10 most recently changed posts, because they missed any change made meanwhile.
- Turning reminders back on does not reopen a day's run that already happened. They resume with the next day's run.

## Why

Admins must be able to change channels and roles after launch, without a developer. A website would add login, sessions and a second thing to maintain, only to edit a few settings. Discord already says who the user is, in a signed request.

## Consequences

- There is no login to build or defend. The panel uses the same checks as every other command.
- Discord's components allow few controls per message and no free layout. There is no bulk editing, and older changes need direct database access.
- A change made on an outdated panel is refused, and the user tries again.
- If Discord is down, settings cannot change. If the chosen roles are lost, an Administrator can still use `/config` and `/setup`.
- The forum picker has no default value, so a deleted channel cannot stop the panel being drawn.
- An interaction's top-level `app_permissions` describes the channel it came from, not the one picked, so it is not used. The bot's permissions come from `resolved.channels[id].app_permissions`, or from the server's roles and the forum's overwrites. If neither can be read, nothing changes.

## Checks against real Discord

- Does a channel select's `resolved.channels[id]` include `app_permissions`, for that channel? If not, every add uses the overwrites.
- Does `after()` keep the work running after the first reply? Run `/config` on the deployment and check that the reply fills in.
- How soon can a deferred reply be edited? The bot tries again after a 404, at about 250, 500 and 1000 ms.
- Is `/setup` with `@everyone` refused for each role?

## When to revisit

Consider a website if settings outgrow what components can show, admins need bulk edits or a full history, someone without a Discord account needs access, or the bot serves several servers with separate admins. Looks alone are not a reason.
