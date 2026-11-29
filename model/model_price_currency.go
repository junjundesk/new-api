package model

import (
	"math"
	"strconv"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	quotaDisplayTypeKey       = "general_setting.quota_display_type"
	modelPriceDisplayTypeKey  = "general_setting.model_price_display_type"
	modelPriceCustomSymbolKey = "general_setting.model_price_custom_symbol"
	modelPriceCustomRateKey   = "general_setting.model_price_custom_exchange_rate"
)

func validCurrencyExchangeRate(value string) bool {
	rate, err := strconv.ParseFloat(value, 64)
	return err == nil && rate > 0 && !math.IsInf(rate, 0)
}

// MigrateModelPriceCurrency snapshots the former shared currency once. In
// particular, saving only the balance mode after upgrading must not silently
// change the currency in which models are quoted, even after a restart.
func MigrateModelPriceCurrency() error {
	return DB.Transaction(func(tx *gorm.DB) error {
		const oldSymbol = "general_setting.custom_currency_symbol"
		const oldRate = "general_setting.custom_currency_exchange_rate"
		var options []Option
		keys := []string{modelPriceDisplayTypeKey, quotaDisplayTypeKey, oldSymbol, oldRate}
		if err := tx.Where(map[string]any{"key": keys}).Find(&options).Error; err != nil {
			return err
		}
		values := make(map[string]string, len(options))
		for _, option := range options {
			if option.Key == modelPriceDisplayTypeKey {
				return nil // An explicit selection is authoritative.
			}
			values[option.Key] = option.Value
		}

		unit := values[quotaDisplayTypeKey]
		if !operation_setting.IsModelPriceCurrency(unit) {
			unit = operation_setting.QuotaDisplayTypeUSD // Includes legacy TOKENS sites.
		}
		defaults := []Option{{Key: modelPriceDisplayTypeKey, Value: unit}}
		if symbol := values[oldSymbol]; symbol != "" {
			defaults = append(defaults, Option{Key: modelPriceCustomSymbolKey, Value: symbol})
		}
		if validCurrencyExchangeRate(values[oldRate]) {
			defaults = append(defaults, Option{Key: modelPriceCustomRateKey, Value: values[oldRate]})
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&defaults).Error
	})
}
