package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/adapters/providers"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/crypto"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/google/uuid"
)

var (
	ErrMissingReceivablesAccountID = errors.New("create_acquirer_connection: receivables_account_id is required")
	ErrUnsupportedAcquirerType     = errors.New("create_acquirer_connection: acquirer type is not supported")
	// ErrDuplicateConnection protects the ledger: the same acquirer account connected twice would have
	// every sale posted twice.
	ErrDuplicateConnection = errors.New("acquirer account is already connected")
	// ErrDisconnectedConnection: the new key may open an account that was disconnected, which the erased
	// key can no longer tell. That one has to be reconnected, or its sales would be posted twice.
	ErrDisconnectedConnection = errors.New("this acquirer has a disconnected connection: reconnect it, or send anotherAccount for a different account")
)

type CreateAcquirerConnectionInput struct {
	ReceivablesAccountID string                       `json:"receivablesAccountId"`
	Acquirer             domain.AcquirerType          `json:"acquirer"`
	DisplayName          string                       `json:"displayName"`
	Credentials          domain.ConnectionCredentials `json:"credentials"`
	WebhookSecret        string                       `json:"webhookSecret,omitempty"`
	AutoSyncEnabled      bool                         `json:"autoSyncEnabled"`
	SyncIntervalMinutes  int                          `json:"syncIntervalMinutes"`
	AgreedRates          []domain.AgreedRate          `json:"agreedRates"`
	Metadata             map[string]any               `json:"metadata,omitempty"`
	AnotherAccount       bool                         `json:"anotherAccount,omitempty"` // see ErrDisconnectedConnection
}

type CreateAcquirerConnectionHandler struct {
	repo            domain.IReceivablesRepository
	providerFactory *providers.Factory
	encryptor       crypto.Encryptor
}

func NewCreateAcquirerConnectionHandler(
	repo domain.IReceivablesRepository,
	providerFactory *providers.Factory,
	encryptor crypto.Encryptor,
) *CreateAcquirerConnectionHandler {
	return &CreateAcquirerConnectionHandler{
		repo:            repo,
		providerFactory: providerFactory,
		encryptor:       encryptor,
	}
}

func (h *CreateAcquirerConnectionHandler) Execute(ctx context.Context, input CreateAcquirerConnectionInput) (*domain.AcquirerConnection, error) {
	if strings.TrimSpace(input.ReceivablesAccountID) == "" {
		return nil, ErrMissingReceivablesAccountID
	}

	if err := domain.ValidateAgreedRates(input.AgreedRates); err != nil {
		return nil, fmt.Errorf("create_acquirer_connection: %w", err)
	}

	// 1. Verify that the parent ReceivablesAccount exists
	acc, err := h.repo.FindReceivablesAccountByID(ctx, input.ReceivablesAccountID)
	if err != nil {
		return nil, fmt.Errorf("create_acquirer_connection: failed looking up parent account: %w", err)
	}
	if acc == nil {
		return nil, fmt.Errorf("create_acquirer_connection: receivables account %s not found", input.ReceivablesAccountID)
	}

	// 2. Resolve Acquirer Provider adapter
	provider, err := h.providerFactory.Get(input.Acquirer)
	if err != nil {
		return nil, fmt.Errorf("create_acquirer_connection: %w", err)
	}

	// 3. Validate credentials directly with the Acquirer
	if err := provider.ValidateCredentials(ctx, &input.Credentials); err != nil {
		return nil, fmt.Errorf("create_acquirer_connection: credential validation failed: %w", err)
	}

	if err := h.refuseDuplicate(ctx, input); err != nil {
		return nil, err
	}

	// 4. Encrypt credentials at rest using AES-256-GCM AEAD
	credBytes, err := json.Marshal(input.Credentials)
	if err != nil {
		return nil, fmt.Errorf("create_acquirer_connection: failed to serialize credentials: %w", err)
	}

	encryptedCreds, err := h.encryptor.Encrypt(credBytes)
	if err != nil {
		return nil, fmt.Errorf("create_acquirer_connection: encryption failed: %w", err)
	}

	displayName := input.DisplayName
	if displayName == "" {
		displayName = string(input.Acquirer)
	}

	syncInterval := input.SyncIntervalMinutes
	if syncInterval <= 0 {
		syncInterval = 60
	}

	now := time.Now().UTC()
	conn := &domain.AcquirerConnection{
		ID:                   uuid.NewString(),
		ReceivablesAccountID: input.ReceivablesAccountID,
		AcquirerType:         input.Acquirer,
		DisplayName:          displayName,
		CredentialsEncrypted: encryptedCreds,
		Status:               domain.ConnectionStatusActive,
		AutoSyncEnabled:      input.AutoSyncEnabled,
		SyncIntervalMinutes:  syncInterval,
		AgreedRates:          input.AgreedRates,
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	if err := h.repo.CreateAcquirerConnection(ctx, conn); err != nil {
		return nil, fmt.Errorf("create_acquirer_connection: failed to save connection: %w", err)
	}

	return conn, nil
}

func (h *CreateAcquirerConnectionHandler) refuseDuplicate(ctx context.Context, input CreateAcquirerConnectionInput) error {
	connections, err := h.repo.ListConnectionsByAccountID(ctx, input.ReceivablesAccountID)
	if err != nil {
		return fmt.Errorf("create_acquirer_connection: failed listing connections: %w", err)
	}
	for i := range connections {
		if connections[i].AcquirerType != input.Acquirer {
			continue
		}
		stored, err := decryptConnectionCredentials(h.encryptor, &connections[i])
		if err != nil {
			return fmt.Errorf("create_acquirer_connection: %w", err)
		}
		if stored.SameAccount(&input.Credentials) {
			return fmt.Errorf("create_acquirer_connection: %w", ErrDuplicateConnection)
		}
		if connections[i].Status == domain.ConnectionStatusInactive && !input.AnotherAccount {
			return fmt.Errorf("create_acquirer_connection: %w", ErrDisconnectedConnection)
		}
	}
	return nil
}
