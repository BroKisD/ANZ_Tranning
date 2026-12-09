package helper

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
)

// APIKeyMiddleware requires the x-api-key header to equal expectedKey. Both
// sides are hashed first, so the comparison takes the same time whatever the
// supplied length is.
func APIKeyMiddleware(expectedKey string, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(expectedKey))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clientKey := r.Header.Get("x-api-key")
		got := sha256.Sum256([]byte(clientKey))

		if clientKey == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			http.Error(w, "Unauthorized: Invalid or missing API Key", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
