// Package handler contains the HTTP handlers for the AI app builder API.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"anz-training/crypto"
	"anz-training/helper"
	"anz-training/model"
)

const maxIntegrationBody = 64 << 10

// IntegrationStore is the persistence the integration handlers need.
type IntegrationStore interface {
	UpsertIntegration(ctx context.Context, in *model.UserIntegration) error
	GetIntegration(ctx context.Context, userID, provider string) (*model.UserIntegration, error)
	ListIntegrations(ctx context.Context, userID string) ([]model.UserIntegration, error)
}

// SecretStore keeps BYOK secrets outside MySQL and returns a reference path.
type SecretStore interface {
	PutSecret(ctx context.Context, secretID, value string) (ref string, err error)
}

// OwnerResolver validates a GitHub token and returns the login it belongs to.
type OwnerResolver func(ctx context.Context, token string) (string, error)

// UserIDFunc identifies the caller. Real session auth plugs in here.
type UserIDFunc func(r *http.Request) (string, error)

// HeaderUserID reads the caller from X-User-ID. Only safe behind the API-key
// middleware until real user auth exists.
func HeaderUserID(r *http.Request) (string, error) {
	id := strings.TrimSpace(r.Header.Get("X-User-ID"))
	if id == "" {
		return "", errors.New("missing user")
	}
	return id, nil
}

type IntegrationHandler struct {
	store   IntegrationStore
	secrets SecretStore // may be nil: BYOK then rejected
	cipher  crypto.Cipher
	userID  UserIDFunc
	owner   OwnerResolver // may be nil: the token is then not verified and owner must be supplied
}

func NewIntegrationHandler(store IntegrationStore, secrets SecretStore, cipher crypto.Cipher, userID UserIDFunc, owner OwnerResolver) *IntegrationHandler {
	return &IntegrationHandler{store: store, secrets: secrets, cipher: cipher, userID: userID, owner: owner}
}

func (h *IntegrationHandler) save(ctx context.Context, userID, provider string, creds any) error {
	plain, err := json.Marshal(creds)
	if err != nil {
		return err
	}
	enc, err := h.cipher.Encrypt(ctx, plain, crypto.AAD(userID, provider))
	if err != nil {
		return err
	}
	return h.store.UpsertIntegration(ctx, &model.UserIntegration{
		ID: helper.NewID(), UserID: userID, Provider: provider, EncryptedCredentials: enc,
	})
}

type githubReq struct {
	Token string `json:"token"` // Personal Access Token
	Owner string `json:"owner"` // optional: an organization to create repos in (default: the token's user)
}

// ConnectGitHub handles POST /api/integrations/github: it verifies the PAT with
// GitHub and stores it encrypted (provider = 'github'). The token is never returned.
func (h *IntegrationHandler) ConnectGitHub(w http.ResponseWriter, r *http.Request) {
	userID, err := h.userID(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req githubReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxIntegrationBody)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.Token, req.Owner = strings.TrimSpace(req.Token), strings.TrimSpace(req.Owner)
	if req.Token == "" {
		writeErr(w, http.StatusUnprocessableEntity, "token is required")
		return
	}
	owner := req.Owner
	if h.owner != nil {
		login, err := h.owner(r.Context(), req.Token) // also proves the token is valid
		if err != nil {
			log.Printf("verify github token: %v", err) // never log the token
			writeErr(w, http.StatusUnprocessableEntity, "github rejected the token")
			return
		}
		if owner == "" {
			owner = login
		}
	}
	if owner == "" {
		writeErr(w, http.StatusUnprocessableEntity, "owner is required")
		return
	}
	if err := h.save(r.Context(), userID, model.ProviderGitHub, model.GitHubCreds{Owner: owner, Token: req.Token}); err != nil {
		log.Printf("save github integration: %v", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider": model.ProviderGitHub, "configured": true, "owner": owner})
}

type gcpReq struct {
	ProjectID       string `json:"project_id"`
	Region          string `json:"region"`
	ArtifactRepo    string `json:"artifact_repo"`
	WIFProvider     string `json:"wif_provider"`
	ServiceAccount  string `json:"service_account"`
	AnthropicAPIKey string `json:"anthropic_api_key"` // optional BYOK; never stored in MySQL
}

// UpsertIntegration handles POST /api/integrations (GCP WIF config, optional BYOK key).
func (h *IntegrationHandler) UpsertIntegration(w http.ResponseWriter, r *http.Request) {
	userID, err := h.userID(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req gcpReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxIntegrationBody)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.ProjectID == "" || req.Region == "" || req.WIFProvider == "" || req.ServiceAccount == "" {
		writeErr(w, http.StatusUnprocessableEntity, "project_id, region, wif_provider and service_account are required")
		return
	}
	if req.ArtifactRepo == "" {
		req.ArtifactRepo = "ai-apps"
	}
	creds := model.GCPCreds{
		ProjectID: req.ProjectID, Region: req.Region, ArtifactRepo: req.ArtifactRepo,
		WIFProvider: req.WIFProvider, ServiceAccount: req.ServiceAccount,
	}

	if req.AnthropicAPIKey != "" {
		if h.secrets == nil {
			writeErr(w, http.StatusUnprocessableEntity, "BYOK is not enabled")
			return
		}
		ref, err := h.secrets.PutSecret(r.Context(), "anthropic-key-"+userID, req.AnthropicAPIKey)
		if err != nil {
			log.Printf("store anthropic key: %v", err) // never log the key
			writeErr(w, http.StatusBadGateway, "could not store api key")
			return
		}
		creds.AnthropicSecretRef = ref
	} else {
		prev, err := h.loadGCP(r.Context(), userID)
		if err != nil {
			// never save over a config we could not read: that would drop the stored BYOK ref
			log.Printf("load existing gcp integration: %v", err)
			writeErr(w, http.StatusInternalServerError, "internal error")
			return
		}
		if prev != nil {
			creds.AnthropicSecretRef = prev.AnthropicSecretRef // keep existing BYOK ref
		}
	}

	if err := h.save(r.Context(), userID, model.ProviderGCP, creds); err != nil {
		log.Printf("save gcp integration: %v", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider": model.ProviderGCP, "configured": true, "byok": creds.AnthropicSecretRef != ""})
}

// loadGCP returns the user's stored GCP config, or nil when none exists.
func (h *IntegrationHandler) loadGCP(ctx context.Context, userID string) (*model.GCPCreds, error) {
	in, err := h.store.GetIntegration(ctx, userID, model.ProviderGCP)
	if errors.Is(err, model.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	plain, err := h.cipher.Decrypt(ctx, in.EncryptedCredentials, crypto.AAD(userID, model.ProviderGCP))
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	var c model.GCPCreds
	if err := json.Unmarshal(plain, &c); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	return &c, nil
}

// ListIntegrations handles GET /api/integrations. It only reports which
// providers are configured; credentials are never returned.
func (h *IntegrationHandler) ListIntegrations(w http.ResponseWriter, r *http.Request) {
	userID, err := h.userID(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	items, err := h.store.ListIntegrations(r.Context(), userID)
	if err != nil {
		log.Printf("list integrations: %v", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	type view struct {
		Provider   string `json:"provider"`
		Configured bool   `json:"configured"`
		CreatedAt  any    `json:"created_at"`
	}
	out := make([]view, 0, len(items))
	for _, it := range items {
		out = append(out, view{it.Provider, true, it.CreatedAt})
	}
	writeJSON(w, http.StatusOK, out)
}
