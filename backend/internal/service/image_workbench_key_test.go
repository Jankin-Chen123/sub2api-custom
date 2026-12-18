package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type workbenchKeyRepoStub struct {
	APIKeyRepository
	group   Group
	keys    []APIKey
	creates int
}

func (r *workbenchKeyRepoStub) ListWorkbenchKeys(_ context.Context, userID, groupID int64) ([]APIKey, error) {
	var keys []APIKey
	for _, k := range r.keys {
		if k.UserID == userID && k.GroupID != nil && *k.GroupID == groupID {
			keys = append(keys, k)
		}
	}
	return keys, nil
}

func (r *workbenchKeyRepoStub) CreateWorkbenchKeyIfAbsent(_ context.Context, key *APIKey) error {
	r.creates++
	key.ID = int64(100 + r.creates)
	r.keys = append(r.keys, *key)
	return nil
}

type workbenchGroupRepoStub struct {
	GroupRepository
	group Group
}

func (r *workbenchKeyRepoStub) WorkbenchGroupByName(_ context.Context, name string) (*Group, error) {
	if name != r.group.Name {
		return nil, ErrGroupNotFound
	}
	return &r.group, nil
}
func (r workbenchGroupRepoStub) GetByIDLite(context.Context, int64) (*Group, error) {
	return &r.group, nil
}
func (r workbenchGroupRepoStub) GetByID(context.Context, int64) (*Group, error) { return &r.group, nil }

func newWorkbenchKeyService(repo *workbenchKeyRepoStub) *APIKeyService {
	repo.group = Group{ID: 18, Name: "生图工作台专用", Status: StatusActive, Platform: PlatformOpenAI, AllowImageGeneration: true}
	return &APIKeyService{
		apiKeyRepo: repo, userRepo: subscriptionAPIKeyUserRepoStub{}, cfg: &config.Config{},
		groupRepo: workbenchGroupRepoStub{group: repo.group},
	}
}

func TestWorkbenchKeyConcurrentFirstVisitAndUserIsolation(t *testing.T) {
	repo := &workbenchKeyRepoStub{}
	svc := newWorkbenchKeyService(repo)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			id, err := svc.ensureWorkbenchKey(context.Background(), 42)
			if err != nil || id != 101 {
				t.Errorf("binding id=%d, err=%v", id, err)
			}
		})
	}
	wg.Wait()
	require.Equal(t, 1, repo.creates)
	require.Equal(t, int64(18), *repo.keys[0].GroupID)
	require.NotEmpty(t, repo.keys[0].Key)
	require.Equal(t, "生图专用", repo.keys[0].Name)
	id, err := svc.ensureWorkbenchKey(context.Background(), 43)
	require.NoError(t, err)
	require.Equal(t, int64(102), id)
	require.NotEqual(t, repo.keys[0].Key, repo.keys[1].Key)
}

func TestWorkbenchKeyExistingRestrictionsAndGroup(t *testing.T) {
	group, other := int64(18), int64(5)
	past := time.Now().Add(-time.Hour)
	repo := &workbenchKeyRepoStub{keys: []APIKey{
		{ID: 1, UserID: 42, GroupID: &other, Status: StatusActive},
		{ID: 2, UserID: 43, GroupID: &group, Status: StatusActive},
		{ID: 3, UserID: 42, GroupID: &group, Status: StatusDisabled},
		{ID: 4, UserID: 42, GroupID: &group, Status: StatusActive, ExpiresAt: &past},
		{ID: 5, UserID: 42, GroupID: &group, Status: StatusActive, Quota: 1, QuotaUsed: 1},
	}}
	svc := newWorkbenchKeyService(repo)
	_, err := svc.ensureWorkbenchKey(context.Background(), 42)
	require.ErrorIs(t, err, ErrAPIKeyUnavailable)
	repo.keys = append(repo.keys, APIKey{ID: 6, UserID: 42, GroupID: &group, Status: StatusActive}, APIKey{ID: 7, UserID: 42, GroupID: &group, Status: StatusActive})
	id, err := svc.ensureWorkbenchKey(context.Background(), 42)
	require.NoError(t, err)
	require.Equal(t, int64(6), id)
	repo.group.IsExclusive = true
	_, err = svc.ensureWorkbenchKey(context.Background(), 42)
	require.ErrorIs(t, err, ErrGroupNotAllowed)
	repo.group.IsExclusive = false
	repo.group.Name = "renamed"
	svc.groupRepo = workbenchGroupRepoStub{group: repo.group}
	_, err = svc.ensureWorkbenchKey(context.Background(), 42)
	require.ErrorIs(t, err, ErrGroupNotFound)
	svc.cfg.DedicatedImage.WorkbenchGroupID = 18
	id, err = svc.ensureWorkbenchKey(context.Background(), 42)
	require.NoError(t, err)
	require.Equal(t, int64(6), id)
	repo.group.AllowImageGeneration = false
	svc.groupRepo = workbenchGroupRepoStub{group: repo.group}
	_, err = svc.ensureWorkbenchKey(context.Background(), 42)
	require.Error(t, err)
	require.Zero(t, repo.creates)
}
