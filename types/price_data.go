package types

import (
	"fmt"
	"math"

	"github.com/shopspring/decimal"
)

const (
	GroupRatioSourceChannelModel = "channel_model"
	GroupRatioSourceUserGroup    = "user_group"
	GroupRatioSourceGroup        = "group"
	// GroupRatioSourceActivity marks a ratio granted by an activity code that the
	// user redeemed; it outranks both the user-group matrix and a channel-model
	// override.
	GroupRatioSourceActivity = "activity"
)

type GroupRatioInfo struct {
	GroupRatio        float64
	GroupSpecialRatio float64
	HasSpecialRatio   bool
	Source            string
	ChannelModelRatio *float64
	// ActivityOriginalRatio is the ratio this request would have been charged at
	// if the activity-code grant had not overridden it. Set only when Source is
	// activity; the consume log shows the charge at this ratio struck through so
	// the discount stays visible.
	ActivityOriginalRatio *float64
	// ActivityGrantId > 0 means the free price came from a token-limited activity
	// grant; settlement adds this request's token usage to that grant.
	ActivityGrantId int
}

// IsActivityFree reports whether an active activity-code grant made the request
// free. Such a request skips pre-consume validation entirely, independent of the
// free-model pre-consume setting.
func (info GroupRatioInfo) IsActivityFree() bool {
	return info.Source == GroupRatioSourceActivity && info.GroupRatio == 0
}

type PriceData struct {
	// BillingModelName and the unscaled estimate stay frozen across attempts.
	BillingModelName           string
	PreConsumeQuotaBeforeGroup float64
	// FreeModel means pre-consume can be skipped entirely, not merely that the
	// computed quota is zero.
	FreeModel bool
	// ModelFreeRule marks requests that must remain unbilled through settlement.
	ModelFreeRule        bool
	ModelPrice           float64
	ModelRatio           float64
	CompletionRatio      float64
	CacheRatio           float64
	CacheCreationRatio   float64
	CacheCreation5mRatio float64
	CacheCreation1hRatio float64
	ImageRatio           float64
	AudioRatio           float64
	AudioCompletionRatio float64
	otherRatios          map[string]float64
	UsePrice             bool
	Quota                int // 按次计费的最终额度（MJ / Task）
	QuotaToPreConsume    int // 按量计费的预消耗额度
	GroupRatioInfo       GroupRatioInfo
}

func (p *PriceData) AddOtherRatio(key string, ratio float64) {
	if !isValidOtherRatio(ratio) {
		return
	}
	if p.otherRatios == nil {
		p.otherRatios = make(map[string]float64)
	}
	p.otherRatios[key] = ratio
}

func (p *PriceData) ReplaceOtherRatios(ratios map[string]float64) bool {
	p.otherRatios = nil
	for key, ratio := range ratios {
		p.AddOtherRatio(key, ratio)
	}
	return len(p.otherRatios) > 0
}

func (p *PriceData) HasOtherRatio(key string) bool {
	ratio, ok := p.otherRatios[key]
	return ok && isValidOtherRatio(ratio)
}

func (p *PriceData) OtherRatios() map[string]float64 {
	if len(p.otherRatios) == 0 {
		return nil
	}
	ratios := make(map[string]float64, len(p.otherRatios))
	for key, ratio := range p.otherRatios {
		if isValidOtherRatio(ratio) {
			ratios[key] = ratio
		}
	}
	if len(ratios) == 0 {
		return nil
	}
	return ratios
}

func (p *PriceData) OtherRatioMultiplier() float64 {
	multiplier := 1.0
	for _, ratio := range p.otherRatios {
		if isValidOtherRatio(ratio) && ratio != 1.0 {
			multiplier *= ratio
		}
	}
	return multiplier
}

func (p *PriceData) ApplyOtherRatiosToFloat(value float64) float64 {
	return value * p.OtherRatioMultiplier()
}

func (p *PriceData) ApplyOtherRatiosToDecimal(value decimal.Decimal) decimal.Decimal {
	for _, ratio := range p.otherRatios {
		if isValidOtherRatio(ratio) && ratio != 1.0 {
			value = value.Mul(decimal.NewFromFloat(ratio))
		}
	}
	return value
}

func (p *PriceData) RemoveOtherRatiosFromFloat(value float64) float64 {
	for _, ratio := range p.otherRatios {
		if isValidOtherRatio(ratio) && ratio != 1.0 {
			value /= ratio
		}
	}
	return value
}

func isValidOtherRatio(ratio float64) bool {
	return ratio > 0 && !math.IsInf(ratio, 1)
}

func (p *PriceData) ToSetting() string {
	return fmt.Sprintf("ModelPrice: %f, ModelRatio: %f, CompletionRatio: %f, CacheRatio: %f, GroupRatio: %f, UsePrice: %t, CacheCreationRatio: %f, CacheCreation5mRatio: %f, CacheCreation1hRatio: %f, QuotaToPreConsume: %d, ImageRatio: %f, AudioRatio: %f, AudioCompletionRatio: %f", p.ModelPrice, p.ModelRatio, p.CompletionRatio, p.CacheRatio, p.GroupRatioInfo.GroupRatio, p.UsePrice, p.CacheCreationRatio, p.CacheCreation5mRatio, p.CacheCreation1hRatio, p.QuotaToPreConsume, p.ImageRatio, p.AudioRatio, p.AudioCompletionRatio)
}
