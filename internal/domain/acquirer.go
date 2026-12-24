package domain

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// ErrWebhookUnauthorized is returned by an adapter when an inbound webhook does
// not carry a valid signature/credential for its connection. Handlers must map
// it to HTTP 401 and never process the payload.
var ErrWebhookUnauthorized = errors.New("webhook: missing or invalid signature")

// ErrSalesNotReady is returned by an adapter, along with the sales it could read, when the acquirer has not
// closed part of the period yet. It is not a failure: the rest has to be asked for later.
var ErrSalesNotReady = errors.New("acquirer: sales of the period are not ready yet")

type AcquirerType string

const (
	AcquirerSumUp   AcquirerType = "SUMUP"
	AcquirerPagBank AcquirerType = "PAGBANK"
	AcquirerAditum  AcquirerType = "ADITUM"
)

func (a AcquirerType) String() string {
	return string(a)
}

// AcquirerInternalAccountAlias returns the internal liquidity account alias for an acquirer (e.g. "@acquirer_sumup").
func AcquirerInternalAccountAlias(acquirer AcquirerType) string {
	return fmt.Sprintf("@acquirer_%s", strings.ToLower(string(acquirer)))
}

// AcquirerProvider defines the contract required for any payment acquirer adapter.
type AcquirerProvider interface {
	Type() AcquirerType
	ValidateCredentials(ctx context.Context, creds *ConnectionCredentials) error
	FetchSales(ctx context.Context, creds *ConnectionCredentials, filter SalesFilter) ([]Sale, error)
	FetchPayoutSchedule(ctx context.Context, creds *ConnectionCredentials, filter PayoutFilter) ([]PayoutSchedule, error)
	ParseWebhook(ctx context.Context, creds *ConnectionCredentials, headers map[string]string, body []byte) (*WebhookEvent, error)
}

// SaleCompleter is implemented by the adapters whose listing of sales leaves out the fee, the card or the customer. It is
// called once for each new sale, because it costs one request to the acquirer.
type SaleCompleter interface {
	CompleteSale(ctx context.Context, creds *ConnectionCredentials, sale *Sale) error
}

type SalesFilter struct {
	StartDate time.Time
	EndDate   time.Time
	Limit     int
	Cursor    string
}

type PayoutFilter struct {
	StartDate time.Time
	EndDate   time.Time
}

type PayoutSchedule struct {
	Acquirer               AcquirerType    `json:"acquirer"`
	PayoutID               string          `json:"payoutId"`
	ExpectedSettlementDate time.Time       `json:"expectedSettlementDate"`
	GrossAmount            decimal.Decimal `json:"grossAmount"`
	FeeAmount              decimal.Decimal `json:"feeAmount"`
	NetAmount              decimal.Decimal `json:"netAmount"`
	AssociatedNSUs         []string        `json:"associatedNsus"`
}

// Webhook event types produced by AcquirerProvider.ParseWebhook.
const (
	WebhookEventSaleCreated   = "SALE_CREATED"
	WebhookEventIgnored       = "IGNORED" // a payment not made yet, or refused: comes without a sale
	WebhookEventSaleCancelled = "SALE_CANCELLED"
	WebhookEventChargeback    = "CHARGEBACK"
)

type WebhookEvent struct {
	Type     string          `json:"type"` // "SALE_CREATED", "SALE_CANCELLED", "CHARGEBACK", "PAYOUT_COMPLETED"
	RawEvent string          `json:"rawEvent"`
	Sale     *Sale           `json:"sale,omitempty"`
	Payout   *PayoutSchedule `json:"payout,omitempty"`
}
