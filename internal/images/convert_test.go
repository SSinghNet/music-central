package images

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"testing"
	"time"
)

func encodePNG(t *testing.T, picture image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func decodeStored(t *testing.T, data []byte) image.Image {
	t.Helper()
	picture, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return picture
}

func TestConvertLimitsTheLongestSide(t *testing.T) {
	for _, test := range []struct{ width, height, wantWidth, wantHeight int }{
		{2400, 2400, 1200, 1200}, {2400, 1200, 1200, 600}, {600, 2400, 300, 1200}, {500, 400, 500, 400}, {5000, 1, 1200, 1},
	} {
		got, err := convert(t.Context(), encodePNG(t, image.NewGray(image.Rect(0, 0, test.width, test.height))), false)
		if err != nil {
			t.Fatal(err)
		}
		if size := decodeStored(t, got.full).Bounds().Size(); size != image.Pt(test.wantWidth, test.wantHeight) {
			t.Errorf("%dx%d became %v", test.width, test.height, size)
		}
	}
}

func TestConvertPutsTransparentImagesOnWhite(t *testing.T) {
	got, err := convert(t.Context(), encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 8, 8))), false)
	if err != nil {
		t.Fatal(err)
	}
	if red, green, blue, _ := decodeStored(t, got.full).At(4, 4).RGBA(); min(red, green, blue) < 0xF000 {
		t.Errorf("pixel = %x %x %x", red, green, blue)
	}
}

func TestConvertRejectsWhatItCannotShow(t *testing.T) {
	huge := encodePNG(t, image.NewGray(image.Rect(0, 0, 1, 1)))
	binary.BigEndian.PutUint32(huge[16:], 100_000)
	binary.BigEndian.PutUint32(huge[20:], 100_000)
	whole := encodePNG(t, image.NewGray(image.Rect(0, 0, 100, 100)))
	for name, data := range map[string][]byte{"nothing": nil, "text": []byte("<html></html>"), "huge": huge, "cut off": whole[:len(whole)/2]} {
		if _, err := convert(t.Context(), data, false); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func withOrientation(t *testing.T, picture image.Image, value byte) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, picture, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	exif := append([]byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00"), value, 0, 0, 0, 0, 0, 0, 0)
	segment := binary.BigEndian.AppendUint16([]byte{0xFF, exifMarker}, uint16(len(exif)+2))
	return append(append([]byte{0xFF, 0xD8}, append(segment, exif...)...), out.Bytes()[2:]...)
}

func TestConvertTurnsPhotosUprightAndDropsTheirMetadata(t *testing.T) {
	picture := image.NewGray(image.Rect(0, 0, 64, 32))
	for y := range 16 {
		for x := range 16 {
			picture.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	for orientation, corner := range map[byte]image.Point{
		1: {4, 4}, 2: {60, 4}, 3: {60, 28}, 4: {4, 28}, 5: {4, 4}, 6: {28, 4}, 7: {28, 60}, 8: {4, 60},
	} {
		got, err := convert(t.Context(), withOrientation(t, picture, orientation), false)
		if err != nil {
			t.Fatal(err)
		}
		upright := decodeStored(t, got.full)
		if turned := upright.Bounds().Dx() == 32; turned != (orientation >= 5) {
			t.Errorf("orientation %d gave %v", orientation, upright.Bounds())
		}
		if red, _, _, _ := upright.At(corner.X, corner.Y).RGBA(); red < 0xE000 {
			t.Errorf("orientation %d: the marked corner is not at %v", orientation, corner)
		}
		if bytes.Contains(got.full, []byte("Exif")) {
			t.Errorf("orientation %d kept its metadata", orientation)
		}
	}
}

func FuzzOrientation(f *testing.F) {
	f.Add([]byte("\xFF\xD8\xFF\xE1\x00\x20Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if got := orientation(data); got < 1 || got > 8 {
			t.Errorf("orientation = %d", got)
		}
	})
}

func manyScans(scans int) []byte {
	out := []byte{0xFF, 0xD8, 0xFF, 0xC2, 0, 11, 8, 0x13, 0x88, 0x13, 0x88, 1, 1, 0x11, 0}
	table := make([]byte, 17)
	table[0], table[1] = 0x10, 1
	out = append(append(out, 0xFF, 0xC4, 0, 20), append(table, 0xE0)...)
	for range scans {
		out = append(out, 0xFF, 0xDA, 0, 8, 1, 1, 0, 1, 63, 0)
		out = append(out, make([]byte, 60)...)
	}
	return append(out, 0xFF, 0xD9)
}

func TestConvertStopsWhenItsCallerDoes(t *testing.T) {
	if _, err := convert(t.Context(), manyScans(1), false); err != nil {
		t.Fatalf("one scan = %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := convert(ctx, manyScans(100_000), false); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("many scans = %v", err)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("stopped after %v", took)
	}

	converting <- struct{}{}
	defer func() { <-converting }()
	waiting, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	if _, err := whenFree(waiting, func() (pictures, error) { return pictures{}, nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting for a turn = %v", err)
	}
}

func TestConvertRejectsVeryLongImages(t *testing.T) {
	for _, size := range []image.Point{{1, maxSide + 1}, {maxSide + 1, 1}} {
		if _, err := convert(t.Context(), encodePNG(t, image.NewGray(image.Rect(0, 0, size.X, size.Y))), false); err == nil {
			t.Errorf("%v was accepted", size)
		}
	}
	if _, err := convert(t.Context(), encodePNG(t, image.NewGray(image.Rect(0, 0, 1, maxSide))), false); err != nil {
		t.Error(err)
	}
}

func TestConvertSurvivesADecoderThatPanics(t *testing.T) {
	image.RegisterFormat("panics", "panics", func(io.Reader) (image.Image, error) { panic("index out of range") },
		func(io.Reader) (image.Config, error) { return image.Config{Width: 1, Height: 1}, nil })
	var rejected *RejectedError
	if _, err := convert(t.Context(), []byte("panics"), false); !errors.As(err, &rejected) {
		t.Errorf("err = %v", err)
	}
}

func TestSmallCopyIsMadeOnlyOfLargeImages(t *testing.T) {
	for _, test := range []struct{ width, height, wantWidth, wantHeight int }{
		{2400, 1200, 640, 320}, {600, 1200, 320, 640}, {641, 10, 640, 9}, {640, 640, 0, 0}, {30, 20, 0, 0},
	} {
		original := encodePNG(t, image.NewGray(image.Rect(0, 0, test.width, test.height)))
		both, err := convert(t.Context(), original, true)
		if err != nil {
			t.Fatal(err)
		}
		later, err := convertToSmall(t.Context(), both.full)
		if err != nil {
			t.Fatal(err)
		}
		for name, small := range map[string][]byte{"with the full one": both.small, "from the stored one": later} {
			var size image.Point
			if small != nil {
				size = decodeStored(t, small).Bounds().Size()
			}
			if size != image.Pt(test.wantWidth, test.wantHeight) {
				t.Errorf("%dx%d became %v %s", test.width, test.height, size, name)
			}
		}
		if full, err := convert(t.Context(), original, false); err != nil || full.small != nil {
			t.Errorf("an unwanted small copy was made, %v", err)
		}
	}
}
