package api

import (
	"slices"
	"strings"
	"unicode"
)

var (
	lineAndDirectionControls = &unicode.RangeTable{R16: []unicode.Range16{{Lo: 0x2028, Hi: 0x202E, Stride: 1}, {Lo: 0x2066, Hi: 0x2069, Stride: 1}}}
	blankLetters             = []rune{0x034F, 0x115F, 0x1160, 0x2800, 0x3164, 0xFFA0}
)

func Name(field, value string, longest int) (string, error) {
	value, err := Text(field, value, 1, longest)
	if err != nil {
		return "", err
	}
	if strings.ContainsFunc(value, func(r rune) bool { return unicode.In(r, unicode.Cc, lineAndDirectionControls) }) {
		return "", Invalid(field, "must not contain line breaks, control characters or changes of the text direction")
	}
	if !strings.ContainsFunc(value, isVisible) {
		return "", Invalid(field, "must have a visible character")
	}
	return value, nil
}

func isVisible(r rune) bool {
	return !unicode.IsSpace(r) && !unicode.In(r, unicode.M, unicode.Cf) && !slices.Contains(blankLetters, r)
}
