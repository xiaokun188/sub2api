package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func capabilitySignals(result, detail string) []AuthenticitySignal {
	return []AuthenticitySignal{
		{Signal: "capability_l2", Result: result, Detail: detail},
		{Signal: "capability_l3", Result: result, Detail: detail},
	}
}

func TestCapabilityPointSeparatesEvidenceFromTransportAndIdentity(t *testing.T) {
	for _, tc := range []struct {
		name    string
		signals []AuthenticitySignal
		want    string
	}{
		{"passed", capabilitySignals("pass", "exact answer"), "passed"},
		{"wrong answer", capabilitySignals("fail", "graded answer mismatch"), "failed"},
		{"transport error", capabilitySignals("skip", "probe request failed"), "unknown"},
		{"legacy ambiguous failure", capabilitySignals("fail", "answer mismatch"), "unknown"},
		{"no capability evidence", []AuthenticitySignal{{Signal: "self_report", Result: "pass"}}, "unknown"},
		{"one unanswered", []AuthenticitySignal{{Signal: "capability_l2", Result: "pass"}}, "unknown"},
		{"duplicate question", []AuthenticitySignal{{Signal: "capability_l2", Result: "pass"}, {Signal: "capability_l2", Result: "pass"}}, "unknown"},
		{"identity mismatch does not imply degradation", append(capabilitySignals("pass", "exact answer"), AuthenticitySignal{Signal: "self_report", Result: "fail"}), "passed"},
	} {
		t.Run(tc.name, func(t *testing.T) { require.Equal(t, tc.want, capabilityPointStatus(tc.signals)) })
	}
}

func TestCapabilitySummaryBoundsHistoryAndFiltersExactModel(t *testing.T) {
	now := time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC)
	m := &ChannelMonitor{PrimaryModel: "target", AuthenticityEnabled: true, AuthenticityEveryN: 10, IntervalSeconds: 60}
	history := []*AuthenticityHistoryEntry{{Model: "other", CheckedAt: now.Add(time.Minute), Signals: capabilitySignals("fail", "graded answer mismatch")}}
	for i := 24; i >= 0; i-- {
		history = append(history, &AuthenticityHistoryEntry{Model: "target", CheckedAt: now.Add(-time.Duration(i) * time.Minute), Signals: capabilitySignals("pass", "exact answer")})
	}
	out := buildMonitorCapabilitySummary(m, history, now)
	require.Equal(t, "passed", out.State)
	require.Len(t, out.Checks, 20)
	require.Equal(t, now, *out.CheckedAt)
	require.Equal(t, 600, out.IntervalSeconds)
	require.Equal(t, 1800, out.StaleAfterSeconds)
	require.Equal(t, "other", history[0].Model, "caller history must not be reordered")
	require.Equal(t, "stale", buildMonitorCapabilitySummary(m, history, now.Add(31*time.Minute)).State)
	history = append(history, &AuthenticityHistoryEntry{Model: "target", CheckedAt: now.Add(time.Second), Signals: capabilitySignals("skip", "probe request failed")})
	require.Equal(t, "unknown", buildMonitorCapabilitySummary(m, history, now.Add(2*time.Second)).State, "latest failed request must not reuse an older passing state")
}

func TestCapabilitySummaryDisabledAndUnselectedModels(t *testing.T) {
	m := &ChannelMonitor{PrimaryModel: "target", AuthenticityEnabled: true, AuthenticityModels: []string{"different"}}
	require.Equal(t, "disabled", buildMonitorCapabilitySummary(m, nil, time.Now()).State)
	m.AuthenticityModels = nil
	require.Equal(t, "unknown", buildMonitorCapabilitySummary(m, nil, time.Now()).State)
	m.CheckMode = MonitorCheckModeQuota
	require.Equal(t, "disabled", buildMonitorCapabilitySummary(m, nil, time.Now()).State)
}

type capabilityRepoStub struct {
	ChannelMonitorRepository
	monitors []*ChannelMonitor
	history  map[int64][]*AuthenticityHistoryEntry
	calls    int
}

func (r *capabilityRepoStub) ListEnabled(context.Context) ([]*ChannelMonitor, error) {
	return r.monitors, nil
}
func (r *capabilityRepoStub) ListRecentAuthenticityForMonitors(_ context.Context, ids []int64, models map[int64]string, limit int) (map[int64][]*AuthenticityHistoryEntry, error) {
	r.calls++
	return r.history, nil
}

func TestV2CapabilityBindingRespectsGroupModelPlatformAndVisibility(t *testing.T) {
	groupID, otherGroup := int64(7), int64(8)
	repo := &capabilityRepoStub{monitors: []*ChannelMonitor{{ID: 1, Provider: "openai", PrimaryModel: "target", AuthenticityEnabled: true, IntervalSeconds: 60}}}
	service := NewChannelMonitorV2Service(nil)
	service.SetCapabilityReader(NewChannelMonitorService(repo, nil))
	service.SetRuntimeReader(channelMonitorV2RuntimeStub{rt: ChannelMonitorRuntime{ShowAuthenticity: true}})
	cfg := &ChannelMonitorV2Config{AuthenticityBindings: []ChannelMonitorV2AuthenticityBinding{{Platform: "openai", GroupID: 7, MonitorID: 1}}}
	matrix := &ChannelMonitorV2Matrix{Items: []ChannelMonitorV2MatrixRow{
		{Platform: "openai", GroupID: &groupID},
		{Platform: "openai", GroupID: &groupID, Model: "target"},
		{Platform: "openai", GroupID: &groupID, Model: "other"},
		{Platform: "openai", GroupID: &groupID, Model: ChannelMonitorV2OtherModel},
		{Platform: "openai", GroupID: &otherGroup},
		{Platform: "anthropic", GroupID: &groupID},
		{Platform: "openai"},
	}}
	service.attachCapability(context.Background(), matrix, cfg, ChannelMonitorV2Filter{}, false)
	require.NotNil(t, matrix.Items[0].Capability)
	require.NotNil(t, matrix.Items[1].Capability)
	for _, row := range matrix.Items[2:] {
		require.Nil(t, row.Capability)
	}
	require.Equal(t, 1, repo.calls)
	service.SetRuntimeReader(channelMonitorV2RuntimeStub{})
	service.attachCapability(context.Background(), matrix, cfg, ChannelMonitorV2Filter{}, false)
	for _, row := range matrix.Items {
		require.Nil(t, row.Capability)
	}
	require.Equal(t, 1, repo.calls, "hidden results must not trigger a history query")
	service.attachCapability(context.Background(), matrix, cfg, ChannelMonitorV2Filter{}, true)
	require.NotNil(t, matrix.Items[0].Capability, "admin may inspect saved capability results")
	service.attachCapability(context.Background(), matrix, cfg, ChannelMonitorV2Filter{Models: []string{"different"}}, true)
	for _, row := range matrix.Items {
		require.Nil(t, row.Capability, "model filter must not display another model's results")
	}
}
