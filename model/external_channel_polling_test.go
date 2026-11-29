package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An external key reloads its channel from the DB on each request, even on
// nodes with memory routing enabled. Polling must advance across those copies.
func TestBoundChannelRequestsRotateOnlyEnabledUpstreamKeys(t *testing.T) {
	oldCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	channel := &Channel{Name: "partner-pool", Key: "first\nretired\nthird", Status: common.ChannelStatusManuallyDisabled, ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeyMode: constant.MultiKeyModePolling, MultiKeyStatusList: map[int]int{1: common.ChannelStatusAutoDisabled}}}
	require.NoError(t, DB.Create(channel).Error)
	InitChannelCache()
	t.Cleanup(func() { DB.Delete(channel); InitChannelCache(); common.MemoryCacheEnabled = oldCache })
	for _, want := range []string{"first", "third", "first"} {
		current, err := GetChannelById(channel.Id, true)
		require.NoError(t, err)
		key, _, apiErr := current.GetNextEnabledKey()
		require.Nil(t, apiErr)
		assert.Equal(t, want, key)
	}
}
