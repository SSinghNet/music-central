# 11. Put the session ID in the access token

## Status

Accepted, 2026-12-27.

## Context

Users can list their sessions, end one, and end all others. The server has to know which session a request belongs to. The refresh token would tell, but the web app's is in a cookie that is sent only to `/v1/auth` (ADR 7).

## Decision

- The access token has the session ID in its `sid` claim. The ID is not a secret: it cannot be used to sign in or refresh, and it is shown only to its own user.
- A token without the claim still works, but cannot end the other sessions. Such tokens were issued before this change and last 15 minutes.
- The time a session began is read from its ID, a version 7 UUID made at login. It was last used when it last got a refresh token.

## Consequences

- An ended session cannot refresh. Its access token works until it expires, for at most 15 minutes, as after a logout.
- The device and address of a session are not stored, so the list has only times.
