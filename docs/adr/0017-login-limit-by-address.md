# 17. Limit failed logins by address

## Status

Accepted, 2026-12-30. Changes the number of attempts in ADR 4. Changed 2026-12-31: the block of a username can also be lifted on the server.

## Context

ADR 4 limits logins by username only. Anyone could block a username with 10 wrong passwords, and one password tried across many usernames was not limited. The address was left out because hosting was not chosen. Now it is: one proxy in front of the API, which replaces any `X-Forwarded-For` a client sends with the client's address.

## Decision

- An address gets 20 failed logins in 15 minutes, for all usernames together. Further logins from it get 429, even with the right password.
- The address is checked first. An attempt it refuses is not counted for the username, so one address cannot block a username.
- A username gets 100 attempts in 15 minutes instead of 10. This still limits guesses spread over many addresses.
- An attempt is counted before the password is checked, and taken back after a successful login. The earlier failures of that address stay, so logging in to one account does not allow more guesses at others.
- `TRUSTED_PROXIES` is the number of proxies in front of the server. The address is taken that many places from the end of `X-Forwarded-For`, so what a client writes there itself is ignored.
- An IPv6 address counts as its /64 network, because one client usually has all of it.

## Consequences

- Blocking a username now takes at least 5 addresses. An admin can still lift that block, and so can the `reset-password` command on the server, which works without a session.
- People behind one shared address share its 20 failures. An admin cannot lift the block of an address, which ends by itself after at most 15 minutes.
- If `TRUSTED_PROXIES` is too low, all clients share the address of a proxy, and 20 failures stop everyone from logging in. If it is too high, a client can choose its own address.
- Calls made directly over gRPC have no address and are limited only by username. That port must stay private.
- Addresses are in the database for 15 minutes, and after that until a later login removes them. Backups can contain them.
