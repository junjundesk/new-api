package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

// RenameGroups is a root-only settings operation. ChannelWrite by itself
// must never grant permission to move users, change prices or rebind keys.
func RenameGroups(c *gin.Context) {
	var req model.GroupRenameRequest
	if err := common.DecodeJsonStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20), &req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	impact, err := model.RenameGroups(req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if req.PreviewID != "" {
		recordManageAudit(c, "option.group_rename", map[string]interface{}{
			"repair": req.Repair, "renames": req.Renames,
			"channels": impact.Channels, "tokens": impact.Tokens, "users": impact.Users,
			"chains": impact.Chains, "subscriptions": impact.Subscriptions, "activities": impact.Activities,
			"cache_warning": impact.CacheWarning,
		})
	}
	common.ApiSuccess(c, impact)
}

func GetGroups(c *gin.Context) {
	groupRatios := ratio_setting.GetGroupRatioCopy()
	groupNames := make([]string, 0, len(groupRatios))
	for groupName := range groupRatios {
		groupNames = append(groupNames, groupName)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    groupNames,
		"ratios":  groupRatios,
	})
}

func GetUserGroups(c *gin.Context) {
	usableGroups := make(map[string]map[string]interface{})
	userGroup := ""
	userId := c.GetInt("id")
	userGroup, _ = model.GetUserGroup(userId, false)
	activityOverrides := service.GetActivityOverrides(service.GetActiveActivityViews(userId))
	userUsableGroups := service.GetUserUsableGroupsWithActivity(userId, userGroup)
	modelSpecificGroups := model.GetGroupsWithModelSpecificRatio()
	for groupName, _ := range ratio_setting.GetGroupRatioCopy() {
		// UserUsableGroups contains the groups that the user can use
		if desc, ok := userUsableGroups[groupName]; ok {
			usableGroups[groupName] = map[string]interface{}{
				"ratio":                    service.GetUserGroupRatioWithActivity(userGroup, groupName, activityOverrides),
				"desc":                     desc,
				"has_model_specific_ratio": modelSpecificGroups[groupName],
				"chain_selectable":         service.IsUserSelectableGroup(userGroup, groupName),
			}
		}
	}
	if _, ok := userUsableGroups["auto"]; ok {
		usableGroups["auto"] = map[string]interface{}{
			"ratio":                    "自动",
			"desc":                     setting.GetUsableGroupDescription("auto"),
			"has_model_specific_ratio": false,
			"chain_selectable":         false,
		}
	}
	chains, err := model.GetUserChannelChains(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	for _, chain := range chains {
		chainItems, err := chain.GetItems()
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if chainItems == nil {
			chainItems = []model.UserChannelChainItem{}
		}
		chainGroups := chain.GetGroupList()
		hasModelSpecificRatio := false
		for _, groupName := range chainGroups {
			if modelSpecificGroups[groupName] {
				hasModelSpecificRatio = true
				break
			}
		}
		usableGroups["chain:"+chain.ChainId] = map[string]interface{}{
			"custom_chain":             true,
			"chain_groups":             chainGroups,
			"chain_type":               chain.GetType(),
			"chain_items":              chainItems,
			"chain_selectable":         false,
			"desc":                     chain.Name,
			"ratio":                    "自动",
			"has_model_specific_ratio": hasModelSpecificRatio,
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    usableGroups,
	})
}
