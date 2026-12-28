package ingest

import (
	"fmt"
	"testing"
)

func TestDatesTheAPICannotReturnAreMalformed(t *testing.T) {
	for date, usable := range map[string]bool{
		"2026-12-27T08:00:00Z":      true,
		"9999-12-31T23:59:59-05:00": false,
		"0000-06-01T00:00:00Z":      false,
		"0001-01-01T00:00:00+01:00": false,
	} {
		release := fmt.Sprintf(`{"id":"a","name":"n","artists":["b"],"release_type":"album","publish_date":%q}`, date)
		if _, err := decode(TopicReleases, "a", []byte(release)); (err == nil) != usable {
			t.Errorf("release dated %s: %v", date, err)
		}
		album := fmt.Sprintf(`{"legacy_id":1,"name":"n","artists":["b"],"created_at":%q,"updated_at":%q}`, date, date)
		if _, err := decode(TopicLegacyAlbums, "1", []byte(album)); (err == nil) != usable {
			t.Errorf("album dated %s: %v", date, err)
		}
	}
}

func TestAKeyThatPostgresCannotStoreDoesNotBlockThePartition(t *testing.T) {
	h := start(t)
	withoutID := scraped(map[string]any{"id": ""})
	h.consume(TopicReleases, "event-\xff", withoutID)
	if item := h.pendingItem(); !item.Malformed || item.Status != "escalated" || item.MessageKey != "event-?" {
		t.Errorf("item = %+v", item)
	}
	h.consume(TopicReleases, "event-1", withoutID)
	h.counts(map[string]int{"new_music": 1})
}
