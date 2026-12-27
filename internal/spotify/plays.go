package spotify

import (
	"context"
	"net/url"
	"regexp"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
)

var releaseDates = regexp.MustCompile(`^[1-9]\d{3}(-(0[1-9]|1[0-2])(-(0[1-9]|[12]\d|3[01]))?)?$`)

type links struct {
	Spotify string `json:"spotify"`
}

type artist struct {
	Name  string `json:"name"`
	Links links  `json:"external_urls"`
}

type track struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	DurationMS int64    `json:"duration_ms"`
	Links      links    `json:"external_urls"`
	Artists    []artist `json:"artists"`
	Album      struct {
		Name        string   `json:"name"`
		ReleaseDate string   `json:"release_date"`
		Links       links    `json:"external_urls"`
		Artists     []artist `json:"artists"`
		Images      []struct {
			URL string `json:"url"`
		} `json:"images"`
	} `json:"album"`
}

func (c *client) plays(ctx context.Context, accessToken string) (*pb.ListSpotifyPlaysResponse, error) {
	resp := &pb.ListSpotifyPlaysResponse{}
	var current struct {
		Playing    bool   `json:"is_playing"`
		ProgressMS int64  `json:"progress_ms"`
		Item       *track `json:"item"`
	}
	found, err := c.get(ctx, accessToken, "/v1/me/player/currently-playing", nil, &current)
	if err != nil {
		return nil, err
	}
	if found && current.Item != nil && current.Item.Type == "track" {
		resp.NowPlaying = &pb.SpotifyNowPlaying{Track: current.Item.message(), Playing: current.Playing, Progress: milliseconds(current.ProgressMS)}
	}
	var recent struct {
		Items []struct {
			Track    *track    `json:"track"`
			PlayedAt time.Time `json:"played_at"`
		} `json:"items"`
	}
	if _, err := c.get(ctx, accessToken, "/v1/me/player/recently-played", url.Values{"limit": {recentPlays}}, &recent); err != nil {
		return nil, err
	}
	for _, item := range recent.Items {
		if item.Track != nil {
			resp.Recent = append(resp.Recent, &pb.SpotifyPlay{Track: item.Track.message(), PlayedAt: timestamppb.New(item.PlayedAt)})
		}
	}
	return resp, nil
}

func (t *track) message() *pb.SpotifyTrack {
	album := &pb.SpotifyAlbum{Title: t.Album.Name, Url: t.Album.Links.Spotify, Artists: names(t.Album.Artists)}
	if releaseDates.MatchString(t.Album.ReleaseDate) {
		album.ReleaseDate = api.Date(t.Album.ReleaseDate)
	}
	if len(t.Album.Images) > 0 {
		album.CoverUrl = t.Album.Images[0].URL
	}
	return &pb.SpotifyTrack{Title: t.Name, Url: t.Links.Spotify, Artists: names(t.Artists), Duration: milliseconds(t.DurationMS), Album: album}
}

func names(artists []artist) []*pb.SpotifyName {
	var out []*pb.SpotifyName
	for _, a := range artists {
		out = append(out, &pb.SpotifyName{Name: a.Name, Url: a.Links.Spotify})
	}
	return out
}

func milliseconds(ms int64) *durationpb.Duration {
	return durationpb.New(time.Duration(ms) * time.Millisecond)
}
