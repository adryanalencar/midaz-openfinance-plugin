package pluggy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// SignatureHeader is the header Pluggy sets on every webhook delivery when the
// application has a signing secret configured.
const SignatureHeader = "X-Pluggy-Signature"

// SignatureTolerance is the maximum clock skew accepted between the signature
// timestamp and the local clock (limits replay of captured deliveries).
const SignatureTolerance = 5 * time.Minute

// ErrInvalidSignature is returned when a webhook delivery cannot be proven to come from Pluggy.
var ErrInvalidSignature = errors.New("pluggy: invalid webhook signature")

// VerifyWebhookSignature checks a "t=<unix>,v1=<hex>" header against the raw
// request body. v1 is the lowercase hex HMAC-SHA256 of "<t>.<raw body>" keyed by
// the full signing secret (including the "whsec_" prefix). Several secrets may be
// passed to support rotation; any match is accepted.
func VerifyWebhookSignature(header string, body []byte, secrets []string, now time.Time) error {
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}

	if ts == "" || len(sigs) == 0 {
		return ErrInvalidSignature
	}
	for _, c := range ts {
		if c < '0' || c > '9' {
			return ErrInvalidSignature
		}
	}
	unix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrInvalidSignature
	}
	if d := now.Sub(time.Unix(unix, 0)); d > SignatureTolerance || d < -SignatureTolerance {
		return ErrInvalidSignature
	}

	signed := make([]byte, 0, len(ts)+1+len(body))
	signed = append(signed, ts...)
	signed = append(signed, '.')
	signed = append(signed, body...)

	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(signed)
		expected := mac.Sum(nil)
		for _, sig := range sigs {
			if len(sig) != 64 {
				continue
			}
			got, err := hex.DecodeString(sig)
			if err != nil {
				continue
			}
			if hmac.Equal(got, expected) {
				return nil
			}
		}
	}

	return ErrInvalidSignature
}
