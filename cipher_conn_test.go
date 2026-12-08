package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"anz-training/crypto"
	"anz-training/internal/testutil"

	"cloud.google.com/go/kms/apiv1/kmspb"
	gax "github.com/googleapis/gax-go/v2"
)

type stubKMS struct{}

func (stubKMS) Encrypt(_ context.Context, r *kmspb.EncryptRequest, _ ...gax.CallOption) (*kmspb.EncryptResponse, error) {
	return &kmspb.EncryptResponse{Ciphertext: append([]byte("ct:"), r.Plaintext...)}, nil
}
func (stubKMS) Decrypt(_ context.Context, r *kmspb.DecryptRequest, _ ...gax.CallOption) (*kmspb.DecryptResponse, error) {
	return &kmspb.DecryptResponse{Plaintext: r.Ciphertext[len("ct:"):]}, nil
}

func stubClient(context.Context) (crypto.KMSClient, error) { return stubKMS{}, nil }

const masterHex = "0505050505050505050505050505050505050505050505050505050505050505"

var bg, who = context.Background(), crypto.AAD("u1", "github")

func TestCipherFromEnv_MasterKeyOnlyKeepsTheV1Format(t *testing.T) {
	c, err := cipherFromEnv(bg, env(map[string]string{"ENCRYPTION_MASTER_KEY": masterHex}), stubClient)
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := c.Encrypt(bg, []byte("x"), who)
	if strings.HasPrefix(enc, "v2.") {
		t.Fatalf("no KMS key configured, but wrote %q", enc)
	}
	if got, err := crypto.Decrypt(testutil.TestKey(5), enc); err != nil || string(got) != "x" {
		t.Fatalf("v1 value not readable by crypto.Decrypt: %q, %v", got, err)
	}
}

func TestCipherFromEnv_KMSKeyWritesEnvelopeAndStillReadsV1(t *testing.T) {
	c, err := cipherFromEnv(bg, env(map[string]string{"ENCRYPTION_MASTER_KEY": masterHex, "KMS_KEY_NAME": "projects/p/locations/l/keyRings/r/cryptoKeys/k"}), stubClient)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := c.Encrypt(bg, []byte("x"), who)
	if err != nil || !strings.HasPrefix(enc, "v2.") {
		t.Fatalf("want a v2 value, got %q, %v", enc, err)
	}
	v1, _ := crypto.Encrypt(testutil.TestKey(5), []byte("old"))
	if got, err := c.Decrypt(bg, v1, who); err != nil || string(got) != "old" {
		t.Fatalf("v1 value: %q, %v", got, err)
	}
}

func TestCipherFromEnv_KMSWithoutMasterKey(t *testing.T) {
	c, err := cipherFromEnv(bg, env(map[string]string{"KMS_KEY_NAME": "projects/p/locations/l/keyRings/r/cryptoKeys/k"}), stubClient)
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := c.Encrypt(bg, []byte("x"), who)
	if got, err := c.Decrypt(bg, enc, who); err != nil || string(got) != "x" {
		t.Fatalf("round trip: %q, %v", got, err)
	}
	v1, _ := crypto.Encrypt(testutil.TestKey(5), []byte("old"))
	if _, err := c.Decrypt(bg, v1, who); err == nil {
		t.Fatal("without a master key a v1 value cannot be read")
	}
}

func TestCipherFromEnv_Errors(t *testing.T) {
	kms := "projects/p/locations/l/keyRings/r/cryptoKeys/k"
	failing := func(context.Context) (crypto.KMSClient, error) { return nil, errors.New("no credentials") }
	for name, tc := range map[string]struct {
		env    map[string]string
		client func(context.Context) (crypto.KMSClient, error)
	}{
		"nothing configured":         {nil, stubClient},
		"bad master key":             {map[string]string{"ENCRYPTION_MASTER_KEY": "short"}, stubClient},
		"bad master key beside kms":  {map[string]string{"ENCRYPTION_MASTER_KEY": "short", "KMS_KEY_NAME": kms}, stubClient},
		"kms client cannot be built": {map[string]string{"KMS_KEY_NAME": kms}, failing},
	} {
		if _, err := cipherFromEnv(bg, env(tc.env), tc.client); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
