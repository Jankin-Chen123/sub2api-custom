package repository

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestAdaptiveRouteEvidence(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	now := time.Now()
	since := now.Add(-15 * time.Minute)
	rows := sqlmock.NewRows([]string{"account_id", "gid", "requested", "upstream", "endpoint", "health", "probe", "provider"}).
		AddRow(1, 7, "alias", "target", "/v1/responses", "failed", false, "").
		AddRow(1, 8, "alias", "", "", "healthy", true, "openai")
	mock.ExpectQuery(regexp.QuoteMeta(adaptiveRouteSQL)).WithArgs(since, now, 3).WillReturnRows(rows)
	events, err := (&opsRepository{db: db}).AdaptiveRouteEvidence(context.Background(), since, now, 3)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.Equal(t, "target", events[0].Upstream)
	require.Equal(t, "failed", events[0].Health)
	require.Equal(t, int64(8), events[1].GroupID)
	require.True(t, events[1].Probe)
	require.NoError(t, mock.ExpectationsWereMet())
}
