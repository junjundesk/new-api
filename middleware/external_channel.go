package middleware

import (
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func externalChannelRelay(c *gin.Context, token *model.Token, owner *model.UserBase) {
	if owner.Role < common.RoleAdminUser || !authz.Can(owner.Id, owner.Role, authz.ChannelOperate) {
		abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgAuthInsufficientPrivilege))
		return
	}
	common.SetContextKey(c, constant.ContextKeyUsingGroup, owner.Group)
	if err := SetupContextForToken(c, token); err != nil {
		abortWithOpenAiMessage(c, http.StatusUnauthorized, i18n.T(c, i18n.MsgTokenInvalid))
		return
	}
	common.SetContextKey(c, constant.ContextKeyExternalKeyID, token.Id)
	start := time.Now()
	// Upstream failures use the normal detailed error writer. Also account for
	// rejections before an upstream attempt (disabled channel, quota, bad model).
	defer func() {
		status := c.Writer.Status()
		if status < 400 || !constant.ErrorLogEnabled || common.GetContextKeyBool(c, constant.ContextKeyExternalErrorLogged) {
			return
		}
		model.RecordErrorLog(c, model.RecordErrorLogParams{
			UserId: owner.Id, ChannelId: token.ExternalChannelId,
			TokenId: token.Id, TokenName: token.Name,
			ModelName: c.GetString("original_model"), Group: owner.Group,
			UseTimeSeconds: int(time.Since(start) / time.Second),
			Content:        http.StatusText(status), Other: map[string]interface{}{"status_code": status},
		})
	}()
	channel, err := model.GetChannelById(token.ExternalChannelId, true)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorInvalidChannelId))
		return
	}
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusInternalServerError, i18n.T(c, i18n.MsgDatabaseError))
		return
	}
	allowManualDisable := token.ExternalAllowDisabled && channel.Status == common.ChannelStatusManuallyDisabled
	if channel.Status != common.ChannelStatusEnabled && !allowManualDisable {
		abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorChannelDisabled))
		return
	}
	// For a private channel, an upstream failure must not turn manual disable
	// into auto-disable: a health check could then re-enable ordinary routing.
	// This is the DB snapshot for this request, not the cached/persisted channel.
	if allowManualDisable {
		channel.AutoBan = common.GetPointer(0)
	}
	access, err := service.NewExternalChannelAccess(channel)
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, i18n.MsgDistributorInvalidChannelId))
		return
	}
	common.SetContextKey(c, constant.ContextKeyExternalChannelAccess, access)
	c.Next()
}
