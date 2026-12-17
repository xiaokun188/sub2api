package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMediaVideoSettlementCostRecordsOnlyBilledSeconds(t *testing.T) {
	for _, tc := range []struct {
		units      string
		duration   int
		tokens     int
		wantUnits  int
		wantSecond int
	}{
		{"seconds", 5, 0, 5, 5},
		{"request", 5, 0, 1, 0},
		{"tokens", 5, 9, 9, 0},
		{"seconds", 0, 0, 0, 0},
	} {
		t.Run(tc.units, func(t *testing.T) {
			cost, err := mediaVideoSettlementCost(&MediaVideoTask{
				BillingUnits: tc.units,
				Duration:     tc.duration,
				OutputTokens: tc.tokens,
				UnitCost:     CostBreakdown{TotalCost: 0.20, ActualCost: 0.05},
			})
			if tc.wantUnits == 0 {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantSecond, cost.VideoBilledSeconds)
			require.InDelta(t, 0.20*float64(tc.wantUnits), cost.TotalCost, 1e-9)
			require.InDelta(t, 0.05*float64(tc.wantUnits), cost.ActualCost, 1e-9)
		})
	}
}

func TestCalculateVideoCostRecordsTotalBilledSeconds(t *testing.T) {
	price := 0.20
	cost := (&BillingService{}).CalculateVideoCost("wan3.0-video", "480p", 2, 5, &VideoPriceConfig{Price480P: &price}, 0.25)
	require.Equal(t, 10, cost.VideoBilledSeconds)
	require.InDelta(t, 2, cost.TotalCost, 1e-9)
	require.InDelta(t, 0.50, cost.ActualCost, 1e-9)
}
