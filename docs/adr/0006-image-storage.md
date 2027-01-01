# 6. How images are stored

## Status

Accepted, 2026-12-27. Covers also have a small copy since 2026-12-29, see ADR 15. Changed 2026-12-30: a photo that cannot be fetched is kept as a failure, see ADR 18. Changed 2026-12-31: a release whose last cover is deleted is listed as missing one. Since 2026-12-31 each user has one image in the queue at a time, see ADR 20.

## Context

Covers, artist photos and profile pictures are served from `music-central`'s own S3. The storage provider is not chosen. The owner wants one high quality copy of each image, and wants artist photos, whose licenses mostly require a credit. The Cover Art Archive has no cover yet for some new releases, and it and MusicBrainz are sometimes unavailable.

## Decision

- One copy of each image is stored, as a JPEG at most 1200 pixels on its longest side. Every image is encoded again, which also removes metadata such as where a photo was taken.
- Each image gets a new random key and never changes, so it can be cached forever.
- Any S3-compatible storage works. `images/` is public. `uploads/` is private and holds files until they are used.
- An object is listed in `unused_images` before it is stored, and taken off the list in the transaction that starts using it. A replaced or deleted image goes back on the list. Whatever stays on the list past its time is deleted.
- Images over 25 million pixels, 65,535 pixels on a side or 20 MB are refused. Scaling an image 1 pixel wide and 25 million high would take about 800 MB more. One image is converted at a time, for at most about 15 seconds, because a small file can be made to need a lot of memory and time.
- Images are copied by their own loop, so slow downloads do not hold up Kafka.
- A missing or unusable cover is retried 3 times, 5 minutes apart, and then escalated as `missing_cover`. Each of these tries asks `music-metadata` for the address again. An outage or a 429 does not count as a retry. The cover is tried again after 15 minutes, without a limit.
- When an admin deletes the last cover of a release, it is listed as an escalated `missing_cover`, so the deleted cover is not fetched again on its own. Retrying all failed covers leaves it out, because its `retry_count` is 0, and only retrying that one fetches it again. If its first lookup is still to come, that goes on as before.
- A 429 pauses only the kind of work that got it, so a limit on artist photos does not stop covers.
- An upload stays until its address has expired, so sending the file twice leaves nothing behind.
- The first cover of a release is shown. A cover copied later never replaces it. Only an admin changes which one is shown.
- An artist's credit is stored and returned with the photo. A photo that cannot be fetched is left out and listed as a failure.
- Images are fetched only from public addresses on ports 80 and 443, checked for every connection, so an address given by an admin cannot reach internal services.

## Consequences

- A cover that always fails with a server error is never escalated. It appears only in the log.
- The migration fetches every existing artist's details again, to get photos and credits. MusicBrainz allows about one request per second, so this takes a while.
- An image stays reachable for a short time after it is deleted, and longer in caches.
- Search results and other artist summaries have the photo without its credit. Apps must link them to the artist, where the credit is shown.
