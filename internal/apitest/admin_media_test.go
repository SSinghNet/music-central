package apitest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func medium(position any, tracks ...object) object {
	return object{"media": object{"values": []object{{"position": position, "tracks": tracks}}}}
}

func TestAdminEditsTracks(t *testing.T) {
	a := startAdmin(t, nil)
	path := "releases/" + a.Release("loveless")
	before := a.release(a.Release("loveless"))
	stored := items(before, "release.media.0.tracks")
	if len(stored) < 3 {
		t.Fatalf("too few tracks: %d", len(stored))
	}
	var reversed []object
	for _, track := range slices.Backward(stored) {
		reversed = append(reversed, object{"position": track.Get("position")})
	}
	last := len(stored) - 1
	reversed[0]["title"], reversed[0]["duration"] = " Renamed ", "61.5s"
	reversed[1]["duration"] = "0s"
	got := items(a.do(200, "PATCH", path, medium(before.Get("release.media.0.position"), reversed...)), "release.media.0.tracks")
	equal(t, "tracks", len(got), len(stored))
	for i, track := range got {
		old := stored[last-i]
		equal(t, "position", track.Get("position"), stored[i].Get("position"))
		equal(t, "number", track.Get("number"), stored[i].Get("number"))
		equal(t, "recording", track.Get("recording_id"), old.Get("recording_id"))
		equal(t, "artists", track.Get("artist_credits"), old.Get("artist_credits"))
		if i > 0 {
			equal(t, "title", track.Get("title"), old.Get("title"))
		}
		if i > 1 {
			equal(t, "duration", track.Get("duration"), old.Get("duration"))
		}
	}
	equal(t, "new title", got[0].Text("title"), "Renamed")
	equal(t, "new duration", got[0].Text("duration"), "61.500s")
	equal(t, "cleared duration", got[1].Get("duration"), nil)

	saved := a.release(a.Release("loveless")).Raw
	first, one := stored[0].Get("position"), before.Get("release.media.0.position")
	all := func() []object {
		var tracks []object
		for _, track := range stored {
			tracks = append(tracks, object{"position": track.Get("position")})
		}
		return tracks
	}
	long, short := all(), all()
	long[0]["title"], short[0]["duration"] = strings.Repeat("a", 501), "-1s"
	twice := medium(one, all()...)
	twice["media"] = object{"values": []object{{"position": one, "tracks": all()}, {"position": one, "tracks": all()}}}
	for field, body := range map[string]object{
		"media.values[0].tracks":             medium(one, object{"position": first}),
		"media.values[0].position":           medium(99, all()...),
		"media.values[1].position":           twice,
		"media.values[0].tracks[0].title":    medium(one, long...),
		"media.values[0].tracks[0].duration": medium(one, short...),
	} {
		body["title"] = "Not saved"
		a.ExpectError(invalidArgument, field, "PATCH", "/v1/admin/"+path, a.token, body)
	}
	repeated := all()
	repeated[1] = repeated[0]
	a.ExpectError(invalidArgument, "media.values[0].tracks", "PATCH", "/v1/admin/"+path, a.token, medium(one, repeated...))
	if after := a.release(a.Release("loveless")).Raw; !adminSameJSON(t, saved, after) {
		t.Errorf("release changed to %s", after)
	}
}

func TestAdminEditsAReleaseDuration(t *testing.T) {
	a := startAdmin(t, nil)
	for _, release := range []string{"archangel", "loveless"} {
		path := "releases/" + a.Release(release)
		equal(t, "duration", a.do(200, "PATCH", path, object{"duration": "200.25s"}).Text("release.duration"), "200.250s")
		equal(t, "duration after another change", a.do(200, "PATCH", path, object{"title": "x"}).Text("release.duration"), "200.250s")
		equal(t, "cleared duration", a.do(200, "PATCH", path, object{"duration": "0s"}).Get("release.duration"), nil)
		for _, wrong := range []string{"-1s", "0.0001s"} {
			a.ExpectError(invalidArgument, "duration", "PATCH", "/v1/admin/"+path, a.token, object{"duration": wrong})
		}
		a.do(400, "PATCH", path, object{"duration": fmt.Sprint("9", strings.Repeat("9", 30), "s")})
	}
}
