package in

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestReplaceAgreedRates(t *testing.T) {
	repo := new(MockRepo)
	app := twoCompaniesApp(repo)
	repo.On("ReplaceAgreedRates", mock.Anything, connectionA, mock.Anything).Return(nil)

	put := func(body string) int {
		req := httptest.NewRequest("PUT", "/v1/connections/"+connectionA+"/rates", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+testGatewayToken)
		req.Header.Set(headerCompanyID, companyA)
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		return resp.StatusCode
	}

	assert.Equal(t, http.StatusBadRequest, put(`{"rates":[{"cardBrand":"visa","paymentMethod":"CREDIT_CARD","installmentsFrom":1,"installmentsTo":1,"rate":"120"}]}`))
	repo.AssertNotCalled(t, "ReplaceAgreedRates", mock.Anything, mock.Anything, mock.Anything)

	assert.Equal(t, http.StatusNoContent, put(`{"rates":[{"cardBrand":"visa","paymentMethod":"CREDIT_CARD","installmentsFrom":1,"installmentsTo":1,"rate":"2.89"}]}`))
	saved := repo.Calls[len(repo.Calls)-1].Arguments.Get(2).([]domain.AgreedRate)
	require.Len(t, saved, 1)
	assert.Equal(t, "2.89", saved[0].Rate.String())

	assert.Equal(t, http.StatusNoContent, put(`{"rates":[]}`), "an empty table clears it")
}
