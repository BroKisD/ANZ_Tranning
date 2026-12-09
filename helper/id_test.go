package helper_test

import (
	"regexp"
	"strings"
	"testing"

	"anz-training/helper"
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewID_Format(t *testing.T) {
	id := helper.NewID()
	if !uuidV4.MatchString(id) {
		t.Fatalf("%q is not a v4 UUID", id)
	}
}

func TestNewID_Unique(t *testing.T) {
	if helper.NewID() == helper.NewID() {
		t.Fatal("two calls returned the same id")
	}
}

func TestNewProjectID_PrefixIsTheProjectName(t *testing.T) {
	cases := map[string]string{
		"My Cool App":            "my-cool-app",
		"  Todo!! ":              "todo",
		"???":                    "project",
		strings.Repeat("a", 100): strings.Repeat("a", 24),
	}
	for name, want := range cases {
		id := helper.NewProjectID(name)
		rest, ok := strings.CutPrefix(id, want+"-")
		if !ok || !uuidV4.MatchString(rest) {
			t.Errorf("NewProjectID(%q) = %q, want %s-<uuid v4>", name, id, want)
		}
		if len(id) > 64 {
			t.Errorf("%q does not fit the 64 char column and workflow id limit", id)
		}
	}
	if helper.NewProjectID("a") == helper.NewProjectID("a") {
		t.Fatal("two calls returned the same id")
	}
}
