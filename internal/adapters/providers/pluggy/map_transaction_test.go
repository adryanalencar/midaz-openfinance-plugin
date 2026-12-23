package pluggy

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMapRawTransaction_Dates(t *testing.T) {
	tx, err := mapRawTransaction(RawPluggyTransaction{ID: "t1", Amount: 10, Date: "2026-11-19"}, "acc")
	require.NoError(t, err)
	assert.Equal(t, 2026, tx.TransactionDate.Year())

	_, err = mapRawTransaction(RawPluggyTransaction{ID: "t2", Amount: 10, Date: "19/11/2026"}, "acc")
	require.Error(t, err)
}

func TestMapRawTransaction_PayerDocument(t *testing.T) {
	const payment = `"paymentData":{"paymentMethod":"TED","payer":{"name":"SUMUP","documentNumber":{"type":"CNPJ","value":"16.668.076/0001-20"}}}`
	for name, tc := range map[string]struct{ fields, want string }{
		"company":            {`"type":"CREDIT",` + payment, "16668076000120"},
		"debit":              {`"type":"DEBIT",` + payment, ""},
		"person":             {`"type":"CREDIT","paymentData":{"payer":{"documentNumber":{"type":"CPF","value":"123.456.789-09"}}}`, ""},
		"no document":        {`"type":"CREDIT","paymentData":{"payer":{"documentNumber":null}}`, ""},
		"no payer":           {`"type":"CREDIT","paymentData":{"payer":null}`, ""},
		"no payment details": {`"type":"CREDIT","paymentData":null`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var raw RawPluggyTransaction
			require.NoError(t, json.Unmarshal([]byte(`{"id":"t1","amount":10,"date":"2026-11-19",`+tc.fields+`}`), &raw))
			tx, err := mapRawTransaction(raw, "acc")
			require.NoError(t, err)
			assert.Equal(t, tc.want, tx.PayerDocument)
		})
	}
}

func TestMapRawTransaction_CounterpartyAndType(t *testing.T) {
	const parties = `"paymentData":{"paymentMethod":"PIX","payer":{"name":" Maria Souza "},"receiver":{"name":"Padaria Sol"}}`
	for name, tc := range map[string]struct{ fields, who, kind string }{
		"credit shows who sent":        {`"type":"CREDIT",` + parties, "Maria Souza", "PIX"},
		"debit shows who received":     {`"type":"DEBIT",` + parties, "Padaria Sol", "PIX"},
		"debit falls back to merchant": {`"type":"DEBIT","operationType":"CARTAO","merchant":{"name":null,"businessName":"Mercado Bom"}`, "Mercado Bom", "CARTAO"},
		"nothing informed":             {`"type":"CREDIT","operationType":null,"merchant":null,"paymentData":null`, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var raw RawPluggyTransaction
			require.NoError(t, json.Unmarshal([]byte(`{"id":"t1","amount":10,"date":"2026-11-19",`+tc.fields+`}`), &raw))
			tx, err := mapRawTransaction(raw, "acc")
			require.NoError(t, err)
			assert.Equal(t, tc.who, tx.CounterpartyName)
			assert.Equal(t, tc.kind, tx.PaymentType)
		})
	}
}
