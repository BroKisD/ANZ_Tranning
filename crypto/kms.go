package crypto

import (
	"context"
	"errors"
	"fmt"

	"cloud.google.com/go/kms/apiv1/kmspb"
	gax "github.com/googleapis/gax-go/v2"
)

// KMSClient is the part of *kms.KeyManagementClient the wrapper uses.
type KMSClient interface {
	Encrypt(ctx context.Context, req *kmspb.EncryptRequest, opts ...gax.CallOption) (*kmspb.EncryptResponse, error)
	Decrypt(ctx context.Context, req *kmspb.DecryptRequest, opts ...gax.CallOption) (*kmspb.DecryptResponse, error)
}

// KMSWrapper wraps DEKs with a Cloud KMS symmetric key (the KEK). The key never
// leaves KMS, and every wrap and unwrap is recorded in Cloud Audit Logs.
type KMSWrapper struct {
	client  KMSClient
	keyName string // projects/*/locations/*/keyRings/*/cryptoKeys/*
}

// NewKMSWrapper returns a KeyWrapper for the CryptoKey keyName. KMS rotates the
// key by adding versions to it; the CryptoKey name stays the same.
func NewKMSWrapper(client KMSClient, keyName string) *KMSWrapper {
	return &KMSWrapper{client: client, keyName: keyName}
}

func (w *KMSWrapper) Wrap(ctx context.Context, dek, aad []byte) (string, []byte, error) {
	if w.keyName == "" {
		return "", nil, errors.New("kms key name is empty")
	}
	resp, err := w.client.Encrypt(ctx, &kmspb.EncryptRequest{Name: w.keyName, Plaintext: dek, AdditionalAuthenticatedData: aad})
	if err != nil {
		return "", nil, fmt.Errorf("kms encrypt: %w", err)
	}
	return w.keyName, resp.Ciphertext, nil
}

// Unwrap uses keyName from the stored value, not the active key, so values
// wrapped by an earlier key keep working until they are re-wrapped.
func (w *KMSWrapper) Unwrap(ctx context.Context, keyName string, wrapped, aad []byte) ([]byte, error) {
	resp, err := w.client.Decrypt(ctx, &kmspb.DecryptRequest{Name: keyName, Ciphertext: wrapped, AdditionalAuthenticatedData: aad})
	if err != nil {
		return nil, fmt.Errorf("kms decrypt: %w", err)
	}
	return resp.Plaintext, nil
}
