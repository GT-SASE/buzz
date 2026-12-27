# Site structure

Diagrams of each part of the site. The [README](../README.md#how-it-fits-together) has the overview.

- [Public site](#public-site)
- [Member portal](#member-portal)
- [Officer pages](#officer-pages)
- [Sign-in](#sign-in)
- [API](#api)
- [Database](#database)

## Public site

The pages in `app/(marketing)` are built ahead of time and never read the session. Pages that show data use the cached loaders in `src/data`.

```mermaid
flowchart LR
  visitor([Visitor])

  subgraph data["Pages that show data"]
    home["/, /events<br/>calendar"]
    join["/join<br/>open committees"]
    board["/board<br/>election winners"]
    slug["/[slug]<br/>pages officers write"]
    edited["/faq, /sponsors, /programs<br/>text officers edit"]
  end

  subgraph fixed["Fixed pages"]
    other["/about, /contact, /discord,<br/>/website-team"]
    status["/status<br/>uptime"]
  end

  visitor --> data
  visitor --> fixed
  data --> loaders["src/data<br/>cached loaders"] --> pg[(Postgres)]
  status --> uptime["uptime.json on the<br/>uptime-data branch"]
```

Social links and trip photos are also text officers edit, and the announcement banner shows on every public page.

## Member portal

The pages in `app/portal/(member)` need a session. `/portal/signin` sits outside that folder.

```mermaid
flowchart LR
  member([Member])

  subgraph pages["app/portal/(member)"]
    home["/portal"]
    checkin["/portal/check-in"]
    events["/portal/events"]
    leaderboard["/portal/leaderboard"]
    committees["/portal/committees"]
    elections["/portal/elections"]
    mentorship["/portal/mentorship"]
    resume["/portal/resume"]
    settings["/portal/settings"]
  end

  member --> pages
  pages --> rpc["/api/rpc<br/>proxy"] --> go["Go backend"]
  pages -- "resume and photo uploads" --> go
```

## Officer pages

The pages in `app/portal/(member)/admin` need the officer role. Handover, and changing roles, need super admin.

```mermaid
flowchart LR
  officer([Officer])

  subgraph pages["app/portal/(member)/admin"]
    overview["/admin<br/>overview and events"]
    event["/admin/events/[id]<br/>attendance"]
    present["/admin/events/[id]/present<br/>check-in QR code"]
    members["/admin/members, /[id]"]
    committees["/admin/committees, /[id]"]
    elections["/admin/elections"]
    mentorship["/admin/mentorship"]
    content["/admin/site-content,<br/>/admin/announcement"]
    builder["/admin/pages, /new, /[id]"]
    audit["/admin/audit"]
    handover["/admin/handover"]
  end

  officer --> pages
  pages --> rpc["/api/rpc<br/>proxy"] --> go["Go backend"]
  pages -. "edits refresh" .-> cache["public page cache"]
```

## Sign-in

Google is the only way to sign in. Links from the public site go to `/portal/start`.

```mermaid
flowchart LR
  user([Visitor]) --> signin["/portal/signin"]
  user --> start["/portal/start"]
  signin --> route["/api/auth/[...nextauth]"]
  start --> route
  route --> auth["@buzz/auth"]
  auth <--> google[[Google]]
  auth --> tables[("user, account, session,<br/>verification_token")]
```

## API

A browser calls the backend through `/api/rpc`. A server component calls it directly over a private address. Every method has an access level (member, officer or super admin) that Go checks before the method runs.

```mermaid
flowchart LR
  browser["Browser"] --> proxy["/api/rpc"] --> services
  server["Server components"] --> services
  discord([Discord]) --> relay["/api/discord/interactions"] --> bot["Discord bot"]
  cron([Vercel Cron]) --> jobs["Scheduled jobs"]

  subgraph go["Go backend"]
    services["Services: announcement, audit, chapter,<br/>committee, election, event, headshot, member,<br/>mentorship, notification, page, resume, site content"]
    bot
    jobs["Scheduled jobs:<br/>elections, bot reminders"]
  end

  services --> pg[(Postgres)]
  bot --> pg
  jobs --> pg
```

`/api/health` is the one other route in the web app. It checks the database connection.

## Database

The migrations in `sites/backend/db/migrations` define every table. Go writes all of them except the four sign-in tables, which the web app writes. The site's tables start with `buzz_`, and the bot's are in the schema `discord_bot`.

```mermaid
flowchart LR
  go["Go backend"] --> pg
  web["Web app"] -- "reads public data,<br/>writes sign-in" --> pg

  subgraph pg["Postgres"]
    auth["Sign-in<br/>user, account, session, verification_token"]
    events["Events<br/>event, event_check_in, event_rsvp, event_feedback"]
    kin["SASE KIN<br/>kin_group, kin_membership,<br/>mentorship_enrollment"]
    committees["Committees<br/>committee_cycle, committee_application"]
    elections["Elections<br/>election, election_position, election_candidate,<br/>election_roll, election_voter, election_ballot,<br/>election_announcement"]
    content["Content<br/>page, page_version, page_redirect,<br/>page_image, board_photo, site content"]
    resume["Resumes"]
    bot["Discord bot<br/>schema discord_bot"]
  end
```
