package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestChannelMonitorCapabilityHistoryUsesExactPairsAndBounds(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := &channelMonitorRepository{db: db}
	checked := time.Now().UTC()
	mock.ExpectQuery(`WITH targets AS`).WithArgs(pq.Array([]int64{4}), pq.Array([]string{"target"}), 20).
		WillReturnRows(sqlmock.NewRows([]string{"monitor_id", "model", "signals", "checked_at"}).
			AddRow(4, "target", `[{"signal":"capability_l2","result":"skip","detail":"probe request failed"}]`, checked))
	results, err := repo.ListRecentAuthenticityForMonitors(context.Background(), []int64{4, 5}, map[int64]string{4: "target"}, 100)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "skip", results[4][0].Signals[0].Result)
	require.Equal(t, checked, results[4][0].CheckedAt)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestChannelMonitorCapabilityEmptyTargetsDoNotQuery(t *testing.T) {
	repo := &channelMonitorRepository{}
	results, err := repo.ListRecentAuthenticityForMonitors(context.Background(), nil, nil, 20)
	require.NoError(t, err)
	require.Empty(t, results)
}
