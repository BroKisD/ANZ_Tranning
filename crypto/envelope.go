package crypto

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Cipher encrypts and decrypts stored credentials. aad (additional authenticated
// data) binds a value to its owner, for example "userID|provider": a value copied
// into another row fails to decrypt.
type Cipher interface {
	Encrypt(ctx context.Context, plaintext, aad []byte) (string, error)
	Decrypt(ctx context.Context, encoded string, aad []byte) ([]byte, error)
}

// AAD returns the additional authenticated data that ties a stored credential to
// its owner and provider. Use it for every Encrypt and Decrypt of an integration.
func AAD(userID, provider string) []byte { return []byte(userID + "|" + provider) }

// KeyWrapper protects data encryption keys (DEKs) with a key that never leaves
// the key service (the KEK). Wrap reports which key it used so the value can
// still be unwrapped after the active key changes.
type KeyWrapper interface {
	Wrap(ctx context.Context, dek, aad []byte) (keyName string, wrapped []byte, err error)
	Unwrap(ctx context.Context, keyName string, wrapped, aad []byte) ([]byte, error)
}

// masterKeyCipher is the original scheme: one AES-256-GCM key for every value.
// It ignores aad, so values stay in the v1 format written by Encrypt.
type masterKeyCipher struct{ key []byte }

// NewMasterKeyCipher returns a Cipher backed by ENCRYPTION_MASTER_KEY.
func NewMasterKeyCipher(key []byte) Cipher { return masterKeyCipher{key: key} }

func (c masterKeyCipher) Encrypt(_ context.Context, plaintext, _ []byte) (string, error) {
	return Encrypt(c.key, plaintext)
}

func (c masterKeyCipher) Decrypt(_ context.Context, encoded string, _ []byte) ([]byte, error) {
	return Decrypt(c.key, encoded)
}

const envelopePrefix = "v2."

var b64 = base64.RawURLEncoding

// envelopeCipher encrypts each value with its own random DEK and stores the DEK
// wrapped by the key service next to it:
//
//	v2.<key name>.<wrapped DEK>.<nonce || ciphertext || tag>   (each part base64url)
type envelopeCipher struct {
	wrapper KeyWrapper
	legacy  Cipher
}

// NewEnvelopeCipher returns a Cipher that writes the v2 envelope format. Values
// without the v2. prefix are handed to legacy (nil means they cannot be read).
func NewEnvelopeCipher(w KeyWrapper, legacy Cipher) Cipher {
	return envelopeCipher{wrapper: w, legacy: legacy}
}

func (c envelopeCipher) Encrypt(ctx context.Context, plaintext, aad []byte) (string, error) {
	dek := make([]byte, keySize)
	if _, err := rand.Read(dek); err != nil {
		return "", err
	}
	gcm, err := newGCM(dek)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	data := gcm.Seal(nonce, nonce, plaintext, aad)

	keyName, wrapped, err := c.wrapper.Wrap(ctx, dek, aad)
	if err != nil {
		return "", fmt.Errorf("wrap data key: %w", err)
	}
	return envelopePrefix + b64.EncodeToString([]byte(keyName)) + "." + b64.EncodeToString(wrapped) + "." + b64.EncodeToString(data), nil
}

func (c envelopeCipher) Decrypt(ctx context.Context, encoded string, aad []byte) ([]byte, error) {
	if !strings.HasPrefix(encoded, envelopePrefix) {
		if c.legacy == nil {
			return nil, errors.New("value uses the legacy master-key format and no master key is configured")
		}
		return c.legacy.Decrypt(ctx, encoded, aad)
	}
	parts := strings.Split(strings.TrimPrefix(encoded, envelopePrefix), ".")
	if len(parts) != 3 {
		return nil, ErrInvalidCiphertext
	}
	keyName, err1 := b64.DecodeString(parts[0])
	wrapped, err2 := b64.DecodeString(parts[1])
	data, err3 := b64.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, ErrInvalidCiphertext
	}

	dek, err := c.wrapper.Unwrap(ctx, string(keyName), wrapped, aad)
	if err != nil {
		return nil, fmt.Errorf("unwrap data key: %w", err)
	}
	gcm, err := newGCM(dek)
	if err != nil {
		return nil, ErrInvalidCiphertext
	}
	if len(data) < gcm.NonceSize()+gcm.Overhead() {
		return nil, ErrInvalidCiphertext
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], aad)
	if err != nil {
		return nil, ErrInvalidCiphertext
	}
	return plain, nil
}
