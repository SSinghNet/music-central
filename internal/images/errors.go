package images

import (
	"errors"
	"log"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
)

var ErrNotSetUp = status.Error(codes.Unimplemented, "image storage is not set up on this server")

func Explain(field string, err error) error {
	var rejected *RejectedError
	if errors.As(err, &rejected) {
		return api.Invalid(field, "cannot be used: %v", rejected.Cause)
	}
	var temporary *TemporaryError
	if errors.As(err, &temporary) {
		log.Printf("images: %v", err)
		return status.Error(codes.Unavailable, "the image could not be fetched or stored, try again later")
	}
	return err
}
