package domain

import "strings"

// Customer is who bought, as the acquirer tells it. Any field may be empty.
type Customer struct {
	Name     string `json:"name,omitempty"`
	Document string `json:"document,omitempty"` // CPF or CNPJ without punctuation, never masked
	Email    string `json:"email,omitempty"`
	Phone    string `json:"phone,omitempty"`
}

// NewCustomer tidies what the acquirer sent. It returns nil when nothing tells who the customer is.
func NewCustomer(name, document, email, phone string) *Customer {
	c := Customer{Name: tidy(name), Document: cleanDocument(document), Email: tidy(email), Phone: tidy(phone)}
	if c.Name == "" && c.Document == "" {
		return nil
	}
	return &c
}

func tidy(text string) string { return strings.Join(strings.Fields(text), " ") }

// cleanDocument drops the punctuation. A masked or incomplete document identifies nobody and becomes empty.
func cleanDocument(raw string) string {
	document := strings.Map(func(r rune) rune {
		if strings.ContainsRune(".-/ ", r) {
			return -1
		}
		return r
	}, strings.ToUpper(raw))
	if len(document) != 11 && len(document) != 14 {
		return ""
	}
	for _, r := range document {
		if (r < '0' || r > '9') && (len(document) == 11 || r < 'A' || r > 'Z') {
			return ""
		}
	}
	return document
}
