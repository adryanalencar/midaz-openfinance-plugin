package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeAccountAlias(t *testing.T) {
	assert.Equal(t, "", NormalizeAccountAlias("  "))
	assert.Equal(t, "@merchant_alpha_of_sicredi", NormalizeAccountAlias("@merchant_alpha/of_sicredi"))
	assert.Equal(t, "bb_operational_acc", NormalizeAccountAlias("bb_operational_acc"))
	assert.Regexp(t, `^[a-zA-Z0-9@:_-]+$`, NormalizeAccountAlias("grupo/loja-01/of_itau"))
}
