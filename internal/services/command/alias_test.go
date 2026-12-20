package command

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSlugify(t *testing.T) {
	assert.Equal(t, "itau_unibanco", Slugify("Itaú Unibanco"))
	assert.Equal(t, "banco_do_brasil", Slugify("  Banco do Brasil  "))
	assert.Equal(t, "acai_s_a", Slugify("Açaí S/A"))
}

func TestNormalizeAlias(t *testing.T) {
	a, err := NormalizeAlias("merchant_alpha_of_sicredi")
	assert.NoError(t, err)
	assert.Equal(t, "@merchant_alpha_of_sicredi", a)

	for _, bad := range []string{"@merchant/alpha", "@a b", "@external_x", "@", ""} {
		_, err := NormalizeAlias(bad)
		assert.Error(t, err, bad)
	}
}

func TestNormalizeCNPJ(t *testing.T) {
	d, err := NormalizeCNPJ("11.222.333/0001-81")
	assert.NoError(t, err)
	assert.Equal(t, "11222333000181", d)
	assert.Equal(t, "11.222.333/0001-81", FormatCNPJ(d))

	for _, bad := range []string{"11222333000182", "1122233300018", "00000000000000"} {
		_, err := NormalizeCNPJ(bad)
		assert.Error(t, err, bad)
	}
}
