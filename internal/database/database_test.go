package database_test

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

func TestSpotifyLinksOfDisabledUsersAreDeleted(t *testing.T) {
	pool := databasetest.Open(t, "")
	provider, err := database.Migrations(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(t.Context(), 18); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		WITH added AS (
			INSERT INTO users (id, username, display_name, password_hash, disabled)
			SELECT uuidv7(), name, name, 'x', name = 'gone' FROM unnest(ARRAY['gone', 'here']) AS name
			RETURNING id
		)
		INSERT INTO spotify_links (user_id, id, access_token, access_token_expires_at, refresh_token) SELECT id, id, '', now(), '' FROM added`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	var left string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(username, ',') FROM spotify_links JOIN users ON users.id = user_id`).Scan(&left); err != nil || left != "here" {
		t.Errorf("links left = %q, err = %v", left, err)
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
	for url, enough := range map[string]func(main, lookups int32) bool{
		address:                                  func(main, lookups int32) bool { return main >= 16 && lookups == main/2 },
		address + separator + "pool_max_conns=6": func(main, lookups int32) bool { return main == 6 && lookups == 3 },
		address + separator + "pool_max_conns=1": func(main, lookups int32) bool { return main == 1 && lookups == 1 },
	} {
		pool, err := database.Open(t.Context(), url)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		if main, lookups := pool.Config().MaxConns, pool.Lookups().Config().MaxConns; !enough(main, lookups) {
			t.Errorf("most connections = %d and %d for lookups", main, lookups)
		}
		for mode, connections := range map[string]*pgxpool.Pool{"force_custom_plan": pool.Pool, "force_generic_plan": pool.Lookups()} {
			var plans, jit string
			if err := connections.QueryRow(t.Context(), `SELECT current_setting('plan_cache_mode'), current_setting('jit')`).Scan(&plans, &jit); err != nil || plans != mode || jit != "off" {
				t.Errorf("plans = %q, want %q, jit = %q, err = %v", plans, mode, jit, err)
			}
		}
	}
}

func TestPlanModeInTheAddressWins(t *testing.T) {
	address := databasetest.URL(t)
	separator := "?"
	if strings.Contains(address, "?") {
		separator = "&"
	}
	pool, err := database.Open(t.Context(), address+separator+"plan_cache_mode=auto")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, connections := range []*pgxpool.Pool{pool.Pool, pool.Lookups()} {
		var plans string
		if err := connections.QueryRow(t.Context(), `SELECT current_setting('plan_cache_mode')`).Scan(&plans); err != nil || plans != "auto" {
			t.Errorf("plans = %q, err = %v", plans, err)
		}
	}
}

type recorder struct{ query string }

func (r *recorder) Exec(_ context.Context, query string, _ ...any) (pgconn.CommandTag, error) {
	r.query = query
	return pgconn.CommandTag{}, errExplained
}

func (r *recorder) Query(_ context.Context, query string, _ ...any) (pgx.Rows, error) {
	r.query = query
	return nil, errExplained
}

func (r *recorder) QueryRow(_ context.Context, query string, _ ...any) pgx.Row {
	r.query = query
	return failedRow{errExplained}
}

func lookupQueries(t *testing.T) map[string]string {
	t.Helper()
	queries := map[string]string{}
	for _, name := range database.LookupNames() {
		recorded := &recorder{}
		method := reflect.ValueOf(db.New(recorded)).MethodByName(name)
		if !method.IsValid() {
			t.Errorf("lookup %s is not a query", name)
			continue
		}
		arguments := []reflect.Value{reflect.ValueOf(t.Context())}
		for i := 1; i < method.Type().NumIn(); i++ {
			arguments = append(arguments, reflect.Zero(method.Type().In(i)))
		}
		method.Call(arguments)
		queries[name] = recorded.query
	}
	return queries
}

func TestLookupsHaveNoFiltersOrPages(t *testing.T) {
	varying := regexp.MustCompile(`(?i)\blimit\b|\boffset\b|\blike\b|\bcardinality\(|\$\d+(::\w+(\[\])?)? is null|case when \$`)
	for name, query := range lookupQueries(t) {
		if found := varying.FindString(query); found != "" {
			t.Errorf("%s has %q, so it needs a plan for its values", name, found)
		}
	}
}

func TestLookupsReusePlansAndOtherQueriesDoNot(t *testing.T) {
	pool := databasetest.Open(t, "")
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	address := pool.Config().ConnString()
	separator := "?"
	if strings.Contains(address, "?") {
		separator = "&"
	}
	single, err := database.Open(t.Context(), address+separator+"pool_max_conns=1")
	if err != nil {
		t.Fatal(err)
	}
	defer single.Close()
	queries, ids := db.New(single), []uuid.UUID{uuid.New()}
	for range 7 {
		for _, run := range []func() error{
			func() error {
				_, err := queries.ListReleaseIDs(t.Context(), db.ListReleaseIDsParams{Types: []string{}, Sort: "newest", RowLimit: 1})
				return err
			},
			func() error {
				_, err := queries.ListNewMusic(t.Context(), db.ListNewMusicParams{Sources: []string{}, SpecialLabels: []string{}, Types: []string{}, RowLimit: 1})
				return err
			},
			func() error {
				_, err := queries.SearchReleaseIDs(t.Context(), db.SearchReleaseIDsParams{Patterns: []string{"%love%"}, Query: "love", RowLimit: 1})
				return err
			},
			func() error {
				_, err := queries.SearchArtistIDs(t.Context(), db.SearchArtistIDsParams{Patterns: []string{"%love%"}, Query: "love", RowLimit: 1})
				return err
			},
			func() error {
				_, err := queries.ListUserReviews(t.Context(), db.ListUserReviewsParams{UserID: ids[0], RowLimit: 1})
				return err
			},
			func() error { _, err := queries.ReleaseSummaries(t.Context(), ids); return err },
			func() error { _, err := queries.ReleaseExists(t.Context(), ids[0]); return err },
		} {
			if err := run(); err != nil {
				t.Fatal(err)
			}
		}
	}
	for connections, want := range map[*pgxpool.Pool]map[string][2]int64{
		single.Pool: {
			"ListReleaseIDs": {0, 7}, "ListNewMusic": {0, 7}, "SearchReleaseIDs": {0, 7}, "SearchArtistIDs": {0, 7}, "ListUserReviews": {0, 7},
		},
		single.Lookups(): {"ReleaseSummaries": {7, 0}, "ReleaseExists": {7, 0}},
	} {
		rows, err := connections.Query(t.Context(), `SELECT substring(statement FROM '^-- name: (\w+)'), generic_plans, custom_plans FROM pg_prepared_statements WHERE statement LIKE '-- name: %'`)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][2]int64{}
		var name string
		var reused, custom int64
		if _, err := pgx.ForEachRow(rows, []any{&name, &reused, &custom}, func() error {
			got[name] = [2]int64{reused, custom}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got, want) {
			t.Errorf("reused and custom plans = %v, want %v", got, want)
		}
	}
}

func TestReusedPlansSurviveMigrations(t *testing.T) {
	pool := databasetest.Open(t, "")
	provider, err := database.Migrations(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	if _, err := provider.UpTo(t.Context(), 16); err != nil {
		t.Fatal(err)
	}
	queries, id := db.New(pool), uuid.New()
	if _, err := pool.Exec(t.Context(), `INSERT INTO releases (id, release_group_id, title, type) VALUES ($1, gen_random_uuid(), 'x', 'album')`, id); err != nil {
		t.Fatal(err)
	}
	for _, migrate := range []func() error{
		func() error { return nil },
		func() error { _, err := provider.UpTo(t.Context(), 17); return err },
		func() error { _, err := provider.DownTo(t.Context(), 16); return err },
	} {
		if err := migrate(); err != nil {
			t.Fatal(err)
		}
		if release, err := queries.GetRelease(t.Context(), id); err != nil || release.Title != "x" {
			t.Errorf("title = %q, err = %v", release.Title, err)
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
		INSERT INTO users (id, username, display_name, password_hash) SELECT gen_random_uuid(), n::text, 'Sam', 'x' FROM generate_series(1, 20000) AS n;
		CREATE TEMP TABLE pairs AS
			SELECT release.id AS release_id, person.id AS user_id, release.n
			FROM (SELECT id, row_number() OVER () AS n FROM releases) AS release
			JOIN (SELECT id, row_number() OVER () AS n FROM users) AS person ON person.n = release.n;
		INSERT INTO reviews (id, user_id, release_id, score, text_markdown) SELECT gen_random_uuid(), user_id, release_id, 50, repeat('x', 1000) FROM pairs;
		CREATE TEMP TABLE fewer AS SELECT * FROM pairs WHERE n <= 5000;
		INSERT INTO listened (user_id, release_id) SELECT user_id, release_id FROM fewer;
		INSERT INTO to_listen (user_id, release_id) SELECT user_id, release_id FROM fewer;
		INSERT INTO login_attempts (username, attempts, expires_at) SELECT username, 1, now() FROM users LIMIT 5000;
		INSERT INTO spotify_links (user_id, id, access_token, access_token_expires_at, refresh_token) SELECT user_id, user_id, '', now(), '' FROM fewer;
		INSERT INTO lists (id, user_id, name) SELECT release_id, user_id, 'x' FROM fewer;
		INSERT INTO list_items (id, list_id, release_id, position) SELECT gen_random_uuid(), release_id, release_id, 1 FROM fewer;
		INSERT INTO covers (id, release_id, source, object_key, shown) SELECT gen_random_uuid(), release_id, 'admin', n::text, true FROM fewer;
		INSERT INTO tags (id, name) SELECT release_id, n::text FROM fewer;
		INSERT INTO release_tags (release_id, tag_id, source) SELECT release_id, release_id, 'manual' FROM fewer;
		INSERT INTO record_labels (id, musicbrainz_id, name) SELECT release_id, release_id, n::text FROM fewer;
		INSERT INTO release_record_labels (release_id, position, record_label_id) SELECT release_id, 1, release_id FROM fewer;
		INSERT INTO record_label_links (record_label_id, position, type, url) SELECT release_id, 1, '', '' FROM fewer;
		INSERT INTO record_label_parents (record_label_id, position, musicbrainz_id, name) SELECT release_id, 1, release_id, 'x' FROM fewer;
		INSERT INTO release_links (release_id, position, type, url) SELECT release_id, 1, '', '' FROM fewer;
		INSERT INTO media (release_id, position) SELECT release_id, 1 FROM fewer;
		INSERT INTO tracks (release_id, medium_position, position, title) SELECT release_id, 1, 1, 'x' FROM fewer;
		INSERT INTO track_artists (release_id, medium_position, track_position, position, artist_id, name)
			SELECT release_id, 1, 1, 1, artist_id, name FROM release_artists WHERE release_id IN (SELECT release_id FROM fewer);
		INSERT INTO artist_links (artist_id, position, type, url) SELECT id, 1, '', '' FROM artists LIMIT 5000;`,
		pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "VACUUM ANALYZE"); err != nil {
		t.Fatal(err)
	}
	explained := &explainer{Pool: pool.Pool}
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
		"chart": {"releases_release_date_idx", func() error {
			_, err := queries.Chart(t.Context(), db.ChartParams{Year: "1997", RowLimit: 26})
			return err
		}},
		"new music": {"new_music_publish_date_idx", func() error {
			_, err := queries.ListNewMusic(t.Context(), db.ListNewMusicParams{Sources: []string{}, SpecialLabels: []string{}, Types: []string{}, RowLimit: 26})
			return err
		}},
		"recent reviews": {"reviews_created_idx", func() error {
			_, err := queries.ListRecentReviews(t.Context(), db.ListRecentReviewsParams{RowLimit: 26})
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
	conn, err := pool.Lookups().Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	for name, query := range lookupQueries(t) {
		t.Run(name, func(t *testing.T) {
			results, err := conn.Conn().PgConn().Exec(t.Context(), "EXPLAIN (GENERIC_PLAN) "+query).ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			var lines []string
			for _, row := range results[0].Rows {
				lines = append(lines, string(row[0]))
			}
			if plan := strings.Join(lines, "\n"); strings.Contains(plan, "Seq Scan") || !strings.Contains(plan, "Index") {
				t.Errorf("plan reads a whole table:\n%s", plan)
			}
		})
	}
}
