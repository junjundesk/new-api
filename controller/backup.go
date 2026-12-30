package controller

import (
	"context"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func GetBackupConfig(c *gin.Context) {
	cfg, err := model.GetBackupConfig()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"settings":            cfg.BackupSettings,
		"has_password":        cfg.PasswordCiphertext != "",
		"needs_resave":        cfg.NeedsResave(),
		"restore_unavailable": service.RestoreUnavailable(),
		"database":            common.MainDatabaseType(),
		"log_database":        common.LogDatabaseType(),
		"separate_logs":       model.LOG_DB != nil && model.LOG_DB != model.DB,
		"timezone":            time.Now().Format("MST -07:00"),
	})
}

func readBackupSettings(c *gin.Context) *model.BackupConfig {
	var input struct {
		model.BackupSettings
		Password string `json:"password"`
	}
	if err := common.DecodeJsonStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10), &input); err != nil {
		common.ApiErrorMsg(c, "invalid backup settings")
		return nil
	}
	cfg, err := service.PrepareBackupConfig(input.BackupSettings, input.Password)
	if err != nil {
		common.ApiError(c, err)
		return nil
	}
	return cfg
}

func SaveBackupConfig(c *gin.Context) {
	cfg := readBackupSettings(c)
	if cfg == nil {
		return
	}
	remote, err := service.BackupRemote(cfg)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	remote.Close()
	// Remember the dashboard host for scheduled jobs when ServerAddress is
	// still the default. Never use the WebDAV endpoint or client IP here.
	if host := c.Request.Host; len(host) <= 320 {
		cfg.SiteHost = host
	}
	if err := cfg.Save(); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "backup.configure", nil)
	common.ApiSuccess(c, nil)
}

func TestBackupConnection(c *gin.Context) {
	cfg := readBackupSettings(c)
	if cfg == nil {
		return
	}
	remote, err := service.BackupRemote(cfg)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	if err := remote.Test(ctx); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func StartBackup(c *gin.Context) {
	task, created, err := service.StartManualBackup()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "backup.start", nil)
	common.ApiSuccess(c, gin.H{"task": task.ToResponse(), "created": created})
}

func RestoreBackup(c *gin.Context) {
	if !middleware.RequireSecurityProof(c, securityProofScopeBackupRestore, []string{secureVerificationMethod2FA, secureVerificationMethodPasskey}) {
		return
	}
	var input struct {
		Confirm string `json:"confirm"`
	}
	if err := common.DecodeJsonStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 512), &input); err != nil || input.Confirm != "RESTORE" {
		common.ApiErrorMsg(c, "type RESTORE to confirm the database replacement")
		return
	}
	task, err := service.StartDatabaseRestore(c.Param("name"), c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "backup.restore", gin.H{"name": c.Param("name"), "task_id": task.TaskID})
	common.ApiSuccess(c, task.ToResponse())
}

func GetBackupStatus(c *gin.Context) {
	cfg, err := model.GetBackupConfig()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	latest, err := model.GetLatestSystemTask(model.SystemTaskTypeDatabaseBackup)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	success, err := model.LastSuccessfulBackup()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	data := gin.H{"next_run_at": cfg.NextRunAt, "last_success_at": success, "latest": nil}
	if latest != nil {
		data["latest"] = latest.ToResponse()
	}
	restore, err := model.GetLatestSystemTask(model.SystemTaskTypeDatabaseRestore)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if restore != nil {
		data["restore"] = restore.ToResponse()
	}
	common.ApiSuccess(c, data)
}

func ListBackups(c *gin.Context) {
	remote, err := service.SavedBackupRemote()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	files, err := remote.List(ctx)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, files)
}

func VerifyBackup(c *gin.Context) {
	remote, err := service.SavedBackupRemote()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	defer remote.Close()
	if err := remote.Verify(c.Request.Context(), c.Param("name")); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

func DownloadBackup(c *gin.Context) {
	remote, err := service.SavedBackupRemote()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	defer remote.Close()
	name := c.Param("name")
	body, size, err := remote.Open(c.Request.Context(), name)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	defer body.Close()
	recordManageAudit(c, "backup.download", gin.H{"name": name})
	c.DataFromReader(http.StatusOK, size, "application/octet-stream", body, map[string]string{"Content-Disposition": "attachment; filename=\"" + name + "\"", "X-Content-Type-Options": "nosniff"})
}

func DeleteBackup(c *gin.Context) {
	if !middleware.RequireSecurityProof(c, securityProofScopeBackupDelete, []string{secureVerificationMethod2FA, secureVerificationMethodPasskey}) {
		return
	}
	remote, err := service.SavedBackupRemote()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	defer remote.Close()
	name := c.Param("name")
	if err := remote.Delete(c.Request.Context(), name); err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "backup.delete", gin.H{"name": name})
	common.ApiSuccess(c, nil)
}
