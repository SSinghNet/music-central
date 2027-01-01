# 14. Limits for signed-in users

## Status

Accepted, 2026-12-29. Changed 2026-12-31: an upload address takes one file.

## Context

Changing a password asks for the current one, and nothing limited wrong guesses there. Someone using another person's open session could guess it without end. Any user could also ask for any number of upload addresses, each for a file of up to 20 MB that stays for over an hour if it is not used.

## Decision

- A user gets 10 attempts in 15 minutes to change their password, as many as for logging in. An attempt is counted before the current password is checked, so parallel guesses cannot pass the limit. A new password that is not allowed is not counted.
- These attempts are counted apart from failed logins, so guessing in an open session does not stop the owner from logging in.
- A changed or reset password clears the count.
- A user gets 20 upload addresses an hour, which is at most 400 MB. Admins have no limit, so they can add many covers.
- An upload address takes one file. Without this, it could be used any number of times until it expired, and storage with versioning, as on AWS, keeps every file sent. The address is signed with the header `If-None-Match: *`, which has to be sent with the file.
- Both are counted for each user from the first attempt, in one table in Postgres. A refused call gets 429 with the time left.

## Consequences

- Someone using another person's open session can stop them from changing the password for 15 minutes at a time. The owner can still log in and end that session.
- An upload address counts even if nothing is sent to it.
- If a file arrives but the answer is lost, sending it again gets 412, and a new address is needed.
- The storage must support `If-None-Match` for uploads, and its rule for browsers must allow the header.
- Failed logins are also limited by address since ADR 17. These two limits are not.
