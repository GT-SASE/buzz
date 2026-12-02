# Site structure

How the public site, member portal, API routes, workspace packages, and database fit
together. The README has the one-diagram overview; each section below zooms into one part.

- [Public site](#public-site)
- [Member portal](#member-portal)
- [Portal admin](#portal-admin)
- [Sign-in](#sign-in)
- [API](#api)
- [Database](#database)

## Public site

`app/(marketing)` is prerendered and never reads the session. A few pages touch the database,
through the cached loaders in `data/`: the calendar on `/` and `/events`, the board, the open
committee cycle on `/join`, the CMS pages and the announcement banner. The loaders read the Go
backend's tables with plain SQL through the pool of `@buzz/auth/db`, because no Connect method
answers an anonymous caller.

```mermaid
flowchart LR
  visitor([Visitor])

  subgraph routes["app/(marketing)"]
    home["/"]
    events["/events"]
    other["/about, /programs, /join, /board,<br/>/sponsors, /contact, /discord, /website-team"]
  end

  subgraph meta["SEO / meta"]
    seo["robots.ts, sitemap.ts,<br/>manifest.ts, opengraph-image.tsx"]
  end

  visitor --> routes
  routes -- "calendar, board, join,<br/>CMS pages, banner" --> cache["data loaders: chapter-events,<br/>board, committee-recruiting,<br/>pages, announcement<br/>unstable_cache"]
  cache --> pool[("@buzz/auth/db<br/>pg pool")]
  routes --> site["components/site<br/>nav, footer, hive, blocks"]
  site --> ui["components/ui<br/>Watermelon UI"]
  routes --> data["data/*<br/>copy, committees, photos"]
  routes -. portal CTA .-> start["/portal/start"]
```

## Member portal

`app/portal/(member)` needs a session. Its layout reads the session for the
sidebar; each page that reads Go mounts the Connect client itself (`HydrateClient`),
and the resume upload goes through its own route handler. `/portal/signin` sits outside it and is
prerendered: it reads `from` and redirects a signed-in visitor in the browser.

```mermaid
flowchart LR
  member([Member])

  subgraph pages["app/portal/(member)"]
    home["/portal<br/>stats, leaderboard"]
    checkin["/portal/check-in<br/>QR scanner + code form"]
    events["/portal/events<br/>upcoming + RSVP"]
    committees["/portal/committees<br/>apply"]
    elections["/portal/elections<br/>nominate + vote"]
    mentorship["/portal/mentorship<br/>signup + kin groups"]
    resume["/portal/resume<br/>PDF upload"]
  end

  member --> pages
  pages --> rpc["/api/rpc<br/>Connect proxy to Go"]
  pages -- resume upload --> resumeApi["/api/portal/resume"]
```

## Portal admin

`app/portal/(member)/admin` is gated to the admin role. Role changes need super admin.

```mermaid
flowchart LR
  admin([Admin])

  subgraph pages["app/portal/(member)/admin"]
    overview["/admin<br/>overview, events, attendance,<br/>turnout charts"]
    members["/admin/members<br/>roster + metrics"]
    memberId["/admin/members/[id]"]
    eventId["/admin/events/[id]<br/>attendance"]
    present["/admin/events/[id]/present<br/>check-in QR screen"]
    committees["/admin/committees<br/>cycles + inbox"]
    committeeId["/admin/committees/[id]<br/>application"]
    elections["/admin/elections"]
    mentorship["/admin/mentorship<br/>roster + kin groups"]
  end

  admin --> pages
  pages --> rpc["/api/rpc<br/>Connect proxy to Go"]
  pages -- member resume download --> resumeApi["/api/portal/admin/members/[id]/resume"]
  pages -. event edits revalidate .-> cache["public calendar cache"]
```

## Sign-in

Google is the only provider. `/portal/start` is where the public site's CTAs land.

```mermaid
flowchart LR
  user([Visitor]) --> signin["/portal/signin"]
  user --> start["/portal/start"]
  signin --> route["/api/auth/[...nextauth]"]
  start --> route
  route --> nextauth["@buzz/auth<br/>NextAuth config, auth()"]
  nextauth <--> google[[Google OAuth]]
  nextauth --> tables[("user, account, session,<br/>verification_token")]
```

## API

`/api/rpc` forwards a browser call to the Go backend, and a server component calls it over the
private binding (`docs/go-backend.md`). Go serves the portal's API as Connect services. Every
method sets one of three access levels in the contract (member, officer, super admin), which Go's
access interceptor checks before a handler runs; the shared helpers live beside the handlers.

```mermaid
flowchart TB
  proxy["/api/rpc<br/>browser proxy"] --> go
  pages["server components<br/>prefetch, load"] --> go
  uploads["upload routes<br/>resume, headshot, page image"] --> go

  subgraph go["Go backend: Connect services, access level per method"]
    announcement["announcement<br/>get, set"]
    audit["audit<br/>log, actors, ledger"]
    chapter["chapter<br/>overview, attendance, turnout"]
    committee["committee<br/>submit, withdraw, cycles,<br/>setStatus, export"]
    election["election<br/>current, nominate, vote, setPhase"]
    event["event<br/>CRUD, checkIn, rsvp, myStats,<br/>attendance export"]
    headshot["headshot<br/>mine, seats, upload, remove"]
    member["member<br/>list, metrics, roster export,<br/>setRole, leaderboard"]
    mentorship["mentorship<br/>interest, kin groups, award points"]
    notification["notification<br/>mine, save"]
    page["page<br/>list, versions, publish, images"]
    resume["resume<br/>mine, upload, remove"]
  end

  go --> helpers["helpers<br/>periods, terms, ratelimit,<br/>calendar invites, mail, audit"]
  go --> db[("Postgres")]
```

Other route handlers:

```mermaid
flowchart LR
  health["/api/health"] --> pool[("@buzz/auth/db<br/>pg pool")]
  upload["/api/portal/resume"] --> resume["Go: resume.upload"]
  download["/api/portal/admin/members/[id]/resume"] --> member["Go: resume.downloadMember"]
  discord["/api/discord/interactions"] --> bot["Go: /internal/discord/interactions"]
```

## Database

Postgres. Go reads and writes every table but the four Auth.js ones. The web reads the public
tables with plain SQL and writes only the Auth.js tables, through Drizzle. Every table is prefixed
`buzz_`; the goose migrations live in `sites/backend/db/migrations`.

```mermaid
flowchart LR
  go["Go backend<br/>pgx pool"] --> pg
  web["@buzz/auth/db<br/>pg pool + pooled-url"] --> pg
  migrations["goose migrations<br/>sites/backend/db/migrations"] --> pg

  subgraph pg["Postgres"]
    auth["auth<br/>user, account, session,<br/>verification_token"]
    events["events<br/>event, event_check_in, event_rsvp"]
    mentorship["mentorship<br/>kin_group, mentorship_enrollment,<br/>kin_membership"]
    committees["committees<br/>committee_cycle, committee_application"]
    elections["elections<br/>election, election_position,<br/>election_candidate, election_roll,<br/>election_voter, election_ballot,<br/>election_announcement (Go only)"]
    resume["resume<br/>PDF bytes, max 2 MB"]
  end
```
