package domain

// SettlementExecutionResult records the outcome of posting the settlement transfer in Midaz.
type SettlementExecutionResult struct {
	InstallmentID       string `json:"installmentId"`
	MidazSettlementTxID string `json:"midazSettlementTxId"`
	Status              string `json:"status"` // "SUCCESS", "FAILED", "ALREADY_SETTLED"
	ErrorMessage        string `json:"errorMessage,omitempty"`
}
