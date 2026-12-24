package domain

import (
	"context"

	"github.com/shopspring/decimal"
)

// BankLoan is a credit contract of the account holder, as the bank describes it. Banks leave most fields out. Rates are
// fractions: 0.02 is 2%.
type BankLoan struct {
	ID             string           `json:"id"` // the IPOC code of the contract, which survives a new connection, or the provider's id
	Bank           string           `json:"bank"`
	ProductName    string           `json:"productName"`
	Kind           string           `json:"kind"` // LOAN, FINANCING, INVOICE_FINANCING or UNARRANGED_ACCOUNT_OVERDRAFT
	ContractNumber string           `json:"contractNumber,omitempty"`
	System         string           `json:"system,omitempty"`      // PRICE, SAC, SAM, WITHOUT_AMORTIZATION_SYSTEM or OTHERS
	Periodicity    string           `json:"periodicity,omitempty"` // MONTHLY, WEEKLY...
	Amount         *decimal.Decimal `json:"amount,omitempty"`
	Balance        *decimal.Decimal `json:"balance,omitempty"` // what settles it
	MonthlyRate    *decimal.Decimal `json:"monthlyRate,omitempty"`
	YearlyRate     *decimal.Decimal `json:"yearlyRate,omitempty"`
	Indexer        string           `json:"indexer,omitempty"`   // CDI, IPCA...; the rate comes on top of it
	TotalCost      *decimal.Decimal `json:"totalCost,omitempty"` // CET, a year
	ContractDate   string           `json:"contractDate,omitempty"`
	FirstDue       string           `json:"firstDue,omitempty"`
	LastDue        string           `json:"lastDue,omitempty"`
	Total          int              `json:"total,omitempty"` // months
	Paid           *int             `json:"paid,omitempty"`
	Remaining      *int             `json:"remaining,omitempty"`
	Balloon        bool             `json:"balloon,omitempty"`  // has payments out of the regular installments
	LastPaid       *decimal.Decimal `json:"lastPaid,omitempty"` // the last regular installment paid
	UpdatedAt      string           `json:"updatedAt,omitempty"`
}

// LoanProvider is implemented by providers that read the credit contracts behind a consent.
type LoanProvider interface {
	ListLoans(ctx context.Context, consentID string) ([]BankLoan, error)
}
