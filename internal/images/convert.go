package images

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"runtime/debug"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/SSinghNet/music-central/internal/api"
)

const (
	MaxBytes      = 20 << 20
	maxPixels     = 25_000_000
	largePixels   = 5_000_000
	maxSide       = 65_535
	longestSide   = 1200
	smallSide     = 640
	storedQuality = 92
	storedType    = "image/jpeg"
	convertTime   = 15 * time.Second
)

var (
	ErrNotAnImage = errors.New("the file is not a JPEG, PNG, WebP or GIF image")
	errTooSlow    = errors.New("the image takes too long to read")
	converting    = api.NewSlots(1)
)

type cancellableReader struct {
	ctx  context.Context
	data io.Reader
}

func (r cancellableReader) Read(into []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.data.Read(into)
}

type pictures struct{ full, small []byte }

func convert(ctx context.Context, data []byte, withSmall bool) (pictures, error) {
	return inTime(ctx, func(ctx context.Context) (converted pictures, err error) {
		scaled, err := decodeScaled(ctx, data)
		if err != nil {
			return pictures{}, err
		}
		if converted.full, err = encode(scaled); err != nil || !withSmall {
			return converted, err
		}
		converted.small, err = shrink(scaled)
		return converted, err
	})
}

func convertToSmall(ctx context.Context, data []byte) ([]byte, error) {
	converted, err := inTime(ctx, func(ctx context.Context) (pictures, error) {
		stored, err := decodeScaled(ctx, data)
		if err != nil {
			return pictures{}, err
		}
		small, err := shrink(stored)
		return pictures{small: small}, err
	})
	return converted.small, err
}

func whenFree[T any](ctx context.Context, work func() (T, error)) (T, error) {
	release, err := converting.Take(ctx)
	if err != nil {
		var nothing T
		return nothing, err
	}
	defer release()
	return work()
}

func inTime(ctx context.Context, work func(context.Context) (pictures, error)) (pictures, error) {
	limited, cancel := context.WithTimeout(ctx, convertTime)
	defer cancel()
	converted, err := work(limited)
	switch {
	case ctx.Err() != nil:
		return pictures{}, ctx.Err()
	case err != nil && limited.Err() != nil:
		return pictures{}, &RejectedError{errTooSlow}
	case err != nil:
		return pictures{}, &RejectedError{err}
	}
	return converted, nil
}

func decodeScaled(ctx context.Context, data []byte) (scaled *image.RGBA, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			log.Printf("images: a decoder panicked: %v", cause)
			scaled, err = nil, ErrNotAnImage
		}
	}()
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 {
		return nil, ErrNotAnImage
	}
	if int64(config.Width)*int64(config.Height) > maxPixels {
		return nil, fmt.Errorf("the image has over %d million pixels", maxPixels/1_000_000)
	}
	if max(config.Width, config.Height) > maxSide {
		return nil, fmt.Errorf("the image has a side over %d pixels", maxSide)
	}
	large := config.Width*config.Height > largePixels
	if large {
		debug.FreeOSMemory()
	}
	source, _, err := image.Decode(cancellableReader{ctx, bytes.NewReader(data)})
	if err != nil {
		return nil, ErrNotAnImage
	}
	if large {
		debug.FreeOSMemory()
	}
	scaled = scale(source, longestSide)
	if format == "jpeg" {
		scaled = upright(scaled, orientation(data))
	}
	return scaled, nil
}

func shrink(full *image.RGBA) ([]byte, error) {
	if max(full.Bounds().Dx(), full.Bounds().Dy()) <= smallSide {
		return nil, nil
	}
	return encode(scale(full, smallSide))
}

func scale(source image.Image, longest int) *image.RGBA {
	width, height := fit(source.Bounds().Dx(), source.Bounds().Dy(), longest)
	scaled := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(scaled, scaled.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	if scaled.Bounds().Size() == source.Bounds().Size() {
		draw.Draw(scaled, scaled.Bounds(), source, source.Bounds().Min, draw.Over)
		return scaled
	}
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), source, source.Bounds(), draw.Over, nil)
	return scaled
}

func encode(picture image.Image) ([]byte, error) {
	var out bytes.Buffer
	if err := jpeg.Encode(&out, picture, &jpeg.Options{Quality: storedQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func fit(width, height, most int) (int, int) {
	longest := max(width, height)
	if longest <= most {
		return width, height
	}
	return max(1, width*most/longest), max(1, height*most/longest)
}
