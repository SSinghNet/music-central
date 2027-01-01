# 13. Search columns and query plans

## Status

Accepted, 2026-12-27. Lookups by ID reuse their plans since ADR 19. Changed 2026-12-31: punctuation around words is ignored, and artists without a credit are left out.

## Context

An audit measured the API against 50,000 releases, 480,000 tracks and 80,000 artists. A search took about 460 ms, a page of the newest releases 98 ms and of the highest scored 574 ms. Search removed the accents of every title and name on each request. The lists sorted every release to return 25. Every 5 seconds, looking for an artist without details read every artist credited only on tracks, which took 120 ms.

## Decision

- `title_search`, `name_search` and `sort_search` are generated columns with the text as search compares it. Trigram indexes from the `pg_trgm` extension find any part of a word. The longest word of a query picks the candidates, and the others filter them.
- Dashes, brackets, quotes and punctuation such as `:` and `,` at the ends of a word in a query are ignored, so "Artist - Title" finds the release. Symbols that names are made of, such as `+` and `÷`, are kept. If no word of two or more characters is left, the words are searched as typed, so "!!!" is found.
- Search leaves out artists without a credit on a release or track.
- The lists read one page from an index and count separately. Their filters are in one common table expression, so the page and the count cannot differ.
- Connections use `plan_cache_mode = force_custom_plan`, because one query serves every combination of filters, and only a plan for the actual values can use the right index. They also turn `jit` off, because it added 30 to 330 ms to the queries measured.
- `artists.credited` marks artists credited on a release, and is set when the credit is saved. Only they are looked up.

## Consequences

- With the same data, a search takes about 30 ms, a page of the newest releases 15 ms and of the highest scored 195 ms. Looking for an artist takes under 1 ms.
- Punctuation inside a word still counts: "acdc" does not find "AC/DC".
- A search for one or two letters cannot use the trigram indexes. One letter takes about 550 ms, instead of 920 ms.
- If a new Postgres version changes the rules of `unaccent`, the generated columns keep the old text until they are written again.
- An artist stays marked after the last credit is removed. The lookup still checks for a credit.
