## What this changes

<!-- One or two sentences. What a future officer needs to know, not a diff summary. -->

## Why

<!-- The problem or request behind it. Link the issue if there is one. -->

## Checklist

- [ ] `bun run check` passes locally (lint, typecheck, format, tests)
- [ ] Schema changes are a new goose migration under `sites/backend/db/migrations/` (and `packages/auth/src/tables.ts` still matches, if an Auth.js table changed)
- [ ] No secret, member email, or check-in code appears in the diff, a log line, or a screenshot
- [ ] Member-facing queries still exclude `checkInCode`: anyone holding it can check in
- [ ] New or changed behaviour has a test

## How it was verified

<!-- What you actually ran or clicked. "CI is green" on its own is not a test plan
     for anything touching check-in, points, or the roster. -->
