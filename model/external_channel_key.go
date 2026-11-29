package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// The dash reserves a separate namespace from both personal keys and their
// admin channel suffix. The stored digest is not a usable bearer credential.
const ExternalKeyPrefix = "ext-"

func ExternalKeyDigest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return ExternalKeyPrefix + hex.EncodeToString(sum[:])
}

// ValidateExternalChannelKey reads the binding and revocation state from the
// primary DB, never the asynchronous quota/token cache.
func ValidateExternalChannelKey(secret string) (*Token, error) {
	var token Token
	err := DB.Where(commonKeyCol+" = ? AND external_channel_id > 0 AND status = ?", ExternalKeyDigest(secret), common.TokenStatusEnabled).First(&token).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTokenInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	return &token, nil
}

// Only public metadata is selected, including for deleted channels so that
// their keys can still be found, revoked and correlated with historical logs.
type ExternalChannelKeySummary struct {
	Id            int    `json:"id"`
	Name          string `json:"name"`
	Username      string `json:"username"`
	ChannelId     int    `json:"channel_id"`
	ChannelName   string `json:"channel_name"`
	AllowDisabled bool   `json:"allow_disabled"`
	Status        int    `json:"status"`
	CreatedTime   int64  `json:"created_time"`
}

func ListExternalChannelKeys(page *common.PageInfo) ([]ExternalChannelKeySummary, int64, error) {
	query := DB.Model(&Token{}).Where("tokens.external_channel_id > 0")
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []ExternalChannelKeySummary
	err := query.Select("tokens.id, tokens.name, tokens.external_channel_id AS channel_id, tokens.external_allow_disabled AS allow_disabled, tokens.status, tokens.created_time, channels.name AS channel_name, users.username").
		Joins("LEFT JOIN channels ON channels.id = tokens.external_channel_id").Joins("LEFT JOIN users ON users.id = tokens.user_id").
		Order("tokens.id DESC").Offset(page.GetStartIdx()).Limit(page.GetPageSize()).Scan(&rows).Error
	return rows, total, err
}

func RevokeExternalChannelKey(id int) error {
	// Keep the row for any in-flight settlement. No API can re-enable it.
	result := DB.Model(&Token{}).Where("id = ? AND external_channel_id > 0 AND status = ?", id, common.TokenStatusEnabled).Update("status", common.TokenStatusDisabled)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
