# 4. Limit failed logins by username

## Status

Accepted, 2026-12-27. ADR 17 raises the limit to 100 attempts and adds a limit by address.

## Context

Nothing stopped someone from guessing passwords without end. Hosting is not chosen, so it is not known whether the client's address can be trusted. Behind a proxy, every client could appear to have the same one.

## Decision

- A username gets 10 login attempts in 15 minutes, counted from the first. Further ones get 429, even with the right password, with the time left in the error details.
- An attempt is counted before the password is checked, so parallel guesses cannot pass the limit.
- A successful login, a password change or a password reset clears the count.
- Names without an account are counted too, so the limit does not reveal which accounts exist.
- Counts are in Postgres, so they survive a restart and are shared by all instances.

## Consequences

- Someone can block another user from logging in by failing on purpose. Open sessions keep working, and an admin can lift the block.
- One password tried across many usernames is not limited. A limit by address can be added once hosting is chosen.
