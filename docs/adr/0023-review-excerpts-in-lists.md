# 23. Lists send the start of a review

## Status

Accepted, 2027-01-01.

## Context

A review can have 50,000 characters, and a page of a list up to 100 reviews. Such a page was 20 MB, and a few requests at once could use up the server's memory. The owner decided to cut the text in lists to what the cards show. A card of `music-web` shows 3 lines. In the widest card 3 lines hold about 300 characters of English prose, and at most about 700 of the narrowest character.

## Decision

- Lists of reviews, the admin's list and the highest and lowest reviews in the statistics send the first 1,000 characters of the Markdown text. `text_cut` is true when there is more. The rest above 700 is room for markup, which is not shown.
- The text is cut in the query, so the server never loads the rest.
- `GetReview` and `PutReview` send the full text.
- `ListMyReleaseStates` cuts only when it is asked for more than one release. For one release it sends the full text, because the edit form of `music-web` takes its text from there. An older web app, such as an open tab, does not know `text_cut` and would save the cut text over the review.

## Consequences

- A page of 100 reviews has at most 100,000 characters of review text.
- A client has to load a review with `GetReview` before it shows or edits the full text of one from a list.
- A text that starts with long link addresses can fill less than 3 lines on a card, and a cut can leave markup open.
