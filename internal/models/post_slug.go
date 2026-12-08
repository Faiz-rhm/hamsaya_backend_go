package models

import (
	"crypto/md5"
	"encoding/hex"
	"strings"
	"unicode"
)

// PublicPostSlug makes post links readable while keeping the database UUID out
// of the URL. The short digest keeps otherwise identical titles distinct.
func PublicPostSlug(id string, title *string) string {
	var words strings.Builder
	separator := false
	if title != nil {
		for _, r := range strings.ToLower(strings.TrimSpace(*title)) {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				if separator && words.Len() > 0 {
					words.WriteByte('-')
				}
				words.WriteRune(r)
				separator = false
			} else {
				separator = true
			}
		}
	}
	base := words.String()
	if base == "" {
		base = "post"
	}
	digest := md5.Sum([]byte(strings.ToLower(id)))
	return base + "-" + hex.EncodeToString(digest[:])[:16]
}
