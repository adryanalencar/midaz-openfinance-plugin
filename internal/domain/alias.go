package domain

import "strings"

// ExternalBRLAccountAlias is the single external counterpart for every bank inflow/outflow.
// Midaz creates it automatically and forbids creating any other "@external/" account, so the
// plugin never provisions it. The origin of a movement is identified by transaction metadata
// ("origin", "provider"), not by a dedicated external account.
const ExternalBRLAccountAlias = "@external/BRL"

// NormalizeAccountAlias makes an internal account alias Midaz-safe (^[a-zA-Z0-9@:_-]+$) by
// replacing "/" with "_" (e.g. "@merchant_alpha/of_sicredi" -> "@merchant_alpha_of_sicredi").
// Hierarchy is expressed via parentAccountId, never via "/".
func NormalizeAccountAlias(raw string) string {
	return strings.ReplaceAll(strings.TrimSpace(raw), "/", "_")
}
