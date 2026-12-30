package model

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/clause"
)

const (
	backupFormat          = "tar.gz"
	localCredentialFile   = ".webdav-credentials"
	localCredentialPrefix = "local:"
)

type BackupSettings struct {
	Endpoint      string `json:"endpoint" gorm:"type:text"`
	Directory     string `json:"directory" gorm:"type:text"`
	Username      string `json:"username" gorm:"type:text"`
	Enabled       bool   `json:"enabled"`
	DailyTime     string `json:"daily_time" gorm:"size:5"`
	IntervalHours int    `json:"interval_hours"`
	Keep          int    `json:"keep"`
	IncludeLogs   bool   `json:"include_logs"`
	NotifyFailure bool   `json:"notify_failure"`
}

// Kept out of the generic options API and its in-memory settings map. Only
// the single row shared by all masters owns the schedule and remote namespace.
type BackupConfig struct {
	ID                 int `json:"-" gorm:"primaryKey;autoIncrement:false"`
	BackupSettings     `gorm:"embedded"`
	SiteID             string `json:"-" gorm:"size:32"`
	SiteHost           string `json:"-" gorm:"size:320"`
	ArchiveFormat      string `json:"-" gorm:"size:16"`
	PasswordCiphertext string `json:"-" gorm:"type:text"`
	NextRunAt          int64  `json:"next_run_at" gorm:"bigint"`
}

func GetBackupConfig() (*BackupConfig, error) {
	var config BackupConfig
	result := DB.Where("id = ?", 1).Limit(1).Find(&config)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		config.ID = 1
		config.BackupSettings = BackupSettings{Directory: "/new-api-backup/", DailyTime: "03:00", Keep: 7, NotifyFailure: true}
	}
	if config.NeedsResave() {
		config.NextRunAt = 0
	}
	return &config, nil
}

// An older schedule was approved only for encrypted uploads. Never silently
// change it to a plaintext database export during an upgrade.
func (cfg *BackupConfig) NeedsResave() bool {
	return cfg.PasswordCiphertext != "" && cfg.ArchiveFormat != backupFormat
}

func (cfg *BackupConfig) Save() error {
	cfg.ArchiveFormat = backupFormat
	return DB.Clauses(clause.OnConflict{UpdateAll: true}).Create(cfg).Error
}

// The WebDAV login is still protected at rest. On a single node without a
// deployment secret, keep its wrapping secret outside the database, in the
// persistent working directory (/data in Docker). Never use it for archives.
func localWebDAVSecret(create bool) ([]byte, error) {
	if create {
		f, err := os.OpenFile(localCredentialFile, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err == nil {
			secret := make([]byte, 32)
			rand.Read(secret)
			_, writeErr := f.Write(secret)
			if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
				_ = os.Remove(localCredentialFile)
				return nil, err
			}
			return secret, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := os.Lstat(localCredentialFile)
	if err != nil || !info.Mode().IsRegular() || info.Size() != 32 {
		return nil, errors.New("local WebDAV credential store unavailable; re-enter the WebDAV password")
	}
	secret, err := os.ReadFile(localCredentialFile)
	if err != nil || len(secret) != 32 {
		return nil, errors.New("unable to read local WebDAV credential store")
	}
	return secret, nil
}

func backupPasswordCipher(local, create bool) (cipher.AEAD, error) {
	secret := []byte(common.CryptoSecret)
	if local {
		var err error
		secret, err = localWebDAVSecret(create)
		if err != nil {
			return nil, err
		}
	} else if !common.CryptoSecretConfigured || common.CryptoSecret == "" {
		return nil, errors.New("unable to decrypt the stored WebDAV credential; re-enter the password")
	}
	key, err := hkdf.Key(sha256.New, secret, nil, "webdav-backup-password-v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (cfg *BackupConfig) passwordBinding() []byte {
	return []byte(cfg.SiteID + "\x00" + cfg.Endpoint + "\x00" + cfg.Username)
}

func (cfg *BackupConfig) SetPassword(password string) error {
	local := !common.CryptoSecretConfigured
	aead, err := backupPasswordCipher(local, true)
	if err != nil {
		return err
	}
	cfg.PasswordCiphertext = base64.RawStdEncoding.EncodeToString(aead.Seal(nil, nil, []byte(password), cfg.passwordBinding()))
	if local {
		cfg.PasswordCiphertext = localCredentialPrefix + cfg.PasswordCiphertext
	}
	return nil
}

func (cfg *BackupConfig) Password() (string, error) {
	value, local := strings.CutPrefix(cfg.PasswordCiphertext, localCredentialPrefix)
	aead, err := backupPasswordCipher(local, false)
	if err != nil {
		return "", err
	}
	ciphertext, err := base64.RawStdEncoding.DecodeString(value)
	if err != nil {
		return "", errors.New("invalid stored WebDAV credential")
	}
	password, err := aead.Open(nil, nil, ciphertext, cfg.passwordBinding())
	if err != nil {
		return "", errors.New("unable to decrypt WebDAV credential; check the deployment secret or re-enter the password")
	}
	return string(password), nil
}

func BackupDue(now int64) (bool, error) {
	var id int
	err := DB.Model(&BackupConfig{}).Select("id").Where("id = ? AND enabled = ? AND archive_format = ? AND next_run_at > 0 AND next_run_at <= ?", 1, true, backupFormat, now).Scan(&id).Error
	return id != 0, err
}

// Claim the due time inside the task lease. A stale scheduler pass or a config
// edit on another node must not consume a second slot.
func AdvanceBackupSchedule(previous, next int64) (bool, error) {
	result := DB.Model(&BackupConfig{}).Where("id = ? AND enabled = ? AND archive_format = ? AND next_run_at = ?", 1, true, backupFormat, previous).Update("next_run_at", next)
	return result.RowsAffected > 0, result.Error
}

func LastSuccessfulBackup() (int64, error) {
	var task SystemTask
	err := DB.Select("updated_at").Where("type = ? AND status = ?", SystemTaskTypeDatabaseBackup, SystemTaskStatusSucceeded).Order("id DESC").Limit(1).Find(&task).Error
	return task.UpdatedAt, err
}
