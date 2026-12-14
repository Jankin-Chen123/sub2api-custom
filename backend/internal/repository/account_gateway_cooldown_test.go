package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountRepository_GatewayCooldownCASMissDoesNotPublish(t *testing.T) {
	revision := time.Now().UTC()
	until := revision.Add(time.Minute)
	exec := &recordingSQLExecutor{result: rowsAffectedResult(0)}
	repo := newAccountRepositoryWithSQL(nil, exec, nil)
	ctx := context.Background()

	require.NoError(t, repo.SetGatewayAccountCooldown(ctx, 2, revision, until, "provider rejection"))
	require.NoError(t, repo.SetGatewayModelCooldown(ctx, 2, revision, "claude-haiku", until, string(service.GatewayFailureReasonUpstreamModel)))

	require.Len(t, exec.execQueries, 2)
	for _, query := range exec.execQueries {
		require.Contains(t, query, "AND updated_at = $2")
		require.Contains(t, query, "INSERT INTO scheduler_outbox (event_type, account_id)")
		require.Contains(t, query, "FROM changed")
	}
	require.Contains(t, exec.execQueries[0], "temp_unschedulable_until <= NOW()")
	require.Equal(t, revision, exec.execArgs[0][1])
	require.Equal(t, revision, exec.execArgs[1][1])
}
