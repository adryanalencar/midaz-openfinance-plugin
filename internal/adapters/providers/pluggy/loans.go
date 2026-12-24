package pluggy

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/shopspring/decimal"
)

// maxLoanPages stops a page count that makes no sense.
const maxLoanPages = 50

// rawLoan is the wire representation of a contract in GET /loans.
type rawLoan struct {
	ID             string           `json:"id"`
	ContractNumber string           `json:"contractNumber"`
	IPOC           string           `json:"ipocCode"`
	ProductName    string           `json:"productName"`
	Kind           string           `json:"kind"`
	Date           string           `json:"date"`
	ContractDate   string           `json:"contractDate"`
	DueDate        string           `json:"dueDate"`
	FirstDue       string           `json:"firstInstallmentDueDate"`
	Amount         *decimal.Decimal `json:"contractAmount"`
	Periodicity    string           `json:"installmentPeriodicity"`
	CET            *decimal.Decimal `json:"CET"`
	System         string           `json:"amortizationScheduled"`
	InterestRates  []struct {
		Periodicity string           `json:"taxPeriodicity"` // MONTHLY or YEARLY
		Indexer     string           `json:"referentialRateIndexerType"`
		SubIndexer  string           `json:"referentialRateIndexerSubType"`
		PreFixed    *decimal.Decimal `json:"preFixedRate"` // 1 is 100%
	} `json:"interestRates"`
	Installments *struct {
		TotalUnit string `json:"typeNumberOfInstallments"` // DAY, WEEK, MONTH or YEAR
		Total     int    `json:"totalNumberOfInstallments"`
		Paid      *int   `json:"paidInstallments"`
		Due       *int   `json:"dueInstallments"`
		PastDue   *int   `json:"pastDueInstallments"`
		Balloon   []any  `json:"balloonPayments"`
	} `json:"installments"`
	Payments *struct {
		Balance  *decimal.Decimal `json:"contractOutstandingBalance"`
		Releases []struct {
			Extra  bool             `json:"isOverParcelPayment"`
			Date   string           `json:"paidDate"`
			Amount *decimal.Decimal `json:"paidAmount"`
		} `json:"releases"`
	} `json:"payments"`
}

// ListLoans retrieves the credit contracts of an item.
func (c *PluggyClient) ListLoans(ctx context.Context, itemID string) ([]domain.BankLoan, error) {
	if err := c.Authenticate(ctx); err != nil {
		return nil, err
	}

	loans := []domain.BankLoan{}
	for page := 1; page <= maxLoanPages; page++ {
		results, pages, err := c.loansPage(ctx, itemID, page)
		if err != nil {
			return nil, err
		}
		for _, raw := range results {
			loans = append(loans, mapRawLoan(raw))
		}
		if page >= pages {
			break
		}
	}
	return loans, nil
}

func (c *PluggyClient) loansPage(ctx context.Context, itemID string, page int) ([]rawLoan, int, error) {
	reqURL := fmt.Sprintf("%s/loans?itemId=%s&page=%d", c.cfg.PluggyBaseURL, url.QueryEscape(itemID), page)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("X-API-KEY", c.currentAPIKey())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("pluggy loans fetch failed: status %d", resp.StatusCode)
	}

	var body struct {
		TotalPages int       `json:"totalPages"`
		Results    []rawLoan `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, 0, err
	}
	return body.Results, body.TotalPages, nil
}

func mapRawLoan(raw rawLoan) domain.BankLoan {
	loan := domain.BankLoan{
		ID:             firstFilled(raw.IPOC, raw.ID),
		ProductName:    raw.ProductName,
		Kind:           raw.Kind,
		ContractNumber: raw.ContractNumber,
		System:         raw.System,
		Periodicity:    raw.Periodicity,
		Amount:         raw.Amount,
		TotalCost:      raw.CET,
		ContractDate:   raw.ContractDate,
		FirstDue:       raw.FirstDue,
		LastDue:        raw.DueDate,
		UpdatedAt:      raw.Date,
	}

	for _, r := range raw.InterestRates {
		switch r.Indexer {
		case "", "SEM_INDEXADOR_TAXA", "PRE_FIXADO":
		default:
			if loan.Indexer = r.SubIndexer; loan.Indexer == "" || loan.Indexer == "SEM_SUB_INDEXADOR" {
				loan.Indexer = r.Indexer
			}
		}
		switch {
		case r.PreFixed == nil:
		case r.Periodicity == "MONTHLY" && loan.MonthlyRate == nil:
			loan.MonthlyRate = r.PreFixed
		case r.Periodicity == "YEARLY" && loan.YearlyRate == nil:
			loan.YearlyRate = r.PreFixed
		}
	}

	if in := raw.Installments; in != nil {
		loan.Paid = in.Paid
		loan.Balloon = len(in.Balloon) > 0
		loan.Total = months(in.Total, in.TotalUnit)
		if in.Due != nil || in.PastDue != nil {
			remaining := 0
			for _, n := range []*int{in.Due, in.PastDue} {
				if n != nil {
					remaining += *n
				}
			}
			loan.Remaining = &remaining
		}
	}

	if raw.Payments != nil {
		loan.Balance = raw.Payments.Balance
		latest := ""
		for _, r := range raw.Payments.Releases {
			if !r.Extra && r.Amount != nil && r.Date >= latest { // ISO dates sort as text
				loan.LastPaid, latest = r.Amount, r.Date
			}
		}
	}
	return loan
}

// months translates the term of a contract.
func months(n int, unit string) int {
	perMonth := map[string]float64{"DAY": 1.0 / 30, "WEEK": 7.0 / 30, "MONTH": 1, "YEAR": 12}[unit] // 0 without a total period
	return int(math.Round(float64(n) * perMonth))
}
