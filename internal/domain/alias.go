package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ExternalBRLAccountAlias is the single external counterpart used for every movement
// entering or leaving the ledger. Midaz creates it automatically per asset and forbids
// creating any other "@external/" account, so the plugin never provisions it. The origin
// of each movement is identified through transaction metadata (e.g. "acquirer").
const ExternalBRLAccountAlias = "@external/BRL"

// MaxAccountAliasLength mirrors Midaz's validation on account aliases (max=100).
const MaxAccountAliasLength = 100

// Alias suffixes for the accounts the plugin provisions. The hierarchy between them is
// expressed through Midaz's parentAccountId, never through "/" in the alias.
const (
	ReceivablesAliasSuffix = "_receivables"
	MDRAliasSuffix         = "_mdr"
	FeesAliasSuffix        = "_fees"
)

var (
	// aliasBodyPattern is Midaz's accepted alias charset (^[a-zA-Z0-9@:_-]+$) without the leading "@".
	aliasBodyPattern = regexp.MustCompile(`^[a-zA-Z0-9:_-]+$`)

	ErrInvalidAliasBase = errors.New("alias: base must contain only letters, digits, ':', '_' or '-'")
	ErrAliasTooLong     = fmt.Errorf("alias: resulting alias exceeds %d characters", MaxAccountAliasLength)
)

// NormalizeAliasBase turns a client-provided identifier into a Midaz-safe alias base
// (without "@"). It accepts legacy inputs such as "@merchant_alpha/receivables",
// replacing "/" with "_" and dropping a trailing receivables suffix.
func NormalizeAliasBase(raw string) (string, error) {
	base := strings.TrimSpace(raw)
	base = strings.TrimPrefix(base, "@")
	base = strings.ReplaceAll(base, "/", "_")
	base = strings.TrimSuffix(base, ReceivablesAliasSuffix)
	base = strings.Trim(base, "_")

	if base == "" || !aliasBodyPattern.MatchString(base) {
		return "", ErrInvalidAliasBase
	}

	return base, nil
}

// NormalizeAccountAlias makes an arbitrary alias Midaz-safe: ensures the "@" prefix and
// replaces "/" with "_". Empty input stays empty.
func NormalizeAccountAlias(raw string) string {
	alias := strings.TrimSpace(raw)
	if alias == "" {
		return ""
	}
	alias = strings.ReplaceAll(alias, "/", "_")
	if !strings.HasPrefix(alias, "@") {
		alias = "@" + alias
	}
	return alias
}

// ReceivablesAccountAliases derives the receivables, MDR and fees aliases from a base,
// e.g. "merchant_alpha" -> "@merchant_alpha_receivables", "..._receivables_mdr", "..._receivables_fees".
func ReceivablesAccountAliases(base string) (receivables, mdr, fees string, err error) {
	receivables = "@" + base + ReceivablesAliasSuffix
	mdr = MDRAccountAlias(receivables)
	fees = FeeAccountAlias(receivables)

	for _, a := range []string{receivables, mdr, fees} {
		if len(a) > MaxAccountAliasLength {
			return "", "", "", ErrAliasTooLong
		}
	}

	return receivables, mdr, fees, nil
}

// MDRAccountAlias returns the MDR revenue subaccount alias for a receivables account alias.
func MDRAccountAlias(receivablesAlias string) string {
	return receivablesAlias + MDRAliasSuffix
}

// FeeAccountAlias returns the tariffs/fees subaccount alias for a receivables account alias.
func FeeAccountAlias(receivablesAlias string) string {
	return receivablesAlias + FeesAliasSuffix
}
