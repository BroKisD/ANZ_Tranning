package crypto_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"anz-training/crypto"

	"cloud.google.com/go/kms/apiv1/kmspb"
	gax "github.com/googleapis/gax-go/v2"
)

// fakeKMS records requests and "encrypts" by prefixing the plaintext.
type fakeKMS struct {
	enc    *kmspb.EncryptRequest
	dec    *kmspb.DecryptRequest
	err    error
	usedAs string // CryptoKeyVersion reported by Encrypt
}

func (f *fakeKMS) Encrypt(_ context.Context, r *kmspb.EncryptRequest, _ ...gax.CallOption) (*kmspb.EncryptResponse, error) {
	f.enc = r
	if f.err != nil {
		return nil, f.err
	}
	return &kmspb.EncryptResponse{Name: f.usedAs, Ciphertext: append([]byte("ct:"), r.Plaintext...)}, nil
}

func (f *fakeKMS) Decrypt(_ context.Context, r *kmspb.DecryptRequest, _ ...gax.CallOption) (*kmspb.DecryptResponse, error) {
	f.dec = r
	if f.err != nil {
		return nil, f.err
	}
	return &kmspb.DecryptResponse{Plaintext: bytes.TrimPrefix(r.Ciphertext, []byte("ct:"))}, nil
}

const kekName = "projects/p/locations/l/keyRings/r/cryptoKeys/pat-kek"

func TestKMSWrapper_WrapSendsKeyAndAAD(t *testing.T) {
	f := &fakeKMS{}
	w := crypto.NewKMSWrapper(f, kekName)

	name, wrapped, err := w.Wrap(ctx, []byte("dek"), []byte("alice|github"))
	if err != nil {
		t.Fatal(err)
	}
	if name != kekName {
		t.Fatalf("key name = %q, want the CryptoKey %q (not a version)", name, kekName)
	}
	if string(wrapped) != "ct:dek" {
		t.Fatalf("wrapped = %q", wrapped)
	}
	if f.enc.Name != kekName || string(f.enc.AdditionalAuthenticatedData) != "alice|github" {
		t.Fatalf("request = %+v", f.enc)
	}
}

func TestKMSWrapper_UnwrapUsesTheStoredKeyName(t *testing.T) {
	f := &fakeKMS{}
	w := crypto.NewKMSWrapper(f, "projects/p/locations/l/keyRings/r/cryptoKeys/other")

	dek, err := w.Unwrap(ctx, kekName, []byte("ct:dek"), []byte("alice|github"))
	if err != nil || string(dek) != "dek" {
		t.Fatalf("unwrap = %q, %v", dek, err)
	}
	if f.dec.Name != kekName || string(f.dec.AdditionalAuthenticatedData) != "alice|github" {
		t.Fatalf("request = %+v", f.dec)
	}
}

func TestKMSWrapper_ErrorsAreWrapped(t *testing.T) {
	boom := errors.New("permission denied")
	w := crypto.NewKMSWrapper(&fakeKMS{err: boom}, kekName)
	if _, _, err := w.Wrap(ctx, []byte("d"), nil); !errors.Is(err, boom) {
		t.Fatalf("Wrap error = %v", err)
	}
	if _, err := w.Unwrap(ctx, kekName, []byte("c"), nil); !errors.Is(err, boom) {
		t.Fatalf("Unwrap error = %v", err)
	}
}

func TestKMSWrapper_RejectsEmptyKeyName(t *testing.T) {
	if _, _, err := crypto.NewKMSWrapper(&fakeKMS{}, "").Wrap(ctx, []byte("d"), nil); err == nil {
		t.Fatal("an empty key name must fail before calling KMS")
	}
}
