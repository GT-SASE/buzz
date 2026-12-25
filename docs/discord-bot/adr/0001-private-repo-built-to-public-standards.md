# 1. Built to public standards, now public

Status: Accepted. Updated on 2026-11-11: the repository is now public. The pre-push hook and CI scan are in place.

## Decision

Keep the repository public. Never put secrets, real Discord IDs or member names in code, fixtures, docs or pull requests, and commit with a GitHub noreply address. Gitleaks checks for secrets before a push and in CI, over the whole history. Any hit in CI means rotating that secret at once.

Past: the repository was private while the bot was unproven. It followed the same rules then, because publishing it would publish its history.

## Why

On GitHub Free, rulesets, push protection, CodeQL and private vulnerability reporting cost nothing only on a public repository.

## Consequences

- Anyone can read and copy the code, its history, its pull requests and its Actions logs. A missed name or ID cannot be taken back, so review matters as much as the scans.
- The hook can be skipped, and CI sees a secret only after it has reached GitHub. So removing a secret is not enough: [rotate it](../SECURITY.md#if-a-secret-leaks).
- GitHub's protections are settings on GitHub, not files here. Check there whether they are on.
