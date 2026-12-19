package pluggy

import (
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
