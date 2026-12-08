package testutil

import (
	"bytes"
	"context"
	"errors"

	"anz-training/crypto"
)

// strictCipher is a crypto.Cipher that fails unless Decrypt gets the same aad as
// Encrypt, so tests catch a caller that binds a value to the wrong user or provider.
type strictCipher struct{ inner crypto.Cipher }

// NewCipher returns a strict test Cipher backed by key (see TestKey).
func NewCipher(key []byte) crypto.Cipher { return strictCipher{crypto.NewMasterKeyCipher(key)} }

func (c strictCipher) Encrypt(ctx context.Context, plain, aad []byte) (string, error) {
	return c.inner.Encrypt(ctx, append(append(append([]byte(nil), aad...), 0), plain...), nil)
}

func (c strictCipher) Decrypt(ctx context.Context, enc string, aad []byte) ([]byte, error) {
	got, err := c.inner.Decrypt(ctx, enc, nil)
	if err != nil {
		return nil, err
	}
	rest, ok := bytes.CutPrefix(got, append(append([]byte(nil), aad...), 0))
	if !ok {
		return nil, errors.New("testutil: aad mismatch")
	}
	return rest, nil
}
