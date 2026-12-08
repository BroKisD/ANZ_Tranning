package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"anz-training/crypto"

	kms "cloud.google.com/go/kms/apiv1"
)

// cipherFromEnv picks how stored credentials are encrypted.
//
//	KMS_KEY_NAME set   envelope encryption: a Cloud KMS key wraps a DEK per value.
//	                   ENCRYPTION_MASTER_KEY, if also set, only reads older values.
//	KMS_KEY_NAME unset the original single master key (ENCRYPTION_MASTER_KEY, required).
func cipherFromEnv(ctx context.Context, getenv func(string) string, newKMS func(context.Context) (crypto.KMSClient, error)) (crypto.Cipher, error) {
	var legacy crypto.Cipher
	if raw := getenv("ENCRYPTION_MASTER_KEY"); strings.TrimSpace(raw) != "" {
		key, err := crypto.LoadMasterKey(raw)
		if err != nil {
			return nil, err
		}
		legacy = crypto.NewMasterKeyCipher(key)
	}

	keyName := strings.TrimSpace(getenv("KMS_KEY_NAME"))
	if keyName == "" {
		if legacy == nil {
			return nil, errors.New("set KMS_KEY_NAME or ENCRYPTION_MASTER_KEY to encrypt stored credentials")
		}
		return legacy, nil
	}
	client, err := newKMS(ctx)
	if err != nil {
		return nil, fmt.Errorf("cloud kms client: %w", err)
	}
	return crypto.NewEnvelopeCipher(crypto.NewKMSWrapper(client, keyName), legacy), nil
}

// dialKMS opens a Cloud KMS client with the service's default credentials.
func dialKMS(ctx context.Context) (crypto.KMSClient, error) {
	return kms.NewKeyManagementClient(ctx)
}
