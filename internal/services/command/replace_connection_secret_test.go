package command

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/adapters/providers"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/adapters/providers/sumup"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/crypto"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// sumupAccepting returns a SumUp that only recognises the given keys.
func sumupAccepting(t *testing.T, keys ...string) (crypto.Encryptor, *providers.Factory) {
	t.Helper()
	encryptor, err := crypto.NewGCMEncryptor("0123456789abcdef0123456789abcdef")
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slices.Contains(keys, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	factory := providers.NewFactory()
	factory.Register(sumup.NewAdapter(srv.URL, srv.Client()))
	return encryptor, factory
}

func storedConnection(t *testing.T, encryptor crypto.Encryptor, creds domain.ConnectionCredentials) domain.AcquirerConnection {
	t.Helper()
	plain, err := json.Marshal(creds)
	require.NoError(t, err)
	encrypted, err := encryptor.Encrypt(plain)
	require.NoError(t, err)
	return domain.AcquirerConnection{ID: "conn", AcquirerType: domain.AcquirerSumUp, CredentialsEncrypted: encrypted}
}

func TestReplaceConnectionSecret(t *testing.T) {
	encryptor, factory := sumupAccepting(t, "new-key")
	conn := storedConnection(t, encryptor, domain.ConnectionCredentials{APIKey: "old-key", MerchantCode: "M1", WebhookSecret: "hook"})

	t.Run("keeps everything but the key", func(t *testing.T) {
		repo := new(MockRepository)
		repo.On("FindAcquirerConnectionByID", mock.Anything, "conn").Return(&conn, nil)
		var saved string
		repo.On("UpdateConnectionCredentials", mock.Anything, "conn", mock.Anything, domain.ConnectionStatusActive).
			Run(func(args mock.Arguments) { saved = args.String(2) }).Return(nil)

		require.NoError(t, NewReplaceConnectionSecretHandler(repo, factory, encryptor).Execute(context.Background(), "conn", " new-key "))

		creds, err := decryptConnectionCredentials(encryptor, &domain.AcquirerConnection{CredentialsEncrypted: saved})
		require.NoError(t, err)
		assert.Equal(t, &domain.ConnectionCredentials{APIKey: "new-key", MerchantCode: "M1", WebhookSecret: "hook"}, creds)
	})

	for _, secret := range []string{"", "refused"} {
		t.Run("changes nothing with "+secret, func(t *testing.T) {
			repo := new(MockRepository)
			repo.On("FindAcquirerConnectionByID", mock.Anything, "conn").Return(&conn, nil)
			assert.Error(t, NewReplaceConnectionSecretHandler(repo, factory, encryptor).Execute(context.Background(), "conn", secret))
			repo.AssertNotCalled(t, "UpdateConnectionCredentials", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

// Disconnecting erases the key and nothing else, and a new key brings the same connection back.
func TestDisconnectAcquirer(t *testing.T) {
	encryptor, factory := sumupAccepting(t, "new-key")
	conn := storedConnection(t, encryptor, domain.ConnectionCredentials{APIKey: "old-key", MerchantCode: "M1", WebhookSecret: "hook"})
	repo := new(MockRepository)
	repo.On("FindAcquirerConnectionByID", mock.Anything, "conn").Return(&conn, nil)
	repo.On("UpdateConnectionCredentials", mock.Anything, "conn", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			conn.CredentialsEncrypted, conn.Status = args.String(2), args.Get(3).(domain.ConnectionStatus)
		}).Return(nil)
	handler := NewReplaceConnectionSecretHandler(repo, factory, encryptor)
	stored := func() domain.ConnectionCredentials {
		creds, err := decryptConnectionCredentials(encryptor, &conn)
		require.NoError(t, err)
		return *creds
	}

	require.NoError(t, handler.Disconnect(context.Background(), "conn"))
	assert.Equal(t, domain.ConnectionStatusInactive, conn.Status)
	assert.Equal(t, domain.ConnectionCredentials{MerchantCode: "M1", WebhookSecret: "hook"}, stored())

	require.NoError(t, handler.Execute(context.Background(), "conn", "new-key"))
	assert.Equal(t, domain.ConnectionStatusActive, conn.Status)
	assert.Equal(t, domain.ConnectionCredentials{APIKey: "new-key", MerchantCode: "M1", WebhookSecret: "hook"}, stored())
}
