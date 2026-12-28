# 7. Keep the web app's refresh token in a cookie

## Status

Accepted, 2026-12-27.

## Context

The web app is static files on Apache and has no server of its own. A refresh token lasts 30 days. If a script in the page can read it, a malicious script can steal it.

## Decision

- Login with `refresh_token_in_cookie` puts the refresh token in a cookie and leaves it out of the body. The cookie is `HttpOnly`, so scripts cannot read it, and is sent only to `/v1/auth`.
- Refresh and logout use the token in the body if there is one, and otherwise the cookie. They set or clear the cookie only when they used it.
- `SameSite=Strict` is the protection against cross-site request forgery. Browsers do not send the cookie with requests that another site starts.
- A call that sets or uses the cookie must have the `Content-Type` `application/json`, and gets 400 otherwise. A form cannot send that type, so another site cannot sign a browser in to an account of its own with a form, which `SameSite` does not stop. Calls with the token in the body are not checked, so existing clients keep working.
- The cookie is `Secure` unless `INSECURE_COOKIES` is `true`, for local use over plain HTTP.
- Refresh without any token is 401, so a browser without a session is told that it is not signed in. Logout without any token succeeds and does nothing.

## Consequences

- The web app and the API must share a parent domain, which browsers call same-site. Other sites under that domain are trusted too, because `SameSite` does not stop their requests.
- The web app keeps the access token in page memory, and refreshes when a page loads.
- One refresh at a time still applies. Two tabs that send the same cookie end the session.
- Mobile apps still send and receive the token in the body.
