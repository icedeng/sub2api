package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWayviaUpstreamBillingV2(t *testing.T) {
	// Shour 的 V2 外层描述可用分组，每个分组内有独立的 V1 计费声明。
	const envelope = `{
		"object":"sub2api.key_billing","schema_version":2,"billing_scope":"token","billing_mode":"multi_group",
		"groups":[%s],"min_rate_multiplier":%g,"max_rate_multiplier":%g,"observed_at":"2026-12-19T00:51:53Z"
	}`
	const group = `{
		"group_id":%d,"group_name":%q,%s"platform":"openai","status":"active",
		"object":"sub2api.key_billing","schema_version":1,"billing_scope":"token",
		"group_rate_multiplier":%[4]g,"resolved_rate_multiplier":%[4]g,"peak_rate_enabled":false,
		"effective_rate_multiplier":%[4]g,"observed_at":"2026-12-19T00:51:53.223767999Z"
	}`
	pro := fmt.Sprintf(group, 1, " Pro ", "", 0.065)
	basic := fmt.Sprintf(group, 2, "Basic", `"group_description":" Notes ",`, 0.085)
	single := fmt.Sprintf(envelope, pro, 0.065, 0.065)
	for _, tt := range []struct {
		name, body string
		wantGroup  BillingGroupInfo
		wantRate   float64
		wantError  string
	}{
		{"single without description", single, BillingGroupInfo{Name: "Pro"}, 0.065, ""},
		{"single with description", fmt.Sprintf(envelope, basic, 0.085, 0.085), BillingGroupInfo{Name: "Basic", Description: "Notes"}, 0.085, ""},
		{"different rates", fmt.Sprintf(envelope, pro+","+basic, 0.065, 0.085), BillingGroupInfo{}, 1, "ambiguous_groups"},
		{"same rate different groups", fmt.Sprintf(envelope, pro+","+strings.ReplaceAll(basic, "0.085", "0.065"), 0.065, 0.065), BillingGroupInfo{}, 1, "ambiguous_groups"},
		{"empty groups", fmt.Sprintf(envelope, "", 0.065, 0.065), BillingGroupInfo{}, 1, "invalid_response"},
		{"wrong mode", strings.Replace(single, "multi_group", "unknown", 1), BillingGroupInfo{}, 1, "invalid_response"},
		{"wrong scope", strings.Replace(single, "token", "request", 1), BillingGroupInfo{}, 1, "invalid_response"},
		{"wrong nested version", strings.Replace(single, `"schema_version":1`, `"schema_version":2`, 1), BillingGroupInfo{}, 1, "invalid_response"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rate, notes := 1.0, "local notes"
			account := &Account{
				ID: 17, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive,
				Name: "local", Notes: &notes, RateMultiplier: &rate,
				Credentials: map[string]any{"api_key": "key", "base_url": "https://relay.example"},
				Extra: map[string]any{
					UpstreamBillingProbeEnabledExtraKey:     true,
					UpstreamBillingGroupSyncEnabledExtraKey: true,
					UpstreamBillingRateSyncEnabledExtraKey:  true,
				},
			}
			repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{account.ID: account}}
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tt.body))}}
			svc := newUpstreamBillingProbeTestService(repo, upstream, &upstreamBillingProbeSettingRepo{})
			preview, err := svc.PreviewGroup(context.Background(), account)
			if tt.wantError == "" {
				require.NoError(t, err)
				require.Equal(t, tt.wantGroup, *preview)
			} else {
				require.Error(t, err)
			}
			require.Equal(t, "local", account.Name)
			upstream.resp.Body = io.NopCloser(strings.NewReader(tt.body))
			snapshot, err := svc.probeScheduledAccount(context.Background(), account.ID, 30)
			require.NoError(t, err)
			require.NotNil(t, snapshot)
			require.Equal(t, tt.wantError, snapshot.LastError)
			require.Equal(t, tt.wantRate, *account.RateMultiplier)
			if tt.wantError != "" {
				require.Equal(t, UpstreamBillingProbeStatusFailed, snapshot.Status)
				require.Nil(t, snapshot.SyncedRateMultiplier)
				require.Equal(t, "local", account.Name)
				require.Equal(t, "local notes", *account.Notes)
				return
			}
			require.Equal(t, UpstreamBillingProbeStatusOK, snapshot.Status)
			require.Equal(t, 1, snapshot.Data["schema_version"])
			require.Equal(t, tt.wantRate, snapshot.Data["resolved_rate_multiplier"])
			require.NotContains(t, snapshot.Data, "groups")
			require.NotContains(t, snapshot.Data, "group_name")
			require.Equal(t, tt.wantGroup.Name, account.Name)
			if tt.wantGroup.Description == "" {
				require.Equal(t, "local notes", *account.Notes)
			} else {
				require.Equal(t, tt.wantGroup.Description, *account.Notes)
			}
		})
	}
}
