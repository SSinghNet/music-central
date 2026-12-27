package ingest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
)

func TestInjectedTextInMessagesIsStoredAsText(t *testing.T) {
	h := start(t)
	for i, injection := range []string{`' OR '1'='1`, `'); DELETE FROM new_music; --`, `\'; DROP TABLE releases CASCADE; --`, `$1`, `' || pg_sleep(5) || '`} {
		h.consume(TopicReleases, "key", scraped(map[string]any{
			"id": fmt.Sprint(i, injection), "name": injection, "artists": []string{injection}, "source": injection, "link": injection, "special": injection,
		}))
		h.consume(TopicLegacyAlbums, fmt.Sprint(1000+i), legacy(map[string]any{"legacy_id": 1000 + i, "name": injection, "score": nil, "review": nil, "tags": []string{injection}}))
		h.consume(TopicScrapeJobs, "key", scrapeJobMessage(map[string]any{
			"job_id": fmt.Sprint(i, injection), "error": injection, "sources": []map[string]any{{"source": injection, "error": injection}},
		}))
		encoded, err := json.Marshal(injection)
		if err != nil {
			t.Fatal(err)
		}
		saved := databasetest.Snapshot(t, h.pool, "new_music", "tags", "scrape_jobs")
		if strings.Count(saved["new_music"], ": "+string(encoded)) != 3 || !strings.Contains(saved["tags"], ": "+string(encoded)) || strings.Count(saved["scrape_jobs"], ": "+string(encoded)) != 3 {
			t.Errorf("%s was not stored as text: %v", injection, saved)
		}
		h.counts(map[string]int{"new_music": i + 1, "legacy_albums": i + 1, "scrape_jobs": i + 1, "releases": 1, "pending_items": 0})
	}
}
