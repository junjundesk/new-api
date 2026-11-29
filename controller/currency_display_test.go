package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatusPublishesBalanceAndModelCurrenciesSeparately(t *testing.T) {
	settings := operation_setting.GetGeneralSetting()
	previous := *settings
	t.Cleanup(func() { *settings = previous })
	settings.QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	settings.ModelPriceDisplayType = operation_setting.QuotaDisplayTypeCustom
	settings.ModelPriceCustomSymbol = "€"
	settings.ModelPriceCustomExchangeRate = 0.9

	response := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(response)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	GetStatus(ctx)
	var payload struct{ Data map[string]any }
	require.Equal(t, http.StatusOK, response.Code)
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	assert.Equal(t, false, payload.Data["display_in_currency"])
	assert.Equal(t, "TOKENS", payload.Data["quota_display_type"])
	assert.Equal(t, "CUSTOM", payload.Data["model_price_display_type"])
	assert.Equal(t, "€", payload.Data["model_price_custom_symbol"])
	assert.Equal(t, 0.9, payload.Data["model_price_custom_exchange_rate"])
}
