package helper

import (
	"crypto/rand"
	"fmt"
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

// ProjectIDPrefix starts every project id. A project id is also its Temporal
// workflow id, so the prefix lets you list the platform's workflows with
// WorkflowId STARTS_WITH 'project-'.
const ProjectIDPrefix = "project-"

// NewProjectID returns ProjectIDPrefix plus a UUID (44 chars; projects.id is VARCHAR(64)).
func NewProjectID() string { return ProjectIDPrefix + NewID() }
