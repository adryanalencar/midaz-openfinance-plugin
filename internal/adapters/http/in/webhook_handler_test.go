package in

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

const testPluggySecret = "whsec_test_0123456789abcdef"

func signPluggy(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(fmt.Sprintf("%d.", ts)))
	mac.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(mac.Sum(nil)))
}

func TestHandlePluggyWebhookEndpoint(t *testing.T) {
	cfg := &bootstrap.Config{PluginHost: "http://localhost:8085"}
	mh := NewManifestHandler(cfg)
	sh := NewSyncHandler(nil, nil)
	wh := NewWebhookHandler(nil, []string{"whsec_old_secret", testPluggySecret})
	now := time.Unix(1795000000, 0)
	wh.now = func() time.Time { return now }
	app := NewRouter(mh, sh, wh, nil, nil, "s3cret", testGatewayToken)

	post := func(body []byte, sig string) int {
		req := httptest.NewRequest(http.MethodPost, "/webhooks/pluggy", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		if sig != "" {
			req.Header.Set("X-Pluggy-Signature", sig)
		}
		resp, err := app.Test(req, -1)
		assert.NoError(t, err)
		return resp.StatusCode
	}

	validJSON := []byte(`{"event": "transactions/created", "eventId": "evt-001", "itemId": "item-001"}`)

	// Signed but invalid JSON / missing event type
	assert.Equal(t, fiber.StatusBadRequest, post([]byte(`invalid-json`), signPluggy(testPluggySecret, now.Unix(), []byte(`invalid-json`))))
	assert.Equal(t, fiber.StatusBadRequest, post([]byte(`{}`), signPluggy(testPluggySecret, now.Unix(), []byte(`{}`))))

	// Valid signature
	assert.Equal(t, fiber.StatusOK, post(validJSON, signPluggy(testPluggySecret, now.Unix(), validJSON)))

	// Unsigned, wrong secret, tampered body, stale timestamp, malformed header
	assert.Equal(t, fiber.StatusUnauthorized, post(validJSON, ""))
	assert.Equal(t, fiber.StatusUnauthorized, post(validJSON, signPluggy("whsec_attacker", now.Unix(), validJSON)))
	assert.Equal(t, fiber.StatusUnauthorized, post(append(validJSON, ' '), signPluggy(testPluggySecret, now.Unix(), validJSON)))
	stale := now.Add(-6 * time.Minute).Unix()
	assert.Equal(t, fiber.StatusUnauthorized, post(validJSON, signPluggy(testPluggySecret, stale, validJSON)))
	assert.Equal(t, fiber.StatusUnauthorized, post(validJSON, "v1=deadbeef"))
}

func TestHandlePluggyWebhook_NoSecretRejectsEverything(t *testing.T) {
	wh := NewWebhookHandler(nil, nil)
	app := NewRouter(nil, nil, wh, nil, nil, "s3cret", testGatewayToken)

	body := []byte(`{"event": "transactions/created"}`)
	req := httptest.NewRequest(http.MethodPost, "/webhooks/pluggy", bytes.NewBuffer(body))
	req.Header.Set("X-Pluggy-Signature", signPluggy("", time.Now().Unix(), body))
	resp, err := app.Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusUnauthorized, resp.StatusCode)
}
