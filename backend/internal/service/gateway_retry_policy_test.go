package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestGatewayProviderRejectionRequiresSpecificUpstreamEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   GatewayFailureReason
	}{
		{"balance", 403, `{"error":{"type":"permission_error","message":"Insufficient balance."}}`, GatewayFailureReasonUpstreamBalance},
		{"account balance", 403, `{"error":{"message":"insufficient account balance"}}`, GatewayFailureReasonUpstreamBalance},
		{"invalid upstream key", 401, `{"error":{"code":"invalid_api_key","message":"Invalid key"}}`, GatewayFailureReasonUpstreamKey},
		{"model absence", 404, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-haiku"}}`, GatewayFailureReasonUpstreamModel},
		{"missing route", 404, `{"error":{"type":"not_found_error","message":"Path /v1/messages not found"}}`, ""},
		{"content policy", 403, `{"error":{"code":"content_policy_violation","message":"insufficient balance"}}`, GatewayFailureReasonContentPolicy},
		{"generic forbidden", 403, `{"error":{"type":"permission_error","message":"Forbidden"}}`, ""},
		{"echoed top-level request", 403, `{"error":{"message":"Forbidden"},"input":"insufficient balance"}`, ""},
		{"echoed inside message", 403, `{"error":{"message":"Rejected input: insufficient balance"}}`, ""},
		{"caller quota", 403, `{"error":{"code":"insufficient_user_quota","message":"insufficient balance"}}`, ""},
		{"non-error text", 403, "insufficient balance", ""},
		{"success status", 200, `{"error":{"message":"insufficient balance"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, classifyGatewayUpstreamRejection(tc.status, []byte(tc.body)))
		})
	}
}

func TestGatewayUpstreamRetryBudgetWindowAndCancelledAttempt(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := WithGatewayUpstreamAttemptBudget(parent, &config.Config{Gateway: config.GatewayConfig{
		MaxUpstreamAttempts:        4,
		UpstreamRetryWindowSeconds: 20,
	}})
	budget := gatewayUpstreamAttemptBudgetFrom(ctx)
	require.Same(t, budget, gatewayUpstreamAttemptBudgetFrom(WithGatewayUpstreamAttemptBudget(ctx, nil)))
	require.True(t, budget.deadline.IsZero(), "the first inference has no retry deadline")
	require.NoError(t, StartGatewayUpstreamAttempt(ctx))
	require.True(t, budget.deadline.IsZero())

	attempt, cancelAttempt := context.WithCancel(ctx)
	cancelAttempt()
	require.ErrorIs(t, StartGatewayUpstreamAttempt(attempt), context.Canceled)
	require.Equal(t, 1, budget.attempts)

	NoteGatewayUpstreamAttemptFailed(ctx)
	require.WithinDuration(t, time.Now().Add(20*time.Second), budget.deadline, time.Second)
	require.True(t, GatewayUpstreamRetryFits(ctx, 10*time.Second))
	require.False(t, GatewayUpstreamRetryFits(ctx, 30*time.Second))
	budget.deadline = time.Now().Add(-time.Second)
	err := StartGatewayUpstreamAttempt(ctx)
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, GatewayFailureReasonRetryBudget, failover.Reason)
	require.False(t, failover.ShouldRetryNextAccount())
	require.False(t, failover.ShouldReportAccountScheduleFailure())

	cancel()
	require.ErrorIs(t, StartGatewayUpstreamAttempt(context.WithoutCancel(ctx)), context.Canceled)
}

type gatewayCooldownTestRepo struct {
	AccountRepository
	account    *Account
	clearCalls int
}

func (r *gatewayCooldownTestRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func (r *gatewayCooldownTestRepo) Update(_ context.Context, account *Account) error {
	account.UpdatedAt = account.UpdatedAt.Add(time.Second)
	r.account = account
	return nil
}

func (r *gatewayCooldownTestRepo) SetGatewayAccountCooldown(_ context.Context, id int64, revision, until time.Time, reason string) error {
	if id == r.account.ID && revision.Equal(r.account.UpdatedAt) {
		r.account.TempUnschedulableUntil = &until
		r.account.TempUnschedulableReason = reason
	}
	return nil
}

func (r *gatewayCooldownTestRepo) SetGatewayModelCooldown(_ context.Context, id int64, revision time.Time, model string, until time.Time, reason string) error {
	if id == r.account.ID && revision.Equal(r.account.UpdatedAt) {
		r.account.Extra = map[string]any{"model_rate_limits": map[string]any{
			model: map[string]any{"rate_limit_reset_at": until.UTC().Format(time.RFC3339), "reason": reason},
		}}
	}
	return nil
}

func (r *gatewayCooldownTestRepo) UpdateWithAccountBillingSettings(ctx context.Context, account *Account, settings AccountBillingSettingsUpdate) error {
	if settings.ClearGatewayCredentialCooldowns {
		r.clearCalls++
		if isGatewayAccountCooldown(r.account.TempUnschedulableReason) {
			r.account.TempUnschedulableUntil = nil
			r.account.TempUnschedulableReason = ""
		}
	}
	return r.Update(ctx, account)
}

func TestGatewayProviderCooldownExpiresAndCredentialEditRecoversAccount(t *testing.T) {
	ctx := context.Background()
	account := &Account{
		ID: 8, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive,
		Schedulable: true, UpdatedAt: time.Now(),
		Credentials: map[string]any{"api_key": "first-mock-key", "base_url": "https://provider.example", "pool_mode": true},
	}
	repo := &gatewayCooldownTestRepo{account: account}
	limiter := &RateLimitService{accountRepo: repo}
	modelBody := []byte(`{"error":{"code":"model_not_found","message":"Model not found"}}`)
	limiter.handleGatewayProviderRejection(ctx, account, "claude-model-a", http.StatusNotFound, modelBody, GatewayFailureReasonUpstreamModel)
	require.False(t, account.IsSchedulableForModelWithContext(ctx, "claude-model-a"))
	require.True(t, account.IsSchedulableForModelWithContext(ctx, "claude-model-b"))
	limits, ok := account.Extra["model_rate_limits"].(map[string]any)
	require.True(t, ok)
	modelLimit, ok := limits["claude-model-a"].(map[string]any)
	require.True(t, ok)
	modelLimit["rate_limit_reset_at"] = time.Now().Add(-time.Second).UTC().Format(time.RFC3339)
	require.True(t, account.IsSchedulableForModelWithContext(ctx, "claude-model-a"))

	balanceBody := []byte(`{"error":{"message":"insufficient balance"}}`)
	limiter.handleGatewayProviderRejection(ctx, account, "claude-model-a", http.StatusForbidden, balanceBody, GatewayFailureReasonUpstreamBalance)
	require.False(t, account.IsSchedulable())
	require.WithinDuration(t, time.Now().Add(gatewayBalanceCooldown), *account.TempUnschedulableUntil, time.Second)
	staleAccount := *account
	admin := &adminServiceImpl{accountRepo: repo}
	updated, err := admin.UpdateAccount(ctx, account.ID, &UpdateAccountInput{Name: "display name changed"})
	require.NoError(t, err)
	require.False(t, updated.IsSchedulable(), "display edits preserve a valid cooldown")
	require.Zero(t, repo.clearCalls)
	updated, err = admin.UpdateAccount(ctx, account.ID, &UpdateAccountInput{
		Credentials: map[string]any{"api_key": "rotated-mock-key", "base_url": "https://provider.example", "pool_mode": true},
	})
	require.NoError(t, err)
	require.True(t, updated.IsSchedulable())
	require.Equal(t, 1, repo.clearCalls)
	limiter.handleGatewayProviderRejection(ctx, &staleAccount, "claude-model-a", http.StatusForbidden, balanceBody, GatewayFailureReasonUpstreamBalance)
	require.True(t, updated.IsSchedulable(), "a response from the rotated credential cannot put the new credential back on cooldown")

	dispatched := *updated
	updated.UpdatedAt = updated.UpdatedAt.Add(time.Second) // Database last_used changed, Redis credentials stayed valid.
	limiter.handleGatewayProviderRejection(ctx, &dispatched, "claude-model-a", http.StatusForbidden, balanceBody, GatewayFailureReasonUpstreamBalance)
	require.False(t, updated.IsSchedulable(), "last-used drift alone must not suppress the cooldown")
	past := time.Now().Add(-time.Second)
	updated.TempUnschedulableUntil = &past
	require.True(t, updated.IsSchedulable())
}

func TestGatewayProviderFingerprintIgnoresKeysAndCredentialURLFields(t *testing.T) {
	account := &Account{Type: AccountTypeAPIKey, Platform: PlatformAnthropic, Credentials: map[string]any{
		"api_key": "first-mock-key", "base_url": "https://name:secret@provider.example:443/relay/?key=first-mock-key",
	}}
	fingerprint := gatewayProviderFingerprint(account)
	require.Len(t, fingerprint, 24)
	account.Credentials["api_key"] = "second-mock-key"
	account.Credentials["base_url"] = "https://provider.example/relay?key=second-mock-key"
	require.Equal(t, fingerprint, gatewayProviderFingerprint(account))
	account.Credentials["base_url"] = "https://provider.example/another-tenant"
	require.NotEqual(t, fingerprint, gatewayProviderFingerprint(account))
}

func TestFlatBalanceRejectionPreemptsPoolMode(t *testing.T) {
	account := &Account{ID: 123, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, UpdatedAt: time.Now(), Credentials: map[string]any{"pool_mode": true}}
	repo := &gatewayCooldownTestRepo{account: account}
	svc := &OpenAIGatewayService{accountRepo: repo, rateLimitService: &RateLimitService{accountRepo: repo}}
	body := []byte(`{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}`)
	require.True(t, account.IsPoolModeRetryableStatus(403))
	disable := svc.handleOpenAIAccountUpstreamError(context.Background(), account, 403, nil, body, "model")
	failure := svc.newOpenAIAccountFailoverError(account, 403, nil, body, "Insufficient account balance", disable, true)
	require.Equal(t, GatewayFailureReasonUpstreamBalance, failure.Reason)
	require.True(t, failure.ShouldRetryNextAccount())
	require.False(t, failure.RetryableOnSameAccount)
	require.True(t, disable)
	require.NotNil(t, account.TempUnschedulableUntil)
	require.WithinDuration(t, time.Now().Add(gatewayBalanceCooldown), *account.TempUnschedulableUntil, time.Second)
	for _, bad := range []string{
		`{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance","input":"echo"}`,
		`{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance","type":"success"}`,
		`{"code":"INSUFFICIENT_BALANCE","message":"User quota exceeded"}`,
		`{"code":"USER_QUOTA_EXCEEDED","message":"Insufficient account balance"}`,
		`{"message":"Insufficient account balance"}`,
		`{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance","code":"invalid_request"}`,
	} {
		require.Empty(t, classifyGatewayUpstreamRejection(403, []byte(bad)), bad)
	}
	require.Empty(t, classifyGatewayUpstreamRejection(200, body))
}
