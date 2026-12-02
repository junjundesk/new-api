package controller

import (
	"errors"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func CreateExternalChannelKey(c *gin.Context) {
	var request struct {
		Name          string `json:"name" binding:"required"`
		ChannelID     int    `json:"channel_id" binding:"gt=0"`
		AllowDisabled bool   `json:"allow_disabled"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	key, err := service.IssueExternalChannelKey(c.GetInt("id"), request.ChannelID, request.Name, request.AllowDisabled)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiErrorI18n(c, i18n.MsgDistributorInvalidChannelId)
		return
	}
	if err != nil {
		respondTokenValidationError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"key": key})
}

func GetExternalChannelKeys(c *gin.Context) {
	page := common.GetPageQuery(c)
	if page.Page < 1 || page.PageSize < 1 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	keys, total, err := model.ListExternalChannelKeys(page, c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	page.SetItems(keys)
	page.SetTotal(int(total))
	common.ApiSuccess(c, page)
}

func RevealExternalChannelKey(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	key, err := model.RevealExternalChannelKey(id, c.GetInt("id"))
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			common.SysError("failed to reveal external channel key: " + err.Error())
		}
		common.ApiErrorI18n(c, i18n.MsgNotFound)
		return
	}
	common.ApiSuccess(c, gin.H{"key": key})
}

func RevokeExternalChannelKey(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err = model.RevokeExternalChannelKey(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorI18n(c, i18n.MsgNotFound)
			return
		}
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}
