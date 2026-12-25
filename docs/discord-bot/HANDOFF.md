# Handoff

How to pass the bot to the next maintainer without losing access or data, and without leaving the old one able to reach it.

Start at least a month before the outgoing maintainer leaves. Do the parts that need both people on a call. The bot shares GitHub, Neon and Vercel with the website, so do this together with the website's [handover checklist](../officer-handover.md#6-outside-accounts).

Dashboards change. Where this says **check this in the dashboard**, the official docs did not confirm the step.

The order matters:

1. Secure the new accounts.
2. Take an export, so nothing is lost if a step goes wrong.
3. Move each account.
4. Rotate every secret.
5. Clean up, and remove the outgoing maintainer.
6. Test, and write down the date.

## Step 1: Secure the new accounts

The incoming maintainer follows [step 1 of SETUP.md](SETUP.md#1-secure-the-four-accounts) on all four accounts.

## Step 2: Take an export first

The outgoing maintainer takes a [manual export](RECOVERY.md#a-manual-export) and keeps it until step 6 is done.

## Step 3: Move each account

Do them in this order. The Vercel part needs access to Neon and Discord.

### GitHub

1. Move the repository under Settings > General > Danger Zone > Transfer ownership. The new owner accepts by email. Check this in the dashboard. If the repository belongs to the chapter's GitHub organization, leave it there and give the incoming maintainer the **Owner** role instead.
2. The incoming maintainer clones it, then runs `bun install --frozen-lockfile`, `bun run gitleaks:install` and `bun run hooks:install` at the root. `git config user.email` must show their noreply address.
3. They set up the clone's local excludes, as in [Before you start](SETUP.md#before-you-start). The outgoing maintainer prints theirs with `cat "$(git rev-parse --git-path info/exclude)"` and passes the list on privately. Do not put it in this repository.

The repository is public, so Vercel Hobby can deploy it from a personal account or an organization. Check this in the dashboard before moving it to an organization.

**If Vercel can no longer see the repository** after a transfer, the Vercel part below replaces that link.

### Neon

1. Add the incoming maintainer to the Neon project, through an organization or the project's sharing settings, whichever the plan offers. Check this in the dashboard.
2. They accept, then confirm they can open the project, the SQL editor and the Connect dialog.
3. Remove the outgoing maintainer last, in step 5.

If the incoming maintainer wants the project under their own account, Neon may allow a transfer. Check this in the dashboard. A project cannot change region this way.

### Discord

A Discord app cannot be given directly to a person. It must go through a team, and that move is permanent.

1. If the app is not on a team, the outgoing maintainer creates one on the Teams page, then uses **Transfer App to Team** on the app's General Information page. Creating or joining a team requires two-factor authentication.
2. Invite the incoming maintainer as an admin.
3. Hand over team ownership. A team has one owner. Discord's docs do not say how to transfer it, so check this in the portal.
4. Confirm that the incoming maintainer can see the Bot page and the Interactions Endpoint URL.
5. On the club's server, check who holds Administrator, Manage Roles and the five club roles. Remove anyone who has left.

Do not invite the bot again. It stays in the club's server. If the club's roles changed, an Administrator runs `/setup` again.

### Vercel

A Hobby account belongs to one person and has no team members. So the new maintainer needs their own project, or a paid team. A project transfer needs the sender to own the source team and be a member of the target team, which two Hobby accounts do not appear able to do. So this guide makes a new project. Check all of this in the dashboard, and whether Vercel still requires a deployed commit's author to be the account's owner.

**This project is the whole website, not only the bot.** Moving it moves the site, its settings and its address too.

1. On the old project, use Settings > Cron Jobs > Disable Cron Jobs. Otherwise both projects run the daily jobs. This stops the website's elections job too, until the new project is live.
2. The incoming maintainer creates the new project from the repository, with these [project settings](../go-backend.md#project-settings). They add the website's settings and the bot's, from [step 5 of SETUP.md](SETUP.md#5-add-the-bot-to-the-buzz-vercel-project), keep Standard Protection, and add the firewall rules from [step 9](SETUP.md#9-add-flood-protection-and-usage-alerts).
3. The incoming maintainer generates the first four secrets in the step 4 table now, and adds them to the new project. Do not copy old values. **A new `bot_app` password or bot token stops the old project's bot at once.** Do this together, and go straight on.
4. Get a commit by the incoming maintainer onto `main`, so that Vercel accepts the deployment.
5. In Discord, change the Interactions Endpoint URL to `/api/discord/interactions` on the new domain, and test `/ping`.
6. Delete the old project. This removes its deployments and their stored settings.

A project's name decides its URL. The old name stays taken until the old project is deleted, so expect a new URL.

**If a deployment is blocked for its commit author,** the newest commit must be by the new owner, and their Vercel account must be linked to their GitHub.

## Step 4: Rotate every secret

Do this even if nobody has done anything wrong, because the outgoing maintainer knew every value. The incoming maintainer generates them. The outgoing one never sees them.

The first four rows were set in the new Vercel project in step 3. Finish them here. Redeploy after setting any value, because a deployment does not pick up new ones.

| Secret | Where | Then |
| --- | --- | --- |
| `DISCORD_BOT_TOKEN` | Developer Portal > Bot > Reset Token | Set in Vercel and redeploy. The old one stops at once |
| `DISCORD_BOT_DATABASE_URL` (`bot_app`'s password) | `openssl rand -hex 32`, then as the owner `ALTER ROLE bot_app PASSWORD '<new password>';` | Put the new password in the URL in Vercel and redeploy. The old one stops at once |
| `CRON_SECRET` | `openssl rand -hex 32 \| tr -d '\n'` | Set in Vercel and redeploy |
| `BACKEND_INTERNAL_SECRET` | `openssl rand -hex 32 \| tr -d '\n'` | Set the same value for both services and redeploy |
| The owner role's password | Neon console, on the project's roles | Store it in the password manager. Update the website's `DATABASE_URL` if it uses that role |
| Personal tokens | GitHub, Vercel and Neon account settings | The outgoing maintainer deletes any made for this bot |

`DISCORD_APP_ID`, `DISCORD_PUBLIC_KEY` and `ALLOWED_GUILD_IDS` are not secret and stay the same.

When this is finished, the outgoing maintainer deletes any local `.env`, clones holding real data and the secrets in their password manager. They keep their export until step 6.

## Step 5: Clean up

1. If you kept an old Vercel project, delete every deployment made before the rotation, as in [SECURITY.md](SECURITY.md#1-rotate).
2. Remove the outgoing maintainer from the Neon project, the Discord team and the GitHub repository.
3. Check that no Vercel integration or GitHub app remains from the old account.

## Step 6: Test, and record it

1. Run `/ping`, `/config` and `/mytasks`.
2. Set `URL` (the new domain) and `CRON` (the new cron secret) in your terminal, then run these. Expect 401 for the first and `ok` for the second:

   ```sh
   curl -i "$URL/api/cron/discord-reminders"
   curl -i -H "Authorization: Bearer $CRON" "$URL/api/cron/discord-reminders"
   ```

3. Confirm that the old values fail: the old `bot_app` password is refused, and the old cron secret gets a 401.
4. The next day, check `job_runs` for a good reminder run, as in the [runbook](RUNBOOK.md#where-to-look). Check Neon's restore window in the project's settings.
5. The incoming maintainer takes their own manual export. The outgoing one then deletes theirs.
6. Write down the date where the next maintainer will find it. If the note names people, keep it out of this repository.

## Yearly review

Once a year, ideally when officers change.

**Accounts**

- [ ] Two-factor methods work on all four accounts, and you know where the recovery codes are.
- [ ] Recovery emails work, and will after graduation.
- [ ] Every GitHub SSH key, token and authorised app is still needed. Check the same on Vercel and Neon.
- [ ] Vercel Hobby's non-commercial terms still fit how the club uses the bot.

**Access**

- [ ] Few people hold Administrator, Manage Roles and the five club roles, and all are current. Check each term if you can: Discord's audit log keeps only 45 days, and the bot is not told about changes.
- [ ] A second trusted officer can reach the manual exports, and is still the right person.
- [ ] The Discord team and the Neon project hold only current people.

**Recovery**

- [ ] Neon's restore window is what you expect for the plan.
- [ ] A manual export was taken this term, and only the last two are kept.
- [ ] A restore was rehearsed on a new, empty Neon project this year.

**Service**

- [ ] Usage is well below Vercel's and Neon's limits, and the [database has room](RUNBOOK.md#a-full-database).
- [ ] Dependabot pull requests have been reviewed, not left open.
- [ ] Only the owner and `bot_app` can log in to the Neon project, and `bot_app` still cannot delete. The Neon item in [STAGING_CHECKLIST.md](STAGING_CHECKLIST.md#settings-to-confirm) has the check.
- [ ] Firewall rules are still in place. Stale deployments you do not need for rollback are deleted.
- [ ] `CRON_SECRET`, the bot token and `bot_app`'s password were rotated if there was any doubt about them.
- [ ] [SECURITY.md](SECURITY.md) and this guide are up to date.
