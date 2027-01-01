# 5. Show Spotify plays without storing them

## Status

Accepted, 2026-12-27. Changed 2026-12-31: refreshes of access tokens are limited. Changed 2027-01-01, by the owner's decision: disabling a user deletes their link.

## Context

The owner wants to see recent and current Spotify plays on the site, to make it easy to find something to review or mark as listened to. Spotify's developer terms forbid storing its content indefinitely and require deleting a user's data after they disconnect. Its API has a small shared quota.

## Decision

- Plays are fetched when the user looks, and kept in memory for at most 30 seconds. They are never written to the database or logged.
- Only the link is stored. Its tokens are encrypted with a key derived from `JWT_SECRET`, and deleted when the user unlinks, when Spotify rejects the refresh token, or when an admin disables the user. A user who is enabled again has to link again.
- The server holds the client secret and uses the authorization code flow. The `state` value is signed for the signed-in user and lasts 10 minutes, so a link cannot be completed by another user.
- At most 4 access tokens are refreshed at once. A token that is still valid does not wait for them. A refresh keeps the link locked and a database connection in use while Spotify answers, so a slow Spotify would otherwise take every connection.
- After a 429, no more calls are made to that endpoint until the time Spotify gives has passed.
- A release is added to the catalog only when the user picks it, and its data comes from MusicBrainz. Listened marks are set by hand.

## Consequences

- Only the last 50 plays can be shown.
- Changing `JWT_SECRET` ends every link, and users have to link again. They also have to about every 6 months, when Spotify's refresh tokens expire.
- Any signed-in user with a linked account can add releases to the shared catalog.
