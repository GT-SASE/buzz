# Developer guide

For the next person who looks after this website. You need basic Git and some JavaScript or TypeScript. You can learn the rest as you go.

If nobody on the board writes code, leave the code alone and use [officer-handover.md](officer-handover.md). Officers can change events, elections, members, sponsors, the FAQ, photos and simple pages from the portal.

## What runs where

| Part | Where the code is | What it does |
| --- | --- | --- |
| Website and portal | `sites/web` (Next.js, TypeScript) | Every page people see |
| Backend | `sites/backend` (Go) | Saves and checks everything: check-ins, elections, members, email |
| Discord bot | `sites/backend/internal/bot` (Go) | Event tasks and reminders in Discord |
| Database | Postgres, hosted on Neon | Members, events, votes |
| Hosting | Vercel | Runs the website and the backend, and deploys `main` |

Most first changes are text, layout or a page in `sites/web`. You can work on those without touching Go or a database.

## Three rules

1. **Never use the production database on your computer.** Your `.env` file should only hold local values. Do not copy values from Vercel into it.
2. **Never commit a password, key or member's email.** This repository is public, and deleting something later does not remove it from the history.
3. **Never edit a database migration that has already been released.** Add a new one.

## Day one: run the public site

1. Install [Git](https://git-scm.com) and [Bun](https://bun.sh), using the Bun version in `packageManager` in `package.json`.
2. Clone the repository and start it:

   ```
   git clone https://github.com/GT-SASE/buzz.git
   cd buzz
   git switch dev
   bun install
   bun run dev
   ```

3. Open `http://localhost:3000`.

The public pages work without any setup. The calendar is empty and nobody can sign in, because there is no database yet.

## Your first change

Pick something small, such as a sentence on the About page.

1. Start from the latest `dev`:

   ```
   git switch dev
   git pull
   git switch -c fix/about-text
   ```

2. Make the change and look at it in the browser, at phone width too.
3. Commit it, push it and open a pull request **into `dev`**:

   ```
   git add <the files you changed>
   git commit -m "Fix the About page text"
   git push -u origin fix/about-text
   ```

4. Wait for the checks on the pull request. The one called `ci-ok` must pass before GitHub lets you merge. If it fails, open the failed job and read the last lines.
5. Read any review comments, then merge.

Merging into `dev` does not change the live site.

## Release to the live site

1. Open a pull request from `dev` into `main`. Read the list of changes.
2. When `ci-ok` passes, merge it with **Create a merge commit**.
3. Vercel builds and deploys it. New database migrations run during that build.
4. On GitHub, open **Actions** and check that the run on `main` passes. Its last job loads the live pages.
5. Open the site and check that the version in the footer went up.

Avoid releasing on the day of an event or while a vote is open.

## When the live site breaks

1. Check `/status` on the site, and the status pages of Vercel and Neon. If one of them is down, wait.
2. If it broke right after a release, open **Deployments** in Vercel, pick the last one that worked and choose **Instant Rollback**. This puts the old code back but does not undo database changes. **Do not do this while an election where several people win one position is open or scheduled.** Read [Rolling back](go-backend.md#rolling-back) first.
3. Fix the problem with a normal pull request. After a rollback, turn automatic promotion back on in Vercel, or later releases will not go live.
4. If a portal page fails, open the deployment in Vercel, then **Runtime Logs**, and search for `rpc.error`. The `message` says what went wrong.

If the Vercel build fails, the old version stays live. Read the build log. If the log does not point to your change, try the deploy once more.

For a leaked password or key, follow [Handling secrets](../.github/SECURITY.md#handling-secrets).

## Run the portal on your computer

Skip this until you need to change a portal page. You need Docker, and [Go](https://go.dev) 1.21 or newer, which downloads the exact version this project uses. On Windows, run these steps in WSL.

1. In the Google Cloud console, make your own OAuth client of type "Web application". Add `http://localhost:3000` as an origin and `http://localhost:3000/api/auth/callback/google` as a redirect URI. Do not use the chapter's client.
2. Copy `.env.example` to `.env` and set these. Make up a database password of letters and numbers:

   ```
   DATABASE_URL=postgres://postgres:<password>@localhost:5432/buzz
   AUTH_SECRET=<output of: openssl rand -base64 32>
   AUTH_GOOGLE_ID=<from your client>
   AUTH_GOOGLE_SECRET=<from your client>
   BACKEND_INTERNAL_SECRET=<output of: openssl rand -hex 32>
   PRIVATE_API_URL=http://localhost:3001
   ```

3. Start the database, create its tables and start the backend. The backend does not read `.env` itself, so load it into the terminal first:

   ```
   ./scripts/start-database.sh
   set -a; . ./.env; set +a
   bun run db:migrate
   bun run --cwd sites/backend dev
   ```

4. In a second terminal, run `bun run dev` and sign in at `http://localhost:3000/portal/signin`.
5. To see the officer pages, make yourself a super admin in your **local** database, then reload:

   ```
   UPDATE buzz_user SET role = 'SUPER_ADMIN' WHERE email = '<your email>';
   ```

Vercel sends a few addresses straight to the backend, and this does not happen on your computer. Resume and photo uploads, stored photos and calendar downloads will not work there.

## Tests

GitHub runs every test on a pull request, so you do not have to run them yourself. To run them locally, read [Running the tests](../README.md#running-the-tests) first: they need their own throwaway database.

## Upkeep

| When | What |
| --- | --- |
| Monthly | Merge Dependabot's pull requests into `dev`, then release. Read the `bun.lock` note under Dependencies in [AGENTS.md](../AGENTS.md) first |
| Each semester | Go through the phone checklist in [officer-handover.md](officer-handover.md#7-try-the-site-on-a-phone) |
| Each year | Check that two people can sign in to every outside account |

Semesters and school years change by themselves on January 1 and July 25.

## Where to read more

- [README.md](../README.md): how each feature behaves.
- [site-structure.md](site-structure.md): diagrams.
- [AGENTS.md](../AGENTS.md): the detailed rules, and steps for adding a page, a table or a backend method. AI coding tools read it too.
- [go-backend.md](go-backend.md): backend reference. It is very long, so search it instead of reading it through.
- [discord-bot/README.md](discord-bot/README.md): the bot.

## Before you hand over

1. Have the next person do one change and one release while you watch.
2. Then stop helping for two weeks. Add whatever they got stuck on to this page.
3. Move every outside account to them, and remove yourself last.
