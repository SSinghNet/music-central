# music-central

Go service that owns the music catalog, reviews and lists. Nothing is built yet.

The design is in `docs/music-central.md` in the parent `music-platform` repo. Read it before building or changing anything here. The proto and generated code are in the `music-contracts` repo, in `music.central.v1`.

This repo is public. Never commit passwords, keys or tokens.

## Comments and decisions

- Write no comments in code. This includes doc comments, TODOs and commented-out code. The only exceptions are functional directives such as `//go:build` and generated markers such as `// indirect` in `go.mod`.
- Use names and tests to make code clear. Check Go code with `grep -rnE '(^|[[:space:]])//|/\*' --include='*.go' .`, which should print nothing but directives.
- Record why a decision was made in `docs/adr/NNNN-title.md`, with Status, Context, Decision and Consequences. Write one only for a real decision.
- Never invent a reason. If the reason is not in the code, history or an ADR, ask.
- Read the relevant ADRs before changing behaviour they cover.
