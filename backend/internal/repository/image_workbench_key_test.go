package repository

import (
	"context"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestWorkbenchKeyStoreLocksAndRechecksBeforeInsert(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer func() { _ = client.Close() }()
	repo := &apiKeyRepository{client: client}
	ctx := context.Background()
	groupID := int64(18)
	key := &service.APIKey{UserID: 42, GroupID: &groupID, Name: "生图专用", Status: service.StatusActive, Key: "local-test-only"}
	for _, exists := range []bool{false, true} {
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT .* FROM "users" .*FOR UPDATE`).WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
		existing := sqlmock.NewRows([]string{"id"})
		if exists {
			existing.AddRow(123)
		}
		mock.ExpectQuery(`SELECT .* FROM "api_keys".*"deleted_at" IS NULL.*"user_id".*"group_id"`).WithArgs(int64(42), groupID).WillReturnRows(existing)
		if !exists {
			mock.ExpectQuery(`INSERT INTO "api_keys" .*RETURNING "id"`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(123))
			mock.ExpectCommit()
			require.NoError(t, repo.CreateWorkbenchKeyIfAbsent(ctx, key))
			require.Equal(t, int64(123), key.ID)
		} else {
			mock.ExpectRollback()
			require.ErrorIs(t, repo.CreateWorkbenchKeyIfAbsent(ctx, key), service.ErrAPIKeyExists)
		}
	}
	mock.ExpectQuery(`SELECT .* FROM "api_keys".*"deleted_at" IS NULL.*"user_id".*"group_id".*ORDER BY .*"id" ASC`).WithArgs(int64(42), groupID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status", "expires_at", "quota", "quota_used"}).AddRow(123, "active", nil, 10, 1))
	keys, err := repo.ListWorkbenchKeys(ctx, 42, groupID)
	require.NoError(t, err)
	require.Len(t, keys, 1)
	require.Equal(t, int64(123), keys[0].ID)
	require.Equal(t, 1.0, keys[0].QuotaUsed)
	require.NoError(t, mock.ExpectationsWereMet())
}
