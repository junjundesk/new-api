package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelPriceCurrencySnapshotsLegacyDisplayOnce(t *testing.T) {
	for _, tc := range []struct{ balance, want string }{{"", "USD"}, {"CNY", "CNY"}, {"CUSTOM", "CUSTOM"}, {"TOKENS", "USD"}} {
		t.Run("from_"+tc.balance, func(t *testing.T) {
			db := useFrontendOptionMigrationDB(t)
			if tc.balance != "" {
				require.NoError(t, db.Create(&Option{Key: quotaDisplayTypeKey, Value: tc.balance}).Error)
			}
			require.NoError(t, MigrateModelPriceCurrency())
			assert.Equal(t, tc.want, requireOptionValue(t, db, modelPriceDisplayTypeKey))
			require.NoError(t, db.Save(&Option{Key: quotaDisplayTypeKey, Value: "USD"}).Error)
			require.NoError(t, db.Save(&Option{Key: modelPriceDisplayTypeKey, Value: "CNY"}).Error)
			require.NoError(t, MigrateModelPriceCurrency())
			assert.Equal(t, "CNY", requireOptionValue(t, db, modelPriceDisplayTypeKey))
		})
	}
}

func TestCurrencyOptionsPersistIndependentCustomCurrencies(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	previous := *operation_setting.GetGeneralSetting()
	previousMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	t.Cleanup(func() { *operation_setting.GetGeneralSetting() = previous; common.OptionMap = previousMap })
	require.NoError(t, db.Create(&[]Option{
		{Key: quotaDisplayTypeKey, Value: "CUSTOM"},
		{Key: "DisplayInCurrencyEnabled", Value: "false"},
		{Key: "general_setting.custom_currency_symbol", Value: "HK$"},
		{Key: "general_setting.custom_currency_exchange_rate", Value: "8"},
	}).Error)
	require.NoError(t, MigrateModelPriceCurrency())
	loadOptionsFromDatabase()
	settings := operation_setting.GetGeneralSetting()
	assert.Equal(t, "CUSTOM", settings.QuotaDisplayType)
	assert.Equal(t, "HK$", settings.ModelPriceCustomSymbol)
	assert.Equal(t, 8.0, settings.ModelPriceCustomExchangeRate)

	require.NoError(t, UpdateOption(modelPriceCustomSymbolKey, "€"))
	require.NoError(t, UpdateOption(modelPriceCustomRateKey, "0.9"))
	require.Error(t, UpdateOption(modelPriceCustomRateKey, "NaN"))
	require.Error(t, UpdateOption(modelPriceDisplayTypeKey, "TOKENS"))
	require.NoError(t, MigrateModelPriceCurrency())
	loadOptionsFromDatabase()
	assert.Equal(t, "HK$", settings.CustomCurrencySymbol)
	assert.Equal(t, 8.0, settings.CustomCurrencyExchangeRate)
	assert.Equal(t, "CUSTOM", settings.ModelPriceDisplayType)
	assert.Equal(t, "€", settings.ModelPriceCustomSymbol)
	assert.Equal(t, 0.9, settings.ModelPriceCustomExchangeRate)

	require.NoError(t, UpdateOption("DisplayInCurrencyEnabled", "false"))
	loadOptionsFromDatabase()
	assert.Equal(t, "TOKENS", settings.QuotaDisplayType)
	assert.Equal(t, "CUSTOM", settings.ModelPriceDisplayType)
}
