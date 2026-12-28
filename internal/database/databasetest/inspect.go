package databasetest

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PendingItem struct {
	ID         uuid.UUID
	Kind       string
	Status     string
	Topic      string
	MessageKey string
	Payload    string
	Malformed  bool
	ReleaseID  *uuid.UUID
	RetryCount int32
	Attempts   []string
}

func PendingItems(t testing.TB, pool *pgxpool.Pool) []PendingItem {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
		SELECT id, kind, status, topic, message_key, coalesce(payload::text, ''), malformed, release_id, retry_count,
		       ARRAY(SELECT error FROM pending_attempts WHERE pending_item_id = pending_items.id ORDER BY attempted_at)
		FROM pending_items ORDER BY created_at, id`)
	if err != nil {
		t.Fatal(err)
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PendingItem])
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func Snapshot(t testing.TB, pool *pgxpool.Pool, tables ...string) map[string]string {
	t.Helper()
	contents := map[string]string{}
	for _, table := range tables {
		var rows string
		if err := pool.QueryRow(t.Context(), "SELECT coalesce(string_agg(to_jsonb(r)::text, E'\n' ORDER BY to_jsonb(r)::text), '') FROM "+pgx.Identifier{table}.Sanitize()+" r").Scan(&rows); err != nil {
			t.Fatal(err)
		}
		contents[table] = rows
	}
	return contents
}

func Count(t testing.TB, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM "+pgx.Identifier{table}.Sanitize()).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func ExpireLoginAttempts(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE login_attempts SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
}

func ExpireRefreshTokens(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE refresh_tokens SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
}

func AddReviews(t testing.TB, pool *pgxpool.Pool, userID uuid.UUID, count, textLength int) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		WITH added AS (
			INSERT INTO releases (id, release_group_id, title, type, release_date)
			SELECT uuidv7(), gen_random_uuid(), 'Generated ' || n, 'album', (1960 + n % 60)::text FROM generate_series(1, $2::integer) AS n
			RETURNING id
		)
		INSERT INTO reviews (id, user_id, release_id, score, text_markdown, created_at)
		SELECT uuidv7(), $1, id, 50, repeat('a', $3::integer), now() - (row_number() OVER () / 3) * interval '1 hour' FROM added`, userID, count, textLength); err != nil {
		t.Fatal(err)
	}
}

func AddExpiredRefreshToken(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO refresh_tokens (token_hash, user_id, session_id, expires_at, used_at)
		SELECT 'expired', user_id, session_id, now() - interval '1 day', now() - interval '30 days' FROM refresh_tokens LIMIT 1`); err != nil {
		t.Fatal(err)
	}
}
