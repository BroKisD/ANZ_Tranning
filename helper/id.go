package helper

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"strings"
)

// NewID returns a random RFC 4122 v4 UUID string (fits VARCHAR(36) ids).
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// DefaultProjectIDPrefix is used when a project name has no usable characters.
const DefaultProjectIDPrefix = "project"

// maxProjectIDPrefix keeps "<prefix>-<uuid>" within 64 chars (projects.id is VARCHAR(64)
// and a Temporal workflow id).
const maxProjectIDPrefix = 24

var nonIDChar = regexp.MustCompile(`[^a-z0-9]+`)

// NewProjectID returns "<slug of name>-<uuid>". A project id is also its Temporal
// workflow id, so the name the user entered shows up in the workflow list.
func NewProjectID(name string) string {
	slug := strings.Trim(nonIDChar.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(slug) > maxProjectIDPrefix {
		slug = strings.Trim(slug[:maxProjectIDPrefix], "-")
	}
	if slug == "" {
		slug = DefaultProjectIDPrefix
	}
	return slug + "-" + NewID()
}
