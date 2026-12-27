package images

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	MaxBytes      = 20 << 20
	maxPixels     = 50_000_000
	longestSide   = 1200
	storedQuality = 92
	storedType    = "image/jpeg"
	atOnce        = 2
)

var (
	ErrNotAnImage = errors.New("the file is not a JPEG, PNG, WebP or GIF image")
	converting    = make(chan struct{}, atOnce)
)

func convert(data []byte) ([]byte, error) {
	converting <- struct{}{}
	defer func() { <-converting }()

	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 {
		return nil, ErrNotAnImage
	}
	if int64(config.Width)*int64(config.Height) > maxPixels {
		return nil, fmt.Errorf("the image has over %d million pixels", maxPixels/1_000_000)
	}
	source, _, err := image.Decode(bytes.NewReader(data))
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
