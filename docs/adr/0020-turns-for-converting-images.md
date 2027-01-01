# 20. Turns for converting images

## Status

Accepted, 2026-12-31. Adds to ADR 6, which converts one image at a time.

## Context

An uploaded file was read into memory first and then waited for its conversion. Every waiting request held a file of up to 20 MB, so the memory `music-central` needed grew with their number. Requests also waited in the order they came, so one user with several images could make another user's picture fail after 30 seconds.

## Decision

- An upload is read from storage only when it is its turn to be converted. Nothing else is converted while it is read. The image is held in a buffer of its own size.
- Each user has one image in the queue at a time. Their other images wait behind it, so everyone else waits for at most one image of each other user.
- An image from an address given by an admin takes the admin's turn first, but is fetched before it waits for the conversion, because a slow server could otherwise hold up everyone for 25 seconds.
- Images copied in the background have no user and wait only for the conversion.

## Consequences

- The memory needed no longer grows with the number of waiting uploads. One large image alone can still need most of the 768 MB.
- Images one user sends side by side are converted one after another. Those that do not get their turn within the 30 seconds of a request fail with 503.
- If storage is slow, reading an upload can hold up every other image for up to the 30 seconds of a request.
- Two users with very slow images can still make a third one wait too long.
- The turns are kept in memory, so each running server has its own.
