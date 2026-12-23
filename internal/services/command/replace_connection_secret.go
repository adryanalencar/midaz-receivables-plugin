package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/adapters/providers"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/crypto"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
)

// ErrEmptySecret is returned when the new key is missing.
var ErrEmptySecret = errors.New("replace_connection_secret: secret is required")

// ReplaceConnectionSecretHandler swaps the key of an acquirer connection after checking it with the
// acquirer. Sales, watermark and webhook secret are kept.
type ReplaceConnectionSecretHandler struct {
	repo            domain.IReceivablesRepository
	providerFactory *providers.Factory
	encryptor       crypto.Encryptor
}

// NewReplaceConnectionSecretHandler creates the handler.
func NewReplaceConnectionSecretHandler(repo domain.IReceivablesRepository, providerFactory *providers.Factory, encryptor crypto.Encryptor) *ReplaceConnectionSecretHandler {
	return &ReplaceConnectionSecretHandler{repo: repo, providerFactory: providerFactory, encryptor: encryptor}
}

// Execute validates and stores the new key. Nothing changes when the acquirer refuses it.
func (h *ReplaceConnectionSecretHandler) Execute(ctx context.Context, connectionID, secret string) error {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ErrEmptySecret
	}

	conn, err := h.repo.FindAcquirerConnectionByID(ctx, connectionID)
	if err != nil {
		return fmt.Errorf("replace_connection_secret: %w", err)
	}
	stored, err := decryptConnectionCredentials(h.encryptor, conn)
	if err != nil {
		return fmt.Errorf("replace_connection_secret: %w", err)
	}
	creds := stored.WithSecret(secret)

	provider, err := h.providerFactory.Get(conn.AcquirerType)
	if err != nil {
		return fmt.Errorf("replace_connection_secret: %w", err)
	}
	if err := provider.ValidateCredentials(ctx, &creds); err != nil {
		return fmt.Errorf("replace_connection_secret: credential validation failed: %w", err)
	}

	plain, err := json.Marshal(creds)
	if err != nil {
		return fmt.Errorf("replace_connection_secret: failed to serialize credentials: %w", err)
	}
	encrypted, err := h.encryptor.Encrypt(plain)
	if err != nil {
		return fmt.Errorf("replace_connection_secret: encryption failed: %w", err)
	}
	if err := h.repo.UpdateConnectionCredentials(ctx, conn.ID, encrypted); err != nil {
		return fmt.Errorf("replace_connection_secret: %w", err)
	}
	return nil
}
