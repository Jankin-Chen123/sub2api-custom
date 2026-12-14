package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type gatewayCatalogWorkerRepository struct {
	AccountRepository
	listCalls atomic.Int32
	commits   atomic.Int32
	limit     int
	account   Account
}

func (r *gatewayCatalogWorkerRepository) ListGatewayModelCatalogRecoveryCandidates(_ context.Context, _ time.Time, _, _ time.Duration, limit int) ([]int64, error) {
	r.listCalls.Add(1)
	r.limit = limit
	// Oversize the fixture to also verify the worker bounds a repository result.
	return []int64{1, 2, 3, 4, 5, 6, 7, 8}, nil
}

func (r *gatewayCatalogWorkerRepository) GetByID(_ context.Context, id int64) (*Account, error) {
	account := r.account
	account.ID = id
	return &account, nil
}

func (r *gatewayCatalogWorkerRepository) CommitGatewayModelCatalogVerification(_ context.Context, _ *Account, _ GatewayModelCatalogObservation) (bool, error) {
	r.commits.Add(1)
	return true, nil
}

type gatewayCatalogWorkerUpstream struct {
	HTTPUpstream
	started  chan *http.Request
	release  chan struct{}
	inFlight atomic.Int32
	peak     atomic.Int32
}

func (u *gatewayCatalogWorkerUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	active := u.inFlight.Add(1)
	defer u.inFlight.Add(-1)
	for peak := u.peak.Load(); active > peak && !u.peak.CompareAndSwap(peak, active); peak = u.peak.Load() {
	}
	u.started <- req
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-u.release:
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"gpt-listed"}]}`))}, nil
	}
}

func TestGatewayModelCatalogRecoveryWorkerBoundsAndLeadership(t *testing.T) {
	now := time.Now()
	repo := &gatewayCatalogWorkerRepository{account: Account{
		Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "mock-key", "base_url": "https://catalog.test"},
	}}
	setAccountModelRateLimitSnapshot(&repo.account, "gpt-listed", now.Add(gatewayModelCooldown), string(GatewayFailureReasonUpstreamModel), now)
	upstream := &gatewayCatalogWorkerUpstream{
		started: make(chan *http.Request, gatewayCatalogRecoveryBatch), release: make(chan struct{}),
	}
	cfg := &config.Config{}
	svc := &AccountTestService{cfg: cfg, accountRepo: repo, httpUpstream: upstream}
	lock := &fakeLeaderLockCache{}
	disabled := ProvideGatewayModelCatalogRecovery(svc, cfg, lock, nil)
	require.Nil(t, disabled.cancel)
	disabled.Stop()
	require.Zero(t, repo.listCalls.Load())

	worker := &GatewayModelCatalogRecovery{testService: svc, lockCache: lock, owner: "worker-1"}
	peer, err := lock.TryAcquireLeaderLock(t.Context(), gatewayCatalogRecoveryLockKey, "peer", time.Minute)
	require.NoError(t, err)
	require.True(t, peer)
	worker.checkCandidates(t.Context())
	require.Zero(t, repo.listCalls.Load())
	require.NoError(t, lock.ReleaseLeaderLock(t.Context(), gatewayCatalogRecoveryLockKey, "peer"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.checkCandidates(ctx)
	}()
	for range gatewayCatalogRecoveryParallel {
		select {
		case req := <-upstream.started:
			require.Equal(t, http.MethodGet, req.Method)
			require.Equal(t, "/v1/models", req.URL.Path)
			deadline, ok := req.Context().Deadline()
			require.True(t, ok)
			require.LessOrEqual(t, time.Until(deadline), gatewayModelCatalogCheckTimeout)
		case <-time.After(3 * time.Second):
			t.Fatal("model list fetch did not start")
		}
	}
	require.EqualValues(t, gatewayCatalogRecoveryParallel, upstream.inFlight.Load())
	close(upstream.release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("model catalog runner did not finish")
	}
	require.Equal(t, gatewayCatalogRecoveryBatch, repo.limit)
	require.EqualValues(t, gatewayCatalogRecoveryBatch, repo.commits.Load())
	require.EqualValues(t, gatewayCatalogRecoveryParallel, upstream.peak.Load())
	require.Empty(t, lock.heldBy(gatewayCatalogRecoveryLockKey))
}
