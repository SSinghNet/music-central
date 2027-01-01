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

After 20 failed logins, an address is blocked from logging in until 15 minutes after the first failure. This cannot be lifted by hand. After 100 failed logins from any addresses, a username is blocked in the same way. An admin can lift the block of a username with `DELETE /v1/admin/users/{id}/login-block`, and setting a new password lifts it too. If the only admin is blocked, use `reset-password` below. See ADR 17.

A signed-in user gets 10 tries at the current password in 15 minutes when changing it, and 20 uploads an hour. Admins have no upload limit. See ADR 14.

`server healthcheck` asks a running server for `/healthz` and fails if it is not healthy. The image has no shell, so Docker Compose uses this.

`server reset-password <username>` sets a new password for an account, for example when the only admin lost theirs. It reads the password from standard input, needs only `DATABASE_URL`, signs the account out everywhere and lifts the block of its username. With Docker Compose, from the folder of `docker-compose.yml`:

```sh
IFS= read -rs PASSWORD
printf '%s' "$PASSWORD" | docker compose exec -T central /app reset-password admin
unset PASSWORD
```

Access tokens issued before the reset keep working for up to 15 minutes. If the server does not start, use `docker compose run --rm -T central reset-password admin` instead of `docker compose exec -T central /app reset-password admin`.

An internal error, also one from a panic, answers with the message `internal error` and an ID, such as `internal error JQSRRKE4`. Search the log for the ID to find the method, the duration and the cause. Calls that are stopped after 30 seconds are logged too.

| Variable | Purpose |
| --- | --- |
| `DATABASE_URL` | Postgres. Required. Up to 16 connections are used, or one per CPU core if that is more. `pool_max_conns` in the address changes that. Lookups by ID use up to half as many on top, so 24 in total by default. See ADR 19 |
| `JWT_SECRET` | Signs access tokens. Required, at least 32 characters. The default in `docker-compose.yml` is public, so it is refused unless `INSECURE_COOKIES` is `true` |
| `INSECURE_COOKIES` | `true` leaves `Secure` out of the refresh token cookie. For local use over plain HTTP |
| `WEB_ORIGIN` | The address of the web app, such as `https://music.example.com`, if it is not served from the same address as the API. Only this one may call the API from a browser. Both must share a parent domain, or the browser does not send the sign-in cookie |
| `TRUSTED_PROXIES` | How many proxies are in front of the HTTP port, to find the client's address in `X-Forwarded-For`. Defaults to 0. If it is wrong, all clients can share one login limit, or a client can avoid it. See ADR 17 |
| `ADMIN_USERNAME`, `ADMIN_PASSWORD` | Creates the admin account if there is none. Ignored after that, so a new `ADMIN_PASSWORD` changes nothing |
| `METADATA_ADDRESS` | gRPC `host:port` of `music-metadata`. Defaults to `localhost:9090` |
| `KAFKA_BROKERS` | Comma-separated brokers to consume `releases`, `legacy-albums` and `scrape-jobs` from. If unset, ingestion is off |
| `LEGACY_REVIEWER` | Username that owns the reviews in `legacy-albums`. Without it, albums with a score stay pending |
| `SPOTIFY_CLIENT_ID`, `SPOTIFY_CLIENT_SECRET`, `SPOTIFY_REDIRECT_URI` | A Spotify developer app, to show users their plays. If the ID and secret are unset, Spotify is off. The redirect address is a page of the web app that sends `code` and `state` to `/v1/me/spotify/link/complete` |
| `S3_BUCKET`, `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY` | Where images are stored. If the bucket is unset, images are off |
| `S3_ENDPOINT`, `S3_REGION` | For S3-compatible storage other than AWS. The region defaults to `us-east-1` |
| `S3_UPLOAD_ENDPOINT` | The endpoint as browsers and apps reach it, if it differs from `S3_ENDPOINT` |
| `IMAGES_URL` | Public address of the bucket, or of a CDN in front of it. Required with `S3_BUCKET` |
| `S3_SET_UP_BUCKET` | `true` creates the bucket at startup, makes `images/` public and allows uploads from any site. For local use |

A bucket set up by hand must let anyone read `images/`, but not `uploads/`, and its CORS rules must allow `PUT` with the `Content-Type` header from the web app. The key needs to read, write and delete objects and to list the bucket. Without listing, AWS reports a missing upload as an outage.

Images are converted one at a time. A hostile file can use several hundred MB of memory, so leave room for that.

## Sign in

`POST /v1/auth/login` returns an access token and a refresh token. `POST /v1/auth/refresh` exchanges the refresh token for new ones, and `POST /v1/auth/logout` ends the session. Both take `refresh_token` in the body.

The web app sends `refresh_token_in_cookie: true` when it logs in. The refresh token is then in an `HttpOnly` cookie, and `refresh_token` in the response is empty. Refresh and logout use the cookie when the body has no token. These calls need `Content-Type: application/json`, so send `{}` as the body of refresh and logout. Run one refresh at a time, because using an old token ends the session. See ADR 7.

## Upload an image

1. `POST /v1/uploads` with the `content_type` (JPEG, PNG, WebP or GIF) and `size_bytes`, up to 20 MB.
2. `PUT` the file to `upload_url` within 15 minutes, with the returned `headers`. The address takes one file, and a second one gets 412.
3. Send the `upload_id` to `PUT /v1/me/picture`, `POST /v1/admin/releases/{id}/covers` or `PUT /v1/admin/artists/{id}/image`.

## Edit tracks

`PATCH /v1/admin/releases/{id}` takes `media`, with one entry for each medium to change. An entry lists every track of its medium once, by its present `position`. The order of the list becomes the order of the tracks. `title` and `duration` are optional, and a duration of `0s` clears it.

```json
{"media": {"values": [{"position": 1, "tracks": [{"position": 2, "title": "Now first"}, {"position": 1, "duration": "185s"}]}]}}
```

Positions and printed numbers, such as `A1`, stay in place, and the tracks move between them.

## Failed background work

`GET /v1/admin/ingest` counts what is done, waiting, retrying and failed in each background queue. `GET /v1/admin/queue-failures?kind=BACKGROUND_QUEUE_KIND_ARTIST_PHOTOS` lists the failures of one queue with their errors. `POST /v1/admin/queue-failures/retry` tries them again, with the `kind` and either up to 100 `ids` or `"all": true`. Failed covers are pending items, so they are also on the pending list. See ADR 18.

## Test data

This adds 28 real releases, users, reviews and lists to an empty database. Every user gets the password in `SEED_PASSWORD`. The users are `admin`, `avery`, `blake`, `casey`, `drew` and `robin`, who is disabled.

```sh
SEED_PASSWORD='choose-a-password' go run ./cmd/seed
```

The release data comes from MusicBrainz and is CC0.
