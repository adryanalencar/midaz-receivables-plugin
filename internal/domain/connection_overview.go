package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// SalesFeeWindowDays is the period of ConnectionOverview.RecentSales.
const SalesFeeWindowDays = 30

// ConnectionOverview is a connection plus what it still has to pay and what it charged lately.
type ConnectionOverview struct {
	AcquirerConnection
	Receivable  ReceivableSummary `json:"receivable"`
	RecentSales SalesSummary      `json:"recentSales"`
}

// ReceivableSummary covers the installments not settled yet, in net amounts.
type ReceivableSummary struct {
	Amount        decimal.Decimal  `json:"amount"` // includes the overdue ones
	OverdueAmount decimal.Decimal  `json:"overdueAmount"`
	NextDate      *time.Time       `json:"nextDate,omitempty"` // first expected date from today on
	NextAmount    *decimal.Decimal `json:"nextAmount,omitempty"`
}

// SalesSummary covers the sales of the last SalesFeeWindowDays days, without the cancelled ones.
type SalesSummary struct {
	Count       int             `json:"count"`
	GrossAmount decimal.Decimal `json:"grossAmount"`
	FeeAmount   decimal.Decimal `json:"feeAmount"`
}
