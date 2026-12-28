package store

import (
	"testing"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
)

func TestEveryArtistTypeKeepsItsName(t *testing.T) {
	for number, want := range metadatav1.ArtistType_name {
		if got := ArtistType(ArtistTypeName(metadatav1.ArtistType(number))).String(); got != want {
			t.Errorf("%s became %s", want, got)
		}
	}
}
