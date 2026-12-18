package service

import (
	"context"
	"errors"
	"strconv"
)

const defaultWorkbenchGroupName = "生图工作台专用"

type workbenchKeyRepository interface {
	WorkbenchGroupByName(ctx context.Context, name string) (*Group, error)
	ListWorkbenchKeys(ctx context.Context, userID, groupID int64) ([]APIKey, error)
	CreateWorkbenchKeyIfAbsent(ctx context.Context, key *APIKey) error
}

func (s *APIKeyService) workbenchGroup(ctx context.Context, repo workbenchKeyRepository) (*Group, error) {
	if id := s.cfg.DedicatedImage.WorkbenchGroupID; id != 0 {
		return s.groupRepo.GetByIDLite(ctx, id)
	}
	return repo.WorkbenchGroupByName(ctx, defaultWorkbenchGroupName)
}

// ResolveWorkbenchKey loads the billing identity server-side. Each request
// receives a fresh key snapshot even when provisioning is coalesced.
func (s *APIKeyService) ResolveWorkbenchKey(ctx context.Context, userID int64) (*APIKey, error) {
	id, err := s.ensureWorkbenchKey(ctx, userID)
	if err != nil {
		return nil, err
	}
	key, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if key == nil || key.ID != id || key.UserID != userID || key.Group == nil || key.GroupID == nil || key.Group.ID != *key.GroupID || !s.isWorkbenchGroup(key.Group) {
		return nil, ErrAPIKeyUnavailable
	}
	return key, nil
}

func (s *APIKeyService) isWorkbenchGroup(group *Group) bool {
	if id := s.cfg.DedicatedImage.WorkbenchGroupID; id != 0 {
		return group.ID == id
	}
	return group.Name == defaultWorkbenchGroupName
}

func (s *APIKeyService) ensureWorkbenchKey(ctx context.Context, userID int64) (int64, error) {
	if userID <= 0 {
		return 0, ErrGroupNotAllowed
	}
	result, err, _ := s.workbenchKeyGroup.Do(strconv.FormatInt(userID, 10), func() (any, error) {
		repo, ok := s.apiKeyRepo.(workbenchKeyRepository)
		if !ok {
			return nil, errors.New("workbench key repository unavailable")
		}
		group, err := s.workbenchGroup(ctx, repo)
		if err != nil {
			return nil, err
		}
		if group == nil || group.ID <= 0 || !group.IsActive() || group.Platform != PlatformOpenAI || !GroupAllowsImageGeneration(group) {
			return nil, ErrGroupNotAllowed
		}
		user, err := s.userRepo.GetByID(ctx, userID)
		if err != nil {
			return nil, err
		}
		if !s.canUserBindGroup(ctx, user, group) {
			return nil, ErrGroupNotAllowed
		}
		id, err := findWorkbenchKey(ctx, repo, userID, group.ID)
		if err != nil || id != 0 {
			return id, err
		}
		key, err := s.createAPIKey(ctx, userID, CreateAPIKeyRequest{Name: "生图专用", GroupID: &group.ID}, repo.CreateWorkbenchKeyIfAbsent)
		if errors.Is(err, ErrAPIKeyExists) {
			// Another replica finished provisioning while we waited for the user lock.
			return findWorkbenchKey(ctx, repo, userID, group.ID)
		}
		if err != nil {
			return nil, err
		}
		return key.ID, nil
	})
	if err != nil {
		return 0, err
	}
	id, ok := result.(int64)
	if !ok || id <= 0 {
		return 0, ErrAPIKeyUnavailable
	}
	return id, nil
}

func findWorkbenchKey(ctx context.Context, repo workbenchKeyRepository, userID, groupID int64) (int64, error) {
	keys, err := repo.ListWorkbenchKeys(ctx, userID, groupID)
	if err != nil || len(keys) == 0 {
		return 0, err
	}
	for i := range keys {
		key := &keys[i]
		if key.IsActive() && !key.IsExpired() && !key.IsQuotaExhausted() {
			return key.ID, nil
		}
	}
	// Never replace a disabled, expired or depleted key to bypass its limits.
	return 0, ErrAPIKeyUnavailable
}
