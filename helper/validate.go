package helper

import "unicode/utf8"

func IsValidEmail(email string) bool {
	if len(email) < 3 || len(email) > 254 {
		return false
	}
	at := false
	for _, c := range email {
		if c == '@' {
			at = true
			break
		}
	}
	return at
}

// TruncateUTF8 cuts s to at most max bytes without splitting a multi-byte character.
func TruncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
