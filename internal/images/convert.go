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
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	MaxBytes      = 20 << 20
	maxPixels     = 25_000_000
	maxSide       = 65_535
	longestSide   = 1200
	storedQuality = 92
	storedType    = "image/jpeg"
	convertTime   = 15 * time.Second
)

var (
	ErrNotAnImage = errors.New("the file is not a JPEG, PNG, WebP or GIF image")
	errTooSlow    = errors.New("the image takes too long to read")
	converting    = make(chan struct{}, 1)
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

func convert(ctx context.Context, data []byte) ([]byte, error) {
	select {
	case converting <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-converting }()
	limited, cancel := context.WithTimeout(ctx, convertTime)
	defer cancel()
	converted, err := convertWithin(limited, data)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil && limited.Err() != nil:
		return nil, &RejectedError{errTooSlow}
	case err != nil:
		return nil, &RejectedError{err}
	}
	return converted, nil
}

func convertWithin(ctx context.Context, data []byte) (converted []byte, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			log.Printf("images: a decoder panicked: %v", cause)
			converted, err = nil, ErrNotAnImage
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
	source, _, err := image.Decode(cancellableReader{ctx, bytes.NewReader(data)})
	if err != nil {
		return nil, ErrNotAnImage
	}
	width, height := fit(source.Bounds().Dx(), source.Bounds().Dy())
	scaled := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(scaled, scaled.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), source, source.Bounds(), draw.Over, nil)
	if format == "jpeg" {
		scaled = upright(scaled, orientation(data))
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, scaled, &jpeg.Options{Quality: storedQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func fit(width, height int) (int, int) {
	longest := max(width, height)
	if longest <= longestSide {
		return width, height
	}
	return max(1, width*longestSide/longest), max(1, height*longestSide/longest)
}
