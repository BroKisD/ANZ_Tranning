package helper_test

import (
	"strings"
	"testing"

	"anz-training/helper"
)

func TestIsValidEmail(t *testing.T) {
	tests := []struct {
		name  string
		email string
		want  bool
	}{
		{"valid", "a@b.co", true},
		{"minimum length", "a@b", true},
		{"empty", "", false},
		{"too short", "a@", false},
		{"no at sign", "abcdef", false},
		{"too long", strings.Repeat("a", 250) + "@b.co", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := helper.IsValidEmail(tt.email); got != tt.want {
				t.Fatalf("IsValidEmail(%q) = %v, want %v", tt.email, got, tt.want)
			}
		})
	}
}

func TestTruncateUTF8(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{"hello", 10, "hello"},
		{"hello", 3, "hel"},
		{"héllo", 2, "h"}, // é is 2 bytes: never split it
		{"héllo", 3, "hé"},
		{"日本語", 4, "日"},
		{"abc", 0, ""},
	}
	for _, c := range cases {
		if got := helper.TruncateUTF8(c.in, c.max); got != c.want {
			t.Errorf("TruncateUTF8(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
}
