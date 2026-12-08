package crypto_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"anz-training/crypto"
	"anz-training/internal/testutil"
)

// fakeWrapper stands in for Cloud KMS: it "wraps" a DEK by binding it to a key
// name and the AAD, and refuses to unwrap if either differs.
type fakeWrapper struct {
	keyName   string
	wrapErr   error
	unwrapErr error
	gotKey    string // key name passed to the last Unwrap
	unwraps   int
}

func (f *fakeWrapper) Wrap(_ context.Context, dek, aad []byte) (string, []byte, error) {
	if f.wrapErr != nil {
		return "", nil, f.wrapErr
	}
	return f.keyName, append([]byte("w|"+f.keyName+"|"+string(aad)+"|"), dek...), nil
}

func (f *fakeWrapper) Unwrap(_ context.Context, keyName string, wrapped, aad []byte) ([]byte, error) {
	f.unwraps++
	f.gotKey = keyName
	if f.unwrapErr != nil {
		return nil, f.unwrapErr
	}
	prefix := []byte("w|" + keyName + "|" + string(aad) + "|")
	if !bytes.HasPrefix(wrapped, prefix) {
		return nil, errors.New("kms: wrong key or aad")
	}
	return wrapped[len(prefix):], nil
}

var (
	ctx = context.Background()
	aad = []byte("alice|github")
)

func TestEnvelope_RoundTrip(t *testing.T) {
	c := crypto.NewEnvelopeCipher(&fakeWrapper{keyName: "keys/pat"}, nil)
	plain := []byte(`{"token":"ghp_secret"}`)

	enc, err := c.Encrypt(ctx, plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "v2.") {
		t.Fatalf("envelope values must start with v2., got %q", enc)
	}
	if strings.Contains(enc, "ghp_secret") {
		t.Fatal("ciphertext leaks plaintext")
	}
	got, err := c.Decrypt(ctx, enc, aad)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("round trip failed: %q, %v", got, err)
	}
}

func TestEnvelope_NewDEKPerEncryption(t *testing.T) {
	c := crypto.NewEnvelopeCipher(&fakeWrapper{keyName: "keys/pat"}, nil)
	a, _ := c.Encrypt(ctx, []byte("same"), aad)
	b, _ := c.Encrypt(ctx, []byte("same"), aad)
	if strings.Split(a, ".")[2] == strings.Split(b, ".")[2] {
		t.Fatal("two encryptions reused the same wrapped DEK")
	}
}

func TestEnvelope_WrongAADFails(t *testing.T) {
	c := crypto.NewEnvelopeCipher(&fakeWrapper{keyName: "keys/pat"}, nil)
	enc, _ := c.Encrypt(ctx, []byte("secret"), []byte("alice|github"))
	if _, err := c.Decrypt(ctx, enc, []byte("bob|github")); err == nil {
		t.Fatal("a value copied to another user's row must not decrypt")
	}
}

func TestEnvelope_AADIsBoundToTheData(t *testing.T) {
	// even if the key service ignored the AAD, AES-GCM must still reject a different one
	w := &fakeWrapper{keyName: "keys/pat"}
	c := crypto.NewEnvelopeCipher(w, nil)
	enc, _ := c.Encrypt(ctx, []byte("secret"), []byte("alice|github"))
	c2 := crypto.NewEnvelopeCipher(&lenientWrapper{w}, nil)
	if _, err := c2.Decrypt(ctx, enc, []byte("bob|github")); err == nil {
		t.Fatal("data encrypted for alice must not decrypt with bob's AAD")
	}
}

// lenientWrapper unwraps whatever it is given, to isolate the local AES-GCM check.
type lenientWrapper struct{ *fakeWrapper }

func (l *lenientWrapper) Unwrap(_ context.Context, _ string, wrapped, _ []byte) ([]byte, error) {
	i := bytes.LastIndexByte(wrapped, '|')
	return wrapped[i+1:], nil
}

func TestEnvelope_TamperedDataFails(t *testing.T) {
	c := crypto.NewEnvelopeCipher(&fakeWrapper{keyName: "keys/pat"}, nil)
	enc, _ := c.Encrypt(ctx, []byte("secret"), aad)
	parts := strings.Split(enc, ".")
	data, _ := base64.RawURLEncoding.DecodeString(parts[3])
	data[len(data)-1] ^= 0x01 // flip one bit of the GCM tag
	parts[3] = base64.RawURLEncoding.EncodeToString(data)
	if _, err := c.Decrypt(ctx, strings.Join(parts, "."), aad); err == nil {
		t.Fatal("tampered ciphertext must not decrypt")
	}
}

func TestEnvelope_MalformedValuesFail(t *testing.T) {
	c := crypto.NewEnvelopeCipher(&fakeWrapper{keyName: "keys/pat"}, nil)
	for _, bad := range []string{"v2.", "v2.a.b", "v2.a.b.c.d", "v2.!!.!!.!!", "v2...", ""} {
		if _, err := c.Decrypt(ctx, bad, aad); err == nil {
			t.Fatalf("Decrypt(%q) should fail", bad)
		}
	}
}

func TestEnvelope_UnwrapUsesTheKeyNameStoredInTheValue(t *testing.T) {
	old := &fakeWrapper{keyName: "keys/old"}
	enc, _ := crypto.NewEnvelopeCipher(old, nil).Encrypt(ctx, []byte("secret"), aad)

	// the active key is now a different one; the value must still be unwrapped with "keys/old"
	next := &fakeWrapper{keyName: "keys/new"}
	if _, err := crypto.NewEnvelopeCipher(next, nil).Decrypt(ctx, enc, aad); err != nil {
		t.Fatal(err)
	}
	if next.gotKey != "keys/old" {
		t.Fatalf("unwrapped with %q, want the key recorded in the value (keys/old)", next.gotKey)
	}
}

func TestEnvelope_KeyServiceErrorsPropagate(t *testing.T) {
	boom := errors.New("kms unavailable")
	if _, err := crypto.NewEnvelopeCipher(&fakeWrapper{wrapErr: boom}, nil).Encrypt(ctx, []byte("x"), aad); !errors.Is(err, boom) {
		t.Fatalf("Encrypt error = %v, want %v", err, boom)
	}
	w := &fakeWrapper{keyName: "keys/pat"}
	enc, _ := crypto.NewEnvelopeCipher(w, nil).Encrypt(ctx, []byte("x"), aad)
	w.unwrapErr = boom
	if _, err := crypto.NewEnvelopeCipher(w, nil).Decrypt(ctx, enc, aad); !errors.Is(err, boom) {
		t.Fatalf("Decrypt error = %v, want %v", err, boom)
	}
}

func TestEnvelope_ReadsLegacyMasterKeyValues(t *testing.T) {
	legacy := crypto.NewMasterKeyCipher(testutil.TestKey(1))
	old, err := legacy.Encrypt(ctx, []byte("old-pat"), aad)
	if err != nil {
		t.Fatal(err)
	}
	w := &fakeWrapper{keyName: "keys/pat"}

	got, err := crypto.NewEnvelopeCipher(w, legacy).Decrypt(ctx, old, aad)
	if err != nil || string(got) != "old-pat" {
		t.Fatalf("legacy value: %q, %v", got, err)
	}
	if w.unwraps != 0 {
		t.Fatal("a legacy value must not call the key service")
	}
	if _, err := crypto.NewEnvelopeCipher(w, nil).Decrypt(ctx, old, aad); err == nil {
		t.Fatal("without the legacy key a v1 value cannot be read")
	}
}

func TestMasterKeyCipher_RoundTripKeepsTheV1Format(t *testing.T) {
	c := crypto.NewMasterKeyCipher(testutil.TestKey(1))
	enc, err := c.Encrypt(ctx, []byte("secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	// existing rows were written by crypto.Encrypt: both must stay interchangeable
	if got, err := crypto.Decrypt(testutil.TestKey(1), enc); err != nil || string(got) != "secret" {
		t.Fatalf("crypto.Decrypt of a cipher value: %q, %v", got, err)
	}
	old, _ := crypto.Encrypt(testutil.TestKey(1), []byte("older"))
	if got, err := c.Decrypt(ctx, old, aad); err != nil || string(got) != "older" {
		t.Fatalf("cipher.Decrypt of an existing value: %q, %v", got, err)
	}
	if _, err := crypto.NewMasterKeyCipher(testutil.TestKey(2)).Decrypt(ctx, enc, aad); err == nil {
		t.Fatal("wrong key must not decrypt")
	}
}

func TestAAD_BindsUserAndProvider(t *testing.T) {
	if got := string(crypto.AAD("alice", "github")); got != "alice|github" {
		t.Fatalf("AAD = %q", got)
	}
	if bytes.Equal(crypto.AAD("alice", "github"), crypto.AAD("alice", "gcp")) {
		t.Fatal("different providers must give different AAD")
	}
}
