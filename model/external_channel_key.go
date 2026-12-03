package model

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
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

func externalChannelKeyAEAD() (cipher.AEAD, error) {
	if !common.CryptoSecretConfigured || common.CryptoSecret == "" {
		return nil, errors.New("encrypted external key requires its original CRYPTO_SECRET or SESSION_SECRET")
	}
	key, err := hkdf.Key(sha256.New, []byte(common.CryptoSecret), nil, "external-channel-key-reveal-v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Bind the envelope to the immutable issuer, channel and unique relay digest.
func (token *Token) externalKeyAAD() []byte {
	return []byte(fmt.Sprintf("%d:%d:%s", token.UserId, token.ExternalChannelId, token.Key))
}

func (token *Token) InsertExternalChannelKey(secret string) error {
	token.Key = ExternalKeyDigest(secret)
	if !common.CryptoSecretConfigured {
		token.ExternalKeyPlaintext = &secret
		return DB.Session(&gorm.Session{Logger: credentialWriteLogger{DB.Logger}}).Create(token).Error
	}
	aead, err := externalChannelKeyAEAD()
	if err != nil {
		return err
	}
	sealed := base64.RawStdEncoding.EncodeToString(aead.Seal(nil, nil, []byte(secret), token.externalKeyAAD()))
	token.ExternalKeyCiphertext = &sealed
	return token.Insert()
}

func RevealExternalChannelKey(id, issuerID int) (string, error) {
	var token Token
	err := DB.Select("user_id", "external_channel_id", "key", "external_key_plaintext", "external_key_ciphertext").
		Where("id = ? AND user_id = ? AND external_channel_id > 0 AND status = ?", id, issuerID, common.TokenStatusEnabled).
		First(&token).Error
	if err != nil {
		return "", err
	}
	if token.ExternalKeyPlaintext != nil && *token.ExternalKeyPlaintext != "" {
		if ExternalKeyDigest(*token.ExternalKeyPlaintext) != token.Key {
			return "", errors.New("stored external key does not match its digest")
		}
		return "sk-" + ExternalKeyPrefix + *token.ExternalKeyPlaintext, nil
	}
	if token.ExternalKeyCiphertext == nil || *token.ExternalKeyCiphertext == "" {
		return "", gorm.ErrRecordNotFound // Older keys only stored the relay digest.
	}
	aead, err := externalChannelKeyAEAD()
	if err != nil {
		return "", err
	}
	sealed, err := base64.RawStdEncoding.DecodeString(*token.ExternalKeyCiphertext)
	if err != nil {
		return "", err
	}
	secret, err := aead.Open(nil, nil, sealed, token.externalKeyAAD())
	if err != nil {
		return "", err
	}
	return "sk-" + ExternalKeyPrefix + string(secret), nil
}

// ValidateExternalChannelKey reads the binding and revocation state from the
// primary DB, never the asynchronous quota/token cache.
func ValidateExternalChannelKey(secret string) (*Token, error) {
	var token Token
	err := DB.Omit("ExternalKeyPlaintext", "ExternalKeyCiphertext").Where(commonKeyCol+" = ? AND external_channel_id > 0 AND status = ?", ExternalKeyDigest(secret), common.TokenStatusEnabled).First(&token).Error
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
	CanReveal     bool   `json:"can_reveal"`
}

func ListExternalChannelKeys(page *common.PageInfo, viewerID int) ([]ExternalChannelKeySummary, int64, error) {
	query := DB.Model(&Token{}).Where("tokens.external_channel_id > 0")
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []ExternalChannelKeySummary
	err := query.Select(`tokens.id, tokens.name, tokens.external_channel_id AS channel_id,
		tokens.external_allow_disabled AS allow_disabled, tokens.status, tokens.created_time,
		channels.name AS channel_name, users.username,
		(tokens.user_id = ? AND tokens.status = ? AND (COALESCE(tokens.external_key_plaintext, '') <> ''
			OR (? AND COALESCE(tokens.external_key_ciphertext, '') <> ''))) AS can_reveal`,
		viewerID, common.TokenStatusEnabled, common.CryptoSecretConfigured).
		Joins("LEFT JOIN channels ON channels.id = tokens.external_channel_id").Joins("LEFT JOIN users ON users.id = tokens.user_id").
		Order("tokens.id DESC").Offset(page.GetStartIdx()).Limit(page.GetPageSize()).Scan(&rows).Error
	return rows, total, err
}

func RevokeExternalChannelKey(id int) error {
	// Keep the row for any in-flight settlement. No API can re-enable it.
	result := DB.Model(&Token{}).Where("id = ? AND external_channel_id > 0 AND status = ?", id, common.TokenStatusEnabled).Updates(map[string]any{
		"status": common.TokenStatusDisabled, "external_key_plaintext": nil, "external_key_ciphertext": nil,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
