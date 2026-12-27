package images

import (
	"bytes"
	"encoding/binary"
	"image"
)

const (
	normalOrientation = 1
	orientationTag    = 0x0112
	exifMarker        = 0xE1
	scanMarker        = 0xDA
	entrySize         = 12
)

func orientation(jpeg []byte) int {
	for at := 2; at+4 <= len(jpeg) && jpeg[at] == 0xFF; {
		marker, length := jpeg[at+1], int(binary.BigEndian.Uint16(jpeg[at+2:]))
		if marker == scanMarker || length < 2 || at+2+length > len(jpeg) {
			break
		}
		if exif, ok := bytes.CutPrefix(jpeg[at+4:at+2+length], []byte("Exif\x00\x00")); ok && marker == exifMarker {
			return exifOrientation(exif)
		}
		at += 2 + length
	}
	return normalOrientation
}

func exifOrientation(exif []byte) int {
	if len(exif) < 8 {
		return normalOrientation
	}
	var order binary.ByteOrder = binary.BigEndian
	if exif[0] == 'I' {
		order = binary.LittleEndian
	}
	start := int64(order.Uint32(exif[4:]))
	if start+2 > int64(len(exif)) {
		return normalOrientation
	}
	entries := exif[start+2:]
	for range order.Uint16(exif[start:]) {
		if len(entries) < entrySize {
			break
		}
		if order.Uint16(entries) == orientationTag {
			if value := int(order.Uint16(entries[8:])); value >= 1 && value <= 8 {
				return value
			}
			break
		}
		entries = entries[entrySize:]
	}
	return normalOrientation
}

func upright(source *image.RGBA, orientation int) *image.RGBA {
	if orientation == normalOrientation {
		return source
	}
	width, height := source.Bounds().Dx(), source.Bounds().Dy()
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	if orientation >= 5 {
		out = image.NewRGBA(image.Rect(0, 0, height, width))
	}
	for y := range height {
		for x := range width {
			right, bottom := width-1-x, height-1-y
			toX, toY := x, y
			switch orientation {
			case 2:
				toX = right
			case 3:
				toX, toY = right, bottom
			case 4:
				toY = bottom
			case 5:
				toX, toY = y, x
			case 6:
				toX, toY = bottom, x
			case 7:
				toX, toY = bottom, right
			case 8:
				toX, toY = y, right
			}
			out.SetRGBA(toX, toY, source.RGBAAt(x, y))
		}
	}
	return out
}
