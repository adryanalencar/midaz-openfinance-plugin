package command

import (
	"testing"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/stretchr/testify/assert"
)

func TestConnectionStatus(t *testing.T) {
	assert.Equal(t, "ACTIVE", connectionStatus(pluggy.ItemStatusUpdated))
	assert.Equal(t, "ACTIVE", connectionStatus(pluggy.ItemStatusUpdating))
	assert.Equal(t, "LOGIN_ERROR", connectionStatus(pluggy.ItemStatusLoginError))
}
