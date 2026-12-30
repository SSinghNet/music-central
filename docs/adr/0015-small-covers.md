# 15. Small covers

## Status

Accepted, 2026-12-29. Changes the decision in ADR 6 to store one copy of each image, for covers only. Changed 2026-12-30: a cover that cannot be made smaller is kept as a failure, see ADR 18.

## Context

On 2026-12-29 the 25 covers of one page of releases were 9.5 MB in total, shown at about 160 to 270 pixels. In a throttled test, copies of 640 pixels cut the time for page 2 from 7.2 to 2.5 seconds. The owner approved storing them that day.

## Decision

- A cover also gets a JPEG of at most 640 pixels on its longest side, made in the same step as the full one. It follows the same rules as every other image in ADR 6.
- A cover whose full copy is already 640 pixels or less has no second copy.
- Releases and lists return the address of the small copy next to the full one. Without a small copy, it is the address of the full one.
- Both copies are deleted together.
- Covers stored before this get their small copy from the image loop, one at a time and after new covers. It is made from our own stored copy, not from outside sources. Covers still to do have a due time in the database, so a restart continues where it stopped.
- If storage does not answer, this work waits a minute, and the cover that failed is tried again after 15 minutes. A cover whose stored file is missing or unusable is listed as a failure and tried again only when an admin asks.
- Unused memory is given back before and after reading an image of over 5 million pixels. With 25-megapixel images added during the work on old covers, `music-central` went past its 768 MB limit in some test runs and was stopped. With this it stayed under 670 MB.
- Artist photos and profile pictures still have one copy.

## Consequences

- A small copy is about 105 KB on average, next to about 310 KB for the full one, measured on 150 covers.
- A small copy of an old cover is made from a JPEG and not from the original, so it has been compressed twice.
