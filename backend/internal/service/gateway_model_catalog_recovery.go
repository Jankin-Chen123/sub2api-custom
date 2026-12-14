package service

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
)

const (
	gatewayCatalogRecoveryInterval = 30 * time.Second
	gatewayCatalogRecoveryMinAge   = 30 * time.Second
	gatewayCatalogAccountInterval  = 60 * time.Second
	gatewayCatalogRecoveryRunLimit = 25 * time.Second
	gatewayCatalogRecoveryLockTTL  = 35 * time.Second
	gatewayCatalogRecoveryBatch    = 6
	gatewayCatalogRecoveryParallel = 2
	gatewayCatalogRecoveryLockKey  = "gateway:model-catalog-recovery"
)

type gatewayCatalogRecoveryRepository interface {
	ListGatewayModelCatalogRecoveryCandidates(context.Context, time.Time, time.Duration, time.Duration, int) ([]int64, error)
}

// GatewayModelCatalogRecovery periodically checks catalogue evidence for recent
// model failures only. The worker has no dependency on generation paths.
type GatewayModelCatalogRecovery struct {
	testService *AccountTestService
	lockCache   LeaderLockCache
	db          *sql.DB
	owner       string
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

func ProvideGatewayModelCatalogRecovery(testService *AccountTestService, cfg *config.Config, lockCache LeaderLockCache, db *sql.DB) *GatewayModelCatalogRecovery {
	worker := &GatewayModelCatalogRecovery{testService: testService, lockCache: lockCache, db: db, owner: uuid.NewString()}
	if cfg == nil || !cfg.Gateway.ModelCatalogAutoRecoveryEnabled {
		return worker
	}
	ctx, cancel := context.WithCancel(context.Background())
	worker.cancel = cancel
	worker.wg.Add(1)
	go worker.run(ctx)
	return worker
}

func (w *GatewayModelCatalogRecovery) Stop() {
	if w.cancel != nil {
		w.cancel()
		w.wg.Wait()
	}
}

func (w *GatewayModelCatalogRecovery) run(ctx context.Context) {
	defer w.wg.Done()
	ticker := time.NewTicker(gatewayCatalogRecoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.checkCandidates(ctx)
		}
	}
}

func (w *GatewayModelCatalogRecovery) checkCandidates(ctx context.Context) {
	repo, ok := w.testService.accountRepo.(gatewayCatalogRecoveryRepository)
	if !ok {
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, gatewayCatalogRecoveryRunLimit)
	defer cancel()
	lockCtx, cancelLock := context.WithTimeout(runCtx, 2*time.Second)
	release, acquired := tryAcquireSingletonLeaderLock(lockCtx, w.lockCache, w.db, gatewayCatalogRecoveryLockKey, w.owner, gatewayCatalogRecoveryLockTTL)
	cancelLock()
	if !acquired {
		return
	}
	defer release()

	accounts, err := repo.ListGatewayModelCatalogRecoveryCandidates(runCtx, time.Now().UTC(),
		gatewayCatalogRecoveryMinAge, gatewayCatalogAccountInterval, gatewayCatalogRecoveryBatch)
	if err != nil {
		slog.Warn("gateway_model_catalog_candidates_failed")
		return
	}
	var group errgroup.Group
	group.SetLimit(gatewayCatalogRecoveryParallel)
	for _, id := range accounts[:min(len(accounts), gatewayCatalogRecoveryBatch)] {
		if runCtx.Err() != nil {
			break
		}
		group.Go(func() error {
			account, err := w.testService.accountRepo.GetByID(runCtx, id)
			if err != nil || account == nil || !gatewayModelCatalogRecoveryEligible(account) || !account.IsSchedulable() {
				return nil
			}
			now := time.Now().UTC()
			if len(gatewayCurrentModelCatalogCooldowns(account, now)) == 0 {
				return nil
			}
			previous, err := time.Parse(time.RFC3339, gatewayModelCatalogObservation(account).CheckedAt)
			if err == nil && now.Sub(previous) < gatewayCatalogAccountInterval {
				return nil
			}
			if _, err := w.testService.VerifyGatewayModelCatalog(runCtx, account); err != nil && runCtx.Err() == nil {
				slog.Warn("gateway_model_catalog_recovery_write_failed", "account_id", id)
			}
			return nil
		})
	}
	_ = group.Wait()
}
