package model

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCDNIPCandidatesAreAdminOnlyInUsageLogs(t *testing.T) {
	truncateTables(t)
	prevExport, prevConsume := common.DataExportEnabled, common.LogConsumeEnabled
	common.DataExportEnabled, common.LogConsumeEnabled = false, true
	t.Cleanup(func() { common.DataExportEnabled, common.LogConsumeEnabled = prevExport, prevConsume })

	const resolvedIP = "198.51.100.1"
	candidates := []common.CDNIPCandidate{{Header: "X-Cdn-Ip", IP: "203.0.113.2"}}
	for _, tc := range []struct {
		id                       int
		name, setting, visibleIP string
	}{
		{930151, "private", `{"record_ip_log":false}`, ""},
		{930152, "opt-in", `{"record_ip_log":true}`, resolvedIP},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, DB.Create(&User{Id: tc.id, Username: tc.name, AffCode: tc.name, Setting: tc.setting}).Error)
			require.NoError(t, DB.Create(&Token{Id: tc.id, UserId: tc.id, Name: tc.name, Key: tc.name}).Error)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("GET", "/", nil)
			c.Set(common.RequestClientIPKey, resolvedIP)
			c.Set(common.CDNIPCandidatesKey, candidates)
			RecordConsumeLog(c, tc.id, RecordConsumeLogParams{TokenId: tc.id})
			RecordErrorLog(c, RecordErrorLogParams{UserId: tc.id, TokenId: tc.id})
			RecordTaskBillingLog(RecordTaskBillingLogParams{UserId: tc.id, TokenId: tc.id, LogType: LogTypeRefund, RequestIP: resolvedIP, CDNIPCandidates: candidates})

			for _, admin := range []bool{true, false} {
				logs, _, err := GetUserLogs(tc.id, LogTypeUnknown, "usage", 0, 0, "", "", 0, 10, "", "", "", admin)
				require.NoError(t, err)
				require.Len(t, logs, 3)
				for _, log := range logs {
					assert.Equal(t, tc.visibleIP, log.Ip)
					if !admin {
						assert.NotContains(t, log.Other, candidates[0].IP)
						continue
					}
					var other struct {
						AdminInfo struct {
							RequestIP  string                  `json:"request_ip"`
							Candidates []common.CDNIPCandidate `json:"cdn_ip_candidates"`
						} `json:"admin_info"`
					}
					require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
					assert.Equal(t, resolvedIP, other.AdminInfo.RequestIP)
					assert.Equal(t, candidates, other.AdminInfo.Candidates)
				}
			}
			tokenLogs, err := GetLogByTokenId(tc.id)
			require.NoError(t, err)
			require.Len(t, tokenLogs, 3)
			for _, log := range tokenLogs {
				assert.NotContains(t, log.Other, candidates[0].IP)
			}
		})
	}
}
