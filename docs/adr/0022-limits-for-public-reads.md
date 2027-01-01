# 22. Limits for public reads

## Status

Accepted, 2027-01-01. Uses the address of ADR 17 and the turns of ADR 20.

## Context

Reading needs no account and had no limit. All requests share 16 database connections, so a few dozen slow searches from one visitor made every page slow for everyone. ADR 13 accepts that one search for one letter is slow, but says nothing about many at once.

The web app starts up to 7 reads when it opens a page, and 2 more for each release card the mouse rests on. A page has up to 48 cards, so one visitor can start 103 reads when the API is slow.

## Decision

- An address has 2 public reads running at a time. Up to 120 more wait, and further ones get 429.
- Over all addresses together, 1,000 reads may wait. Further ones that would have to wait get 503.
- This covers every `GET` the contract marks as public, so a new one is covered without more work. Signing in, refreshing and signing out are not limited by it, so they do not wait behind searches.
- Four searches run at a time, for all addresses together. A search that waits 5 seconds gets 503. One address can have only 2 of the 4.
- Words that repeat or are contained in another word are left out of a search, because they cannot change the result. Of the others, the 10 longest are used.
- The address is found as in ADR 17, and an IPv6 address counts as its /64 network. A request without an address, which only direct gRPC calls are, is not limited.
- The turns are only in memory. A request gives up its place when its client goes away.

## Consequences

- People behind one address share its 2 running and 120 waiting reads. One of them can use them all up.
- If `TRUSTED_PROXIES` is too low, all visitors share them.
- A search with more than 10 different words can find more than before.
- Many addresses together can still make reads slow, because each can run 2.
- While many addresses fill the searches or the 1,000 waiting places, other visitors get 503 for some searches, and for reads beyond the 2 their own address can run. Their first 2 reads are still answered.
- In a test with all 1,000 places taken by searches, `music-central` used about 150 MB of its 768 MB.
- The limits count for each running server.
