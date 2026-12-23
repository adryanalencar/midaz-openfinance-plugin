package domain

import "strings"

// CompanyDocument returns a CNPJ without punctuation, or "" for anything else. CPFs are dropped on
// purpose: the reconciler only needs to recognise companies, and a person's document is not kept.
// Letters are accepted because new CNPJs are alphanumeric.
func CompanyDocument(raw string) string {
	doc := strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'Z':
			return r
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		}
		return -1
	}, raw)
	if len(doc) != 14 {
		return ""
	}
	return doc
}
