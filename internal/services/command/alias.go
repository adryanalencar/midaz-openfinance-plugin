package command

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Midaz v3 alias rules (pkg/constant AccountAliasAcceptedChars and the
// prohibitedexternalaccountprefix validator): only a-zA-Z0-9@:_- and never "@external".
var aliasAcceptedChars = regexp.MustCompile(`^[a-zA-Z0-9@:_-]+$`)

const (
	aliasMaxLength        = 100
	externalAccountPrefix = "@external"
)

var nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify turns free text into an alias fragment: lowercase, no accents, words joined by "_".
func Slugify(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	plain, _, err := transform.String(t, s)
	if err != nil {
		plain = s
	}
	plain = strings.ToLower(plain)
	plain = nonSlugChars.ReplaceAllString(plain, "_")
	return strings.Trim(plain, "_")
}

// NormalizeAlias adds the leading "@" when missing and checks the alias against Midaz rules.
// "/" is refused: Midaz rejects it in aliases, so hierarchy is expressed with "_" (e.g. @merchant_alpha_of_sicredi).
func NormalizeAlias(alias string) (string, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return "", errors.New("alias is empty")
	}
	if !strings.HasPrefix(alias, "@") {
		alias = "@" + alias
	}
	if len(alias) < 2 {
		return "", errors.New("alias is empty")
	}
	if strings.Contains(alias, "/") {
		return "", fmt.Errorf("alias %q cannot contain \"/\"; use \"_\" instead", alias)
	}
	if !aliasAcceptedChars.MatchString(alias) {
		return "", fmt.Errorf("alias %q has invalid characters; only letters, digits, @ : _ - are accepted", alias)
	}
	if strings.Contains(strings.ToLower(alias), externalAccountPrefix) {
		return "", fmt.Errorf("alias %q cannot contain %q", alias, externalAccountPrefix)
	}
	if len(alias) > aliasMaxLength {
		return "", fmt.Errorf("alias %q is longer than %d characters", alias, aliasMaxLength)
	}
	return alias, nil
}

// NormalizeCNPJ keeps only digits and validates the CNPJ check digits.
func NormalizeCNPJ(raw string) (string, error) {
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if len(d) != 14 {
		return "", errors.New("CNPJ must have 14 digits")
	}
	if strings.Count(d, d[:1]) == 14 {
		return "", errors.New("CNPJ is invalid")
	}

	digit := func(base string, weights []int) byte {
		sum := 0
		for i, w := range weights {
			sum += int(base[i]-'0') * w
		}
		r := sum % 11
		if r < 2 {
			return '0'
		}
		return byte('0' + 11 - r)
	}

	w1 := []int{5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2}
	w2 := []int{6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2}
	if digit(d[:12], w1) != d[12] || digit(d[:13], w2) != d[13] {
		return "", errors.New("CNPJ check digits are invalid")
	}
	return d, nil
}

// FormatCNPJ renders 14 digits as 00.000.000/0000-00.
func FormatCNPJ(d string) string {
	if len(d) != 14 {
		return d
	}
	return d[0:2] + "." + d[2:5] + "." + d[5:8] + "/" + d[8:12] + "-" + d[12:14]
}
