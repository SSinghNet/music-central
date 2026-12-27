package store

import (
	"strings"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"

	"github.com/SSinghNet/music-central/internal/api"
)

const (
	typePrefix   = "RELEASE_TYPE_"
	sourcePrefix = "TAG_SOURCE_"
)

func ReleaseType(name string) centralv1.ReleaseType {
	return centralv1.ReleaseType(centralv1.ReleaseType_value[typePrefix+strings.ToUpper(name)])
}

func ReleaseTypeNames(field string, types []centralv1.ReleaseType) ([]string, error) {
	names := []string{}
	for _, t := range types {
		if _, known := centralv1.ReleaseType_name[int32(t)]; !known || t == centralv1.ReleaseType_RELEASE_TYPE_UNSPECIFIED {
			return nil, api.Invalid(field, "has an unknown release type")
		}
		names = append(names, strings.ToLower(strings.TrimPrefix(t.String(), typePrefix)))
	}
	return names, nil
}

func TagSource(name string) centralv1.TagSource {
	return centralv1.TagSource(centralv1.TagSource_value[sourcePrefix+strings.ToUpper(name)])
}
