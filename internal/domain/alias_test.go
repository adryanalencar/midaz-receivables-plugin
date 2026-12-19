package domain

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// midazAliasPattern is Midaz's AccountAliasAcceptedChars.
var midazAliasPattern = regexp.MustCompile(`^[a-zA-Z0-9@:_-]+$`)

func TestNormalizeAliasBase(t *testing.T) {
	cases := map[string]string{
		"merchant_alpha":              "merchant_alpha",
		"@merchant_alpha":             "merchant_alpha",
		"@merchant_alpha/receivables": "merchant_alpha",
		"merchant_alpha_receivables":  "merchant_alpha",
		"  grupo/loja-01 ":            "grupo_loja-01",
	}
	for in, want := range cases {
		got, err := NormalizeAliasBase(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}

	for _, bad := range []string{"", "@", "/receivables", "loja 01", "loja.01"} {
		_, err := NormalizeAliasBase(bad)
		assert.ErrorIs(t, err, ErrInvalidAliasBase, bad)
	}
}

func TestReceivablesAccountAliases(t *testing.T) {
	rec, mdr, fees, err := ReceivablesAccountAliases("merchant_alpha")
	require.NoError(t, err)
	assert.Equal(t, "@merchant_alpha_receivables", rec)
	assert.Equal(t, "@merchant_alpha_receivables_mdr", mdr)
	assert.Equal(t, "@merchant_alpha_receivables_fees", fees)
	for _, a := range []string{rec, mdr, fees, AcquirerInternalAccountAlias(AcquirerSumUp)} {
		assert.Regexp(t, midazAliasPattern, a)
	}

	maxBase := strings.Repeat("a", MaxAccountAliasLength-len("@"+ReceivablesAliasSuffix+FeesAliasSuffix))
	_, _, fees, err = ReceivablesAccountAliases(maxBase)
	require.NoError(t, err)
	assert.Len(t, fees, MaxAccountAliasLength)

	_, _, _, err = ReceivablesAccountAliases(maxBase + "a")
	assert.ErrorIs(t, err, ErrAliasTooLong)
}

func TestAcquirerInternalAccountAlias(t *testing.T) {
	assert.Equal(t, "@acquirer_sumup", AcquirerInternalAccountAlias(AcquirerSumUp))
}

func TestNormalizeAccountAlias(t *testing.T) {
	assert.Equal(t, "", NormalizeAccountAlias(" "))
	assert.Equal(t, "@merchant_alpha_of_sicredi", NormalizeAccountAlias("merchant_alpha/of_sicredi"))
	assert.Equal(t, "@merchant_alpha", NormalizeAccountAlias("@merchant_alpha"))
}
