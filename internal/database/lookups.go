package database

import "strings"

var lookups = map[string]bool{
	"ActiveUserIsAdmin":   true,
	"ArtistExists":        true,
	"ArtistLinks":         true,
	"ArtistsByID":         true,
	"CountListItems":      true,
	"CountListened":       true,
	"GetArtist":           true,
	"GetRelease":          true,
	"GetUser":             true,
	"ListCoverKeys":       true,
	"ListExists":          true,
	"ListenedAt":          true,
	"ListsByID":           true,
	"OneReleaseTags":      true,
	"OtherEditionIDs":     true,
	"RecordLabelDetails":  true,
	"RecordLabelLinks":    true,
	"RecordLabelParents":  true,
	"RecordLabelsByID":    true,
	"ReleaseCredits":      true,
	"ReleaseExists":       true,
	"ReleaseLinks":        true,
	"ReleaseListItems":    true,
	"ReleaseMedia":        true,
	"ReleaseNewMusic":     true,
	"ReleaseRecordLabels": true,
	"ReleaseSummaries":    true,
	"ReleaseTags":         true,
	"ReleaseTrackCredits": true,
	"ReleaseTracks":       true,
	"ResolveRecordLabel":  true,
	"ReviewExcerpts":      true,
	"ReviewsByID":         true,
	"SpotifyLink":         true,
	"TagExists":           true,
	"TagsByID":            true,
	"UserExists":          true,
	"UserReleaseReviews":  true,
	"UsersByID":           true,
}

func queryName(query string) string {
	named, found := strings.CutPrefix(query, "-- name: ")
	if !found {
		return ""
	}
	name, _, _ := strings.Cut(named, " ")
	return name
}
