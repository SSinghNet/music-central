package database_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
)

func TestMigrationsGoUpDownAndUpAgain(t *testing.T) {
	pool := databasetest.Open(t, "")
	provider, err := database.Migrations(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	var tables int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("tables left = %d, err = %v", tables, err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestScrapeJobsMigrationKeepsOtherDataWhenUndone(t *testing.T) {
	pool := databasetest.Open(t, "")
	provider, err := database.Migrations(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	if _, err := provider.UpTo(t.Context(), 4); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO pending_items (id, kind, status, retry_count) VALUES (gen_random_uuid(), 'unmatched_release', 'escalated', 3)`); err != nil {
		t.Fatal(err)
	}
	before := databasetest.Snapshot(t, pool, "pending_items")["pending_items"]
	for range 2 {
		if _, err := provider.UpTo(t.Context(), 5); err != nil {
			t.Fatal(err)
		}
		if jobs := databasetest.Count(t, pool, "scrape_jobs"); jobs != 0 {
			t.Errorf("jobs = %d", jobs)
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO scrape_jobs (id, status, pages, published, errors, error, sources, finished_at) VALUES ('job', 'failed', 1, 0, 0, '', '[]', now())`); err != nil {
			t.Fatal(err)
		}
		if _, err := provider.DownTo(t.Context(), 4); err != nil {
			t.Fatal(err)
		}
	}
	if after := databasetest.Snapshot(t, pool, "pending_items")["pending_items"]; after != before {
		t.Errorf("pending items changed from %s to %s", before, after)
	}
}

func TestFailuresMigrationTriesDroppedImagesAgain(t *testing.T) {
	pool := databasetest.Open(t, "")
	provider, err := database.Migrations(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	if _, err := provider.UpTo(t.Context(), 16); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO artists (id, musicbrainz_id, name, image_source_url, image_key) VALUES
			(gen_random_uuid(), gen_random_uuid(), 'dropped', 'https://example.com', ''),
			(gen_random_uuid(), gen_random_uuid(), 'has a photo', 'https://example.com', 'key'),
			(gen_random_uuid(), gen_random_uuid(), 'has no photo', '', '');
		INSERT INTO releases (id, release_group_id, title, type, cover_art_url) VALUES
			('00000000-0000-0000-0000-000000000001', gen_random_uuid(), 'missing', 'album', 'https://example.com'),
			('00000000-0000-0000-0000-000000000002', gen_random_uuid(), 'found', 'album', 'https://example.com');
		INSERT INTO pending_items (id, kind, status, release_id) VALUES
			(gen_random_uuid(), 'missing_cover', 'escalated', '00000000-0000-0000-0000-000000000001'),
			(gen_random_uuid(), 'missing_cover', 'resolved', '00000000-0000-0000-0000-000000000002');
		INSERT INTO covers (id, release_id, source, object_key, small_key) VALUES
			(gen_random_uuid(), '00000000-0000-0000-0000-000000000001', 'admin', 'a', NULL),
			(gen_random_uuid(), '00000000-0000-0000-0000-000000000002', 'admin', 'b', 'c')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := provider.UpTo(t.Context(), 17); err != nil {
			t.Fatal(err)
		}
		var photos, addresses, covers string
		if err := pool.QueryRow(t.Context(), `
			SELECT (SELECT string_agg(name, ',') FROM artists WHERE image_due_at IS NOT NULL),
			       (SELECT string_agg(title, ',') FROM releases WHERE cover_art_url <> ''),
			       (SELECT string_agg(object_key, ',') FROM covers WHERE small_due_at IS NOT NULL)`).Scan(&photos, &addresses, &covers); err != nil {
			t.Fatal(err)
		}
		if photos != "dropped" || addresses != "found" || covers != "a" {
			t.Errorf("photos = %s, addresses = %s, covers = %s", photos, addresses, covers)
		}
		if _, err := provider.DownTo(t.Context(), 16); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUndoingTheFailuresMigrationQueuesFailedLookupsAgain(t *testing.T) {
	pool := databasetest.Open(t, "")
	provider, err := database.Migrations(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	if _, err := provider.UpTo(t.Context(), 17); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO artists (id, musicbrainz_id, name, details_due_at) VALUES
			('00000000-0000-0000-0000-000000000001', gen_random_uuid(), 'failed', NULL), (gen_random_uuid(), gen_random_uuid(), 'done', NULL);
		INSERT INTO releases (id, release_group_id, title, type, record_labels_due_at) VALUES
			('00000000-0000-0000-0000-000000000002', gen_random_uuid(), 'failed', 'album', NULL), (gen_random_uuid(), gen_random_uuid(), 'done', 'album', NULL);
		INSERT INTO record_labels (id, musicbrainz_id, name, details_due_at) VALUES
			('00000000-0000-0000-0000-000000000003', gen_random_uuid(), 'failed', NULL), (gen_random_uuid(), gen_random_uuid(), 'done', NULL);
		INSERT INTO queue_failures (queue, artist_id, release_id, record_label_id, error) VALUES
			('artist_details', '00000000-0000-0000-0000-000000000001', NULL, NULL, 'x'),
			('release_labels', NULL, '00000000-0000-0000-0000-000000000002', NULL, 'x'),
			('label_details', NULL, NULL, '00000000-0000-0000-0000-000000000003', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(t.Context(), 16); err != nil {
		t.Fatal(err)
	}
	var artists, releases, labels string
	if err := pool.QueryRow(t.Context(), `
		SELECT coalesce((SELECT string_agg(name, ',') FROM artists WHERE details_due_at <= now()), ''),
		       coalesce((SELECT string_agg(title, ',') FROM releases WHERE record_labels_due_at <= now()), ''),
		       coalesce((SELECT string_agg(name, ',') FROM record_labels WHERE details_due_at <= now()), '')`).Scan(&artists, &releases, &labels); err != nil {
		t.Fatal(err)
	}
	if artists != "failed" || releases != "failed" || labels != "failed" {
		t.Errorf("due artists = %q, releases = %q, labels = %q", artists, releases, labels)
	}
}

func TestConcurrentStartsMigrateOnce(t *testing.T) {
	pool := databasetest.Open(t, "")
	results := make(chan error, 3)
	for range 3 {
		go func() { results <- database.Migrate(t.Context(), pool) }()
	}
	for range 3 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func TestSchemaRejectsBadData(t *testing.T) {
	pool := databasetest.Open(t, "")
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	const setUp = `
		INSERT INTO releases (id, release_group_id, title, type) VALUES
			('00000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000001', 'Original', 'album');
		INSERT INTO releases (id, release_group_id, edition_id, title, type) VALUES
			('00000000-0000-0000-0000-000000000002', '10000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000001', 'Deluxe', 'album');
		INSERT INTO releases (id, release_group_id, recording_id, title, type) VALUES
			('00000000-0000-0000-0000-000000000003', '10000000-0000-0000-0000-000000000001', '30000000-0000-0000-0000-000000000001', 'Song', 'track');
		INSERT INTO users (id, username, display_name, password_hash) VALUES ('40000000-0000-0000-0000-000000000001', 'sam', 'Sam', 'x');
		INSERT INTO reviews (id, user_id, release_id, score) VALUES
			(gen_random_uuid(), '40000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001', 100);
		INSERT INTO tags (id, name) VALUES (gen_random_uuid(), 'Jazz');
		INSERT INTO covers (id, release_id, source, object_key, shown) VALUES
			(gen_random_uuid(), '00000000-0000-0000-0000-000000000001', 'admin', 'a', true),
			(gen_random_uuid(), '00000000-0000-0000-0000-000000000001', 'admin', 'b', false);`
	if _, err := pool.Exec(t.Context(), setUp, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct{ statement, constraint string }{
		"same release group twice":             {`INSERT INTO releases (id, release_group_id, title, type) VALUES (gen_random_uuid(), '10000000-0000-0000-0000-000000000001', 'x', 'album')`, "releases_edition_key"},
		"same edition twice":                   {`INSERT INTO releases (id, release_group_id, edition_id, title, type) VALUES (gen_random_uuid(), '10000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000001', 'x', 'album')`, "releases_edition_key"},
		"same recording through another album": {`INSERT INTO releases (id, release_group_id, recording_id, title, type) VALUES (gen_random_uuid(), gen_random_uuid(), '30000000-0000-0000-0000-000000000001', 'x', 'track')`, "releases_recording_key"},
		"track without a recording":            {`INSERT INTO releases (id, release_group_id, title, type) VALUES (gen_random_uuid(), gen_random_uuid(), 'x', 'track')`, "releases_check"},
		"impossible date":                      {`UPDATE releases SET release_date = '1997-13'`, "partial_date_check"},
		"second review of a release":           {`INSERT INTO reviews (id, user_id, release_id, score) VALUES (gen_random_uuid(), '40000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001', 5)`, "reviews_user_id_release_id_key"},
		"score above 100":                      {`UPDATE reviews SET score = 101`, "reviews_score_check"},
		"score below 0":                        {`UPDATE reviews SET score = -1`, "reviews_score_check"},
		"tag differing only in case":           {`INSERT INTO tags (id, name) VALUES (gen_random_uuid(), 'jAZZ')`, "tags_name_key"},
		"username differing only in case":      {`INSERT INTO users (id, username, display_name, password_hash) VALUES (gen_random_uuid(), 'SAM', 'x', 'x')`, "users_username_key"},
		"second shown cover":                   {`UPDATE covers SET shown = true`, "covers_shown_key"},
		"retrying without a retry time":        {`INSERT INTO pending_items (id, kind, status) VALUES (gen_random_uuid(), 'missing_cover', 'retrying')`, "pending_items_check"},
		"started job with an end":              {`INSERT INTO scrape_jobs (id, status, pages, published, errors, error, sources, started_at, finished_at) VALUES ('job', 'started', 1, 0, 0, '', '[]', now(), now())`, "scrape_jobs_check"},
		"finished job without an end":          {`INSERT INTO scrape_jobs (id, status, pages, published, errors, error, sources, started_at) VALUES ('job', 'completed', 1, 0, 0, '', '[]', now())`, "scrape_jobs_check"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pool.Exec(t.Context(), test.statement)
			if err == nil || !strings.Contains(err.Error(), test.constraint) {
				t.Errorf("err = %v, want %s", err, test.constraint)
			}
		})
	}
}

func TestRematchQueriesKeepLegacyRowsAndAdminCovers(t *testing.T) {
	pool := databasetest.Open(t, "")
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	var wrong, covered, right uuid.UUID
	for _, id := range []*uuid.UUID{&wrong, &covered, &right} {
		*id = uuid.New()
		if _, err := pool.Exec(t.Context(), `INSERT INTO releases (id, release_group_id, title, type) VALUES ($1, gen_random_uuid(), 'x', 'album')`, *id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO legacy_albums (legacy_id, release_id) VALUES (412, $1)`, wrong); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO covers (id, release_id, source, object_key, small_key) VALUES
		(gen_random_uuid(), $1, 'cover_art_archive', 'a', 'a-small'), (gen_random_uuid(), $2, 'admin', 'b', NULL)`, wrong, covered); err != nil {
		t.Fatal(err)
	}
	queries := db.New(pool)
	if err := queries.MoveLegacyAlbums(t.Context(), db.MoveLegacyAlbumsParams{FromReleaseID: &wrong, ToReleaseID: &right}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{wrong, covered} {
		if err := queries.PutReleaseCoversUnused(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	if got := databasetest.Count(t, pool, "unused_images"); got != 2 {
		t.Errorf("%d unused images, want both copies of the replaced cover", got)
	}
	for id, kept := range map[uuid.UUID]bool{wrong: false, covered: true} {
		if err := queries.DeleteReleaseWithoutAdminCovers(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		if exists, err := queries.ReleaseExists(t.Context(), id); err != nil || exists != kept {
			t.Errorf("exists = %v, want %v, err = %v", exists, kept, err)
		}
	}
	var legacy uuid.UUID
	if err := pool.QueryRow(t.Context(), `SELECT release_id FROM legacy_albums WHERE legacy_id = 412`).Scan(&legacy); err != nil || legacy != right {
		t.Errorf("legacy album is on %v, err = %v", legacy, err)
	}
}

func TestDeadlockedTransactionsAreRunAgain(t *testing.T) {
	pool := databasetest.Open(t, "")
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	artists := []uuid.UUID{uuid.New(), uuid.New()}
	for _, id := range artists {
		if _, err := db.New(pool).UpsertArtist(t.Context(), db.UpsertArtistParams{ID: id, MusicbrainzID: id, Name: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	var holding sync.WaitGroup
	holding.Add(2)
	results := make(chan error, 2)
	var runs atomic.Int32
	for i := range 2 {
		go func() {
			first := true
			results <- database.InTransaction(t.Context(), pool, func(q *db.Queries) error {
				runs.Add(1)
				for step, id := range []uuid.UUID{artists[i], artists[1-i]} {
					if _, err := q.UpsertArtist(t.Context(), db.UpsertArtistParams{ID: id, MusicbrainzID: id, Name: "x"}); err != nil {
						return err
					}
					if step == 0 && first {
						first = false
						holding.Done()
						holding.Wait()
					}
				}
				return nil
			})
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if runs.Load() != 3 {
		t.Errorf("runs = %d", runs.Load())
	}
}

func TestPoolLeavesRoomForSlowRequests(t *testing.T) {
	address := databasetest.URL(t)
	separator := "?"
	if strings.Contains(address, "?") {
		separator = "&"
	}
	for url, enough := range map[string]func(int32) bool{
		address:                                  func(most int32) bool { return most >= 16 },
		address + separator + "pool_max_conns=3": func(most int32) bool { return most == 3 },
	} {
		pool, err := database.Open(t.Context(), url)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		if most := pool.Config().MaxConns; !enough(most) {
			t.Errorf("most connections = %d", most)
		}
		var plans, jit string
		if err := pool.QueryRow(t.Context(), `SELECT current_setting('plan_cache_mode'), current_setting('jit')`).Scan(&plans, &jit); err != nil || plans != "force_custom_plan" || jit != "off" {
			t.Errorf("plans = %q, jit = %q, err = %v", plans, jit, err)
		}
	}
}

type explainer struct {
	*pgxpool.Pool
	plan string
}

func (e *explainer) Query(ctx context.Context, query string, args ...any) (pgx.Rows, error) {
	rows, err := e.Pool.Query(ctx, "EXPLAIN "+query, args...)
	if err != nil {
		return nil, err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	e.plan = strings.Join(lines, "\n")
	return nil, errExplained
}

func (e *explainer) QueryRow(ctx context.Context, query string, args ...any) pgx.Row {
	_, err := e.Query(ctx, query, args...)
	return failedRow{err}
}

type failedRow struct{ err error }

func (r failedRow) Scan(...any) error { return r.err }

var errExplained = errors.New("explained")

func TestCommonQueriesUseIndexes(t *testing.T) {
	pool := databasetest.Open(t, "")
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO artists (id, musicbrainz_id, name) SELECT gen_random_uuid(), gen_random_uuid(), md5(n::text) FROM generate_series(1, 20000) AS n;
		INSERT INTO releases (id, release_group_id, title, type, release_date)
			SELECT gen_random_uuid(), gen_random_uuid(), md5(n::text), 'album', to_char(1900 + n % 100, 'FM0000') FROM generate_series(1, 20000) AS n;
		INSERT INTO release_artists (release_id, position, artist_id, name)
			SELECT release.id, 1, artist.id, artist.name
			FROM (SELECT id, row_number() OVER () AS n FROM releases) AS release
			JOIN (SELECT id, name, row_number() OVER () AS n FROM artists) AS artist ON artist.n = release.n;
		INSERT INTO new_music (id, event_id, release_id, source, link, publish_date)
			SELECT gen_random_uuid(), id::text, id, 'Pitchfork', '', now() - random() * interval '1 year' FROM releases;
		INSERT INTO users (id, username, display_name, password_hash) VALUES (gen_random_uuid(), 'sam', 'Sam', 'x');
		INSERT INTO reviews (id, user_id, release_id, score, text_markdown) SELECT gen_random_uuid(), users.id, releases.id, 50, repeat('x', 1000) FROM users, releases;`,
		pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "VACUUM ANALYZE"); err != nil {
		t.Fatal(err)
	}
	explained := &explainer{Pool: pool}
	queries, id := db.New(explained), uuid.New()
	list := func(change func(*db.ListReleaseIDsParams)) error {
		params := db.ListReleaseIDsParams{Types: []string{}, RowLimit: 26}
		change(&params)
		_, err := queries.ListReleaseIDs(t.Context(), params)
		return err
	}
	for name, test := range map[string]struct {
		index string
		run   func() error
	}{
		"newest releases":   {"releases_newest_idx", func() error { return list(func(p *db.ListReleaseIDsParams) { p.Sort = "newest" }) }},
		"oldest releases":   {"releases_release_date_idx", func() error { return list(func(p *db.ListReleaseIDsParams) { p.Sort = "oldest" }) }},
		"releases by title": {"releases_title_idx", func() error { return list(func(p *db.ListReleaseIDsParams) { p.Sort = "title" }) }},
		"added releases":    {"releases_created_idx", func() error { return list(func(p *db.ListReleaseIDsParams) { p.Sort = "recently_added" }) }},
		"best releases":     {"reviews_release_score_idx", func() error { return list(func(p *db.ListReleaseIDsParams) { p.Sort = "highest_score" }) }},
		"artist's releases": {"release_artists_artist_idx", func() error { return list(func(p *db.ListReleaseIDsParams) { p.Sort, p.ArtistID = "newest", &id }) }},
		"tag's releases":    {"release_tags", func() error { return list(func(p *db.ListReleaseIDsParams) { p.Sort, p.TagID = "newest", &id }) }},
		"by MusicBrainz ID": {"releases_edition_idx", func() error {
			return list(func(p *db.ListReleaseIDsParams) { p.Sort, p.MusicbrainzID = "newest", &id })
		}},
		"release search": {"releases_title_search_idx", func() error {
			_, err := queries.SearchReleaseIDs(t.Context(), db.SearchReleaseIDsParams{Patterns: []string{"%love%", "%me%"}, Query: "love me", RowLimit: 26})
			return err
		}},
		"artist search": {"artists_name_search_idx", func() error {
			_, err := queries.SearchArtistIDs(t.Context(), db.SearchArtistIDsParams{Patterns: []string{"%love%"}, Query: "love", RowLimit: 26})
			return err
		}},
		"new music": {"new_music_publish_date_idx", func() error {
			_, err := queries.ListNewMusic(t.Context(), db.ListNewMusicParams{Sources: []string{}, SpecialLabels: []string{}, Types: []string{}, RowLimit: 26})
			return err
		}},
		"release's new music": {"new_music_release_idx", func() error { _, err := queries.ReleaseNewMusic(t.Context(), id); return err }},
		"new music sources":   {"new_music_source_idx", func() error { _, err := queries.NewMusicSourceCounts(t.Context()); return err }},
	} {
		t.Run(name, func(t *testing.T) {
			if err := test.run(); !errors.Is(err, errExplained) {
				t.Fatal(err)
			}
			if !strings.Contains(explained.plan, test.index) || strings.Contains(explained.plan, "Seq Scan on releases") {
				t.Errorf("plan without %s:\n%s", test.index, explained.plan)
			}
		})
	}
}
