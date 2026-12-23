package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCompanyDocument(t *testing.T) {
	assert.Equal(t, "16668076000120", CompanyDocument("16.668.076/0001-20"))
	assert.Equal(t, "12ABC34501DE35", CompanyDocument("12.abc.345/01de-35"))
	assert.Empty(t, CompanyDocument("123.456.789-09"), "a CPF must not be kept")
	assert.Empty(t, CompanyDocument(""))
}
