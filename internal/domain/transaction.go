package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// CreditDebitType represents the direction of the transaction from the bank perspective.
type CreditDebitType string

const (
	CreditDebitCredit CreditDebitType = "CREDITO"
	CreditDebitDebit  CreditDebitType = "DEBITO"
)

// OpeningBalancePrefix starts the ID of the line that brings what the account had before the import.
const OpeningBalancePrefix = "opening-"

// BankTransaction represents a normalized banking transaction received from any provider.
type BankTransaction struct {
	ID               string          `json:"id"`
	AccountID        string          `json:"accountId"`
	Amount           decimal.Decimal `json:"amount"`
	CreditDebitType  CreditDebitType `json:"creditDebitType"`
	Description      string          `json:"description"`
	PayerDocument    string          `json:"payerDocument,omitempty"` // CNPJ of who sent a credit, see CompanyDocument
	CounterpartyName string          `json:"counterpartyName,omitempty"` // who sent a credit or received a debit, when the bank informs it
	PaymentType      string          `json:"paymentType"`                // PIX, TED, BOLETO... as the provider names it
	Currency         string          `json:"currency"`
	TransactionDate  time.Time       `json:"transactionDate"`
	BookingDateTime  time.Time       `json:"bookingDateTime"`
	RawMetadata      map[string]any  `json:"rawMetadata,omitempty"`

	// Pending: blocked, scheduled or still being processed by the bank. It may change or never happen.
	Pending bool `json:"pending,omitempty"`
}

// TransactionPage represents a paginated list of bank transactions.
type TransactionPage struct {
	Transactions []BankTransaction `json:"transactions"`
	CurrentPage  int               `json:"currentPage"`
	TotalPages   int               `json:"totalPages"`
	TotalRecords int               `json:"totalRecords"`
}

// BankAccount represents an external bank account discovered through Open Finance.
type BankAccount struct {
	ID          string `json:"id"`
	BrandName   string `json:"brandName"`
	CompeCode   string `json:"compeCode"`
	BranchCode  string `json:"branchCode"`
	Number      string `json:"number"`
	CheckDigit  string `json:"checkDigit"`
	Type        string `json:"type"`
	Currency    string `json:"currency"`

	Balance *decimal.Decimal `json:"balance,omitempty"` // nil when the provider does not inform it
}
