package repository

import (
	"context"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/apikey"
	"github.com/Wei-Shaw/sub2api/ent/group"
	"github.com/Wei-Shaw/sub2api/ent/user"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// WorkbenchGroupByName avoids loading every group's account statistics on each estimate.
func (r *apiKeyRepository) WorkbenchGroupByName(ctx context.Context, name string) (*service.Group, error) {
	row, err := r.client.Group.Query().Where(group.NameEQ(name), group.PlatformEQ(service.PlatformOpenAI), group.StatusEQ(service.StatusActive), group.DeletedAtIsNil()).Only(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrGroupNotFound, nil)
	}
	return groupEntityToService(row), nil
}

// Read only the fields needed to select the oldest usable key. The workbench
// never needs to fetch the user's collection of secrets or usage logs.
func (r *apiKeyRepository) ListWorkbenchKeys(ctx context.Context, userID, groupID int64) ([]service.APIKey, error) {
	rows, err := r.activeQuery().Where(apikey.UserIDEQ(userID), apikey.GroupIDEQ(groupID)).
		Select(apikey.FieldID, apikey.FieldStatus, apikey.FieldExpiresAt, apikey.FieldQuota, apikey.FieldQuotaUsed).
		Order(dbent.Asc(apikey.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]service.APIKey, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, service.APIKey{ID: row.ID, Status: row.Status, ExpiresAt: row.ExpiresAt, Quota: row.Quota, QuotaUsed: row.QuotaUsed})
	}
	return keys, nil
}

func (r *apiKeyRepository) CreateWorkbenchKeyIfAbsent(ctx context.Context, key *service.APIKey) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize first visits across app replicas, then check again inside the lock.
	if _, err = tx.User.Query().Where(user.IDEQ(key.UserID)).ForUpdate().OnlyID(ctx); err != nil {
		return err
	}
	locked := &apiKeyRepository{client: tx.Client()}
	exists, err := locked.activeQuery().Where(apikey.UserIDEQ(key.UserID), apikey.GroupIDEQ(*key.GroupID)).Exist(ctx)
	if err != nil {
		return err
	}
	if exists {
		return service.ErrAPIKeyExists
	}
	if err = locked.Create(ctx, key); err != nil {
		return err
	}
	return tx.Commit()
}
