package service

import (
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// IssueExternalChannelKey creates a dedicated accounting token: usage goes
// through normal billing for the issuing admin, not through a personal key.
func IssueExternalChannelKey(userID, channelID int, name string, allowDisabled bool) (string, error) {
	name, err := NormalizeUserTokenName(name)
	if err != nil {
		return "", err
	}
	// Existence, not status, is the requirement for binding a channel.
	if _, err := model.GetChannelById(channelID, false); err != nil {
		return "", err
	}
	secret, err := common.GenerateKey()
	if err != nil {
		return "", ErrTokenKeyGenerateFailed
	}
	now := common.GetTimestamp()
	token := &model.Token{
		UserId: userID, Name: name, Key: model.ExternalKeyDigest(secret),
		ExternalChannelId: channelID, ExternalAllowDisabled: allowDisabled,
		Status: common.TokenStatusEnabled, CreatedTime: now, AccessedTime: now,
		ExpiredTime: -1, UnlimitedQuota: true,
	}
	if err := token.Insert(); err != nil {
		return "", err
	}
	return "sk-" + model.ExternalKeyPrefix + secret, nil
}

// ExternalChannelAccess is a request snapshot. Listing, initial selection
// and retries must all use this same channel and its client-facing models.
type ExternalChannelAccess struct {
	Channel         *model.Channel
	Models          []string
	mappingPrefixes []string
}

func NewExternalChannelAccess(channel *model.Channel) (*ExternalChannelAccess, error) {
	mappings, err := model.ParseChannelModelMapping(channel.GetModelMapping())
	if err != nil {
		return nil, err
	}
	access := &ExternalChannelAccess{Channel: channel, Models: channel.GetModels()}
	for source := range mappings {
		access.Models = append(access.Models, source)
		if prefix, wildcard := strings.CutSuffix(source, "*"); wildcard {
			access.mappingPrefixes = append(access.mappingPrefixes, prefix)
		}
	}
	slices.Sort(access.Models)
	access.Models = slices.Compact(access.Models)
	return access, nil
}

func (access *ExternalChannelAccess) AllowsModel(name string) bool {
	if name == "" {
		return false
	}
	if _, found := slices.BinarySearch(access.Models, name); found {
		return true
	}
	// Ordinary model lists support exact and protocol-normalized names. Only
	// model_mapping sources authorize arbitrary trailing wildcard prefixes.
	if normalized := ratio_setting.FormatMatchingModelName(name); normalized != name && slices.Contains(access.Channel.GetModels(), normalized) {
		return true
	}
	for _, prefix := range access.mappingPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
