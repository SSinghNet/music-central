# music-central

Service that owns the music catalog, reviews and lists, and serves the REST API for the web and mobile apps.

The API contract is in [music-contracts](https://github.com/SSinghNet/music-contracts). The design is in [music-platform](https://github.com/SSinghNet/music-platform/blob/main/docs/music-central.md).

## Run

```sh
export DATABASE_URL='postgres://music:music@localhost:5432/music?sslmode=disable'
export JWT_SECRET="$(openssl rand -hex 32)"
go run ./cmd/server
```

HTTP listens on `PORT` (8082) and gRPC on `GRPC_PORT` (9091). Migrations run at startup. `GET /healthz` includes the database.

After 10 failed logins, a username is blocked from logging in until 15 minutes after the first failure. Setting a new password for the user lifts the block.

| Variable | Purpose |
| --- | --- |
| `DATABASE_URL` | Postgres. Required |
| `JWT_SECRET` | Signs access tokens. Required, at least 32 characters |
| `ADMIN_USERNAME`, `ADMIN_PASSWORD` | Creates the admin account if there is none |
| `METADATA_ADDRESS` | gRPC address of `music-metadata`. Defaults to `localhost:9090` |
| `KAFKA_BROKERS` | Comma-separated brokers to consume `releases` and `legacy-albums` from. If unset, ingestion is off |
| `LEGACY_REVIEWER` | Username that owns the reviews in `legacy-albums`. Without it, albums with a score stay pending |
| `SPOTIFY_CLIENT_ID`, `SPOTIFY_CLIENT_SECRET`, `SPOTIFY_REDIRECT_URI` | A Spotify developer app, to show users their plays. If the ID and secret are unset, Spotify is off. The redirect address is a page of the web app that sends `code` and `state` to `/v1/me/spotify/link/complete` |

## Test data

This adds 28 real releases, users, reviews and lists to an empty database. Every user gets the password in `SEED_PASSWORD`. The users are `admin`, `avery`, `blake`, `casey`, `drew` and `robin`, who is disabled.

```sh
SEED_PASSWORD='choose-a-password' go run ./cmd/seed
```

The release data comes from MusicBrainz and is CC0.
