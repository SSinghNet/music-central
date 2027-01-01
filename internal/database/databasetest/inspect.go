package databasetest

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SSinghNet/music-central/internal/database"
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

func PendingItems(t testing.TB, pool *database.Pool) []PendingItem {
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

func Snapshot(t testing.TB, pool *database.Pool, tables ...string) map[string]string {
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

func Count(t testing.TB, pool *database.Pool, table string) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM "+pgx.Identifier{table}.Sanitize()).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func ExpireLoginAttempts(t testing.TB, pool *database.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE login_attempts SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
}

func ExpireLoginAddressAttempts(t testing.TB, pool *database.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE login_address_attempts SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
}

func ExpireUserAttempts(t testing.TB, pool *database.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE user_attempts SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
}

func ExpireRefreshTokens(t testing.TB, pool *database.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE refresh_tokens SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
}

func ForgetSmallCovers(t testing.TB, pool *database.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE covers SET small_key = NULL, small_due_at = now()"); err != nil {
		t.Fatal(err)
	}
}

func LoseCoverObjects(t testing.TB, pool *database.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE covers SET object_key = 'images/covers/lost-' || id"); err != nil {
		t.Fatal(err)
	}
}

func AddExpiredRefreshToken(t testing.TB, pool *database.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO refresh_tokens (token_hash, user_id, session_id, expires_at, used_at)
		SELECT 'expired', user_id, session_id, now() - interval '1 day', now() - interval '30 days' FROM refresh_tokens LIMIT 1`); err != nil {
		t.Fatal(err)
	}
}

func AddExpiredRefreshTokens(t testing.TB, pool *database.Pool, count int) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO refresh_tokens (token_hash, user_id, session_id, expires_at)
		SELECT convert_to('expired-' || number, 'UTF8'), user_id, session_id, now() - interval '1 day' FROM (SELECT * FROM refresh_tokens LIMIT 1), generate_series(1, $1) AS number`, count); err != nil {
		t.Fatal(err)
	}
}

func SetLabelLookups(t testing.TB, pool *database.Pool, due string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE releases SET record_labels_due_at = "+due); err != nil {
		t.Fatal(err)
	}
}

func SetCoverLookup(t testing.TB, pool *database.Pool, releaseID uuid.UUID, due string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE releases SET cover_due_at = "+due+" WHERE id = $1", releaseID); err != nil {
		t.Fatal(err)
	}
}

func ParkCover(t testing.TB, pool *database.Pool, releaseID uuid.UUID, status, due string) {
	t.Helper()
	SetCoverLookup(t, pool, releaseID, due)
	if _, err := pool.Exec(t.Context(), "INSERT INTO pending_items (id, kind, status, release_id, retry_count) VALUES ($1, 'missing_cover', $2, $3, 3)", uuid.New(), status, releaseID); err != nil {
		t.Fatal(err)
	}
}

func QueueFailures(t testing.TB, pool *database.Pool) map[string]string {
	t.Helper()
	rows, err := pool.Query(t.Context(), "SELECT queue, error FROM queue_failures")
	if err != nil {
		t.Fatal(err)
	}
	failures := map[string]string{}
	var queue, message string
	if _, err := pgx.ForEachRow(rows, []any{&queue, &message}, func() error {
		failures[queue] = message
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return failures
}

func DeleteReleases(t testing.TB, pool *database.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "DELETE FROM releases"); err != nil {
		t.Fatal(err)
	}
}

func FinishQueues(t testing.TB, pool *database.Pool, releaseID uuid.UUID) {
	t.Helper()
	for _, statement := range []string{
		"UPDATE artists SET details_due_at = NULL, image_source_url = 'https://example.com/photo', image_key = '', image_due_at = NULL WHERE $1::uuid IS NOT NULL",
		"UPDATE releases SET record_labels_due_at = NULL, record_labels_edited = false WHERE $1::uuid IS NOT NULL",
		"UPDATE releases SET missing_fields = '{description}', details_due_at = NULL WHERE id = $1",
		"UPDATE record_labels SET musicbrainz_id = gen_random_uuid(), details_due_at = NULL WHERE $1::uuid IS NOT NULL",
	} {
		if _, err := pool.Exec(t.Context(), statement, releaseID); err != nil {
			t.Fatal(err)
		}
	}
}

func LoseDescription(t testing.TB, pool *database.Pool, releaseID uuid.UUID) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE releases SET missing_fields = '{description}', description_text = '' WHERE id = $1", releaseID); err != nil {
		t.Fatal(err)
	}
}

func MakeReleaseDetailsDue(t testing.TB, pool *database.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), "UPDATE releases SET details_due_at = now() WHERE details_due_at IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
}

func FailReleases(t testing.TB, pool *database.Pool, code string) (repair func()) {
	t.Helper()
	execute := func(statement string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	execute("CREATE FUNCTION fail_release() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'broken' USING ERRCODE = '" + code + "'; END $$")
	execute("CREATE TRIGGER fail_release BEFORE INSERT ON releases FOR EACH ROW EXECUTE FUNCTION fail_release()")
	return func() { execute("DROP FUNCTION fail_release CASCADE") }
}

func ForgetCreditsAndLabels(t testing.TB, pool *database.Pool) {
	t.Helper()
	for _, table := range []string{"release_artists", "release_record_labels"} {
		if _, err := pool.Exec(t.Context(), "DELETE FROM "+table); err != nil {
			t.Fatal(err)
		}
	}
}
