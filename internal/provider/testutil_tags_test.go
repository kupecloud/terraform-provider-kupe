package provider

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
)

func mockTags(body map[string]any) any {
	if tags, ok := body["tags"]; ok {
		return tags
	}
	return map[string]any{}
}

// TAG-3 keeps the legacy ETag shape for resources with no tags.
func mockTaggedETag(uid string, generation any, tags any) string {
	suffix := ""
	if tags != nil && reflect.ValueOf(tags).Len() > 0 {
		data, err := json.Marshal(tags)
		if err != nil {
			panic(err)
		}
		hash := sha256.Sum256(data)
		suffix = fmt.Sprintf(".%x", hash[:4])
	}
	return fmt.Sprintf(`"%s.%v%s"`, uid, generation, suffix)
}
