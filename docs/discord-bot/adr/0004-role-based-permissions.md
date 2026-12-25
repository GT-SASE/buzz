# 4. Role-based permissions

Status: Accepted. Implemented for `/ping`, `/setup`, `/config`, `/event`, `/task` and `/mytasks`.

## Decision

Read the member's roles from each signed request, and never cache them. Each action has one tier:

| Tier | Who | Can |
| --- | --- | --- |
| Public | Any member | `/ping`, which reveals and changes nothing, and works before setup |
| Self | Any member | `/mytasks`, and mark done their own task, or Budget Sheet, Engage post or Slides when they are on it |
| Officer | Events Directors (`officer_role_id`), E-board (`eboard_role_id`), or any admin | Manage events, steps and tasks, and mark any of them done |
| Budget | Treasury Committee (`treasury_role_id`), or any officer | Mark the budget approved |
| Marketing | Marketing Committee (`marketing_role_id`), or any officer | Mark Engage picture added |
| Admin | `admin_role_id`, or Discord's Administrator permission | Everything above, and `/config` |
| Bindings | Discord's Administrator permission only | `/setup` |

- **Refuse by default.** `CommandPolicy` in `internal/bot/lib/permissions.go` maps each action to a tier, and each action names the row it needs. The router does not build if an action has no tier.
- **Check the row, not the request.** The bot loads the row by ID and the signed server, then `Authorize` checks its server, its assignee and that it is not deleted. A button's `custom_id` or an autocomplete value can name a row but grants nothing.
- **One refusal text** for an unknown command, a wrong tier and a missing row, so a reply does not reveal what exists.
- **One run per interaction.** A command that changes something claims the interaction first, so a replay changes nothing.
- `/setup` refuses `@everyone` and roles an integration manages. It lists the roles that may be able to grant the chosen ones, and needs a Confirm click. That list may not be complete, and never says it is.

## Why

Members should change only their own tasks, while officers run events. Role holders change, and the bot has no gateway connection to watch them. Discord sends the member's current roles with each request.

- Admin includes Officer, because an Administrator can give themselves any role anyway.
- Bindings does not include the admin role, so E-board cannot use `/setup`.
- Officers may delete, because deletes are soft.

## Consequences

- Removing a role takes effect on that member's next click or command.
- **Administrators can give themselves every tier.** The bot cannot prevent this.
- **Anyone who can manage roles can grant a club role** below their own highest one. The bot is not told. Discord's audit log is the only record, and keeps 45 days, so keep these groups small.
- Discord's channel permissions decide who can read a forum. `/config` warns if `@everyone` can see a managed one.
- A server set up before the E-board role existed keeps its own admin role until `/setup` is run again.

## Checks against real Discord

Test both on a test server before launch:

- What the server owner's request contains. The owner could be wrongly refused `/setup`.
- Whether `member.permissions` can show Administrator from a channel overwrite, for a member who is not one. That member could use `/setup`.
