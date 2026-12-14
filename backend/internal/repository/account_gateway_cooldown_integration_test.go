//go:build integration

package repository

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (s *AccountRepoSuite) TestGatewayProviderCooldownsRecoverWithoutChangingOtherRuntimeState() {
	account := mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "provider-first", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "mock-key-1", "base_url": "https://provider.example"},
	})
	peer := mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "provider-peer", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "mock-key-2", "base_url": "https://provider.example"},
	})
	s.repo.schedulerCache = &schedulerCacheRecorder{}

	until := time.Now().Add(15 * time.Minute).UTC().Truncate(time.Second)
	s.Require().NoError(s.repo.SetModelRateLimit(s.ctx, account.ID, "claude-original", until, "manual"))
	initial, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.repo.SetGatewayModelCooldown(s.ctx, account.ID, initial.UpdatedAt, "claude-unavailable", until,
		string(service.GatewayFailureReasonUpstreamModel)))
	withModelBlock, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.True(withModelBlock.IsSchedulableForModelWithContext(s.ctx, "claude-healthy"))
	s.False(withModelBlock.IsSchedulableForModelWithContext(s.ctx, "claude-unavailable"))

	balanceReason := service.BuildTempUnschedReasonPayload(string(service.GatewayFailureReasonUpstreamBalance), "upstream account balance exhausted")
	s.Require().NoError(s.repo.SetGatewayAccountCooldown(s.ctx, account.ID, withModelBlock.UpdatedAt, until, balanceReason))
	withAccountBlock, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Equal(balanceReason, withAccountBlock.TempUnschedulableReason)
	s.False(withAccountBlock.IsSchedulableForModelWithContext(s.ctx, "claude-healthy"))

	// Credential, cooldown, and outbox updates share the enclosing transaction.
	_, err = s.repo.sql.ExecContext(s.ctx, "SAVEPOINT gateway_cooldown_recovery")
	s.Require().NoError(err)
	withAccountBlock.Credentials["api_key"] = "mock-key-rotated"
	edit := service.AccountBillingSettingsUpdate{ClearGatewayCredentialCooldowns: true}
	s.Require().NoError(s.repo.UpdateWithAccountBillingSettings(s.ctx, withAccountBlock, edit))
	_, err = s.repo.sql.ExecContext(s.ctx, "ROLLBACK TO SAVEPOINT gateway_cooldown_recovery")
	s.Require().NoError(err)
	stillBlocked, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.NotNil(stillBlocked.TempUnschedulableUntil)
	s.Equal("mock-key-1", stillBlocked.GetCredential("api_key"))
	s.False(stillBlocked.IsSchedulableForModelWithContext(s.ctx, "claude-unavailable"))

	stillBlocked.Credentials["api_key"] = "mock-key-rotated"
	s.Require().NoError(s.repo.UpdateWithAccountBillingSettings(s.ctx, stillBlocked, edit))
	s.Nil(stillBlocked.TempUnschedulableUntil)
	s.Empty(stillBlocked.TempUnschedulableReason)
	s.Require().NoError(s.repo.SetGatewayAccountCooldown(s.ctx, account.ID, initial.UpdatedAt, until, balanceReason))
	recovered, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Nil(recovered.TempUnschedulableUntil)
	s.True(recovered.IsSchedulableForModelWithContext(s.ctx, "claude-unavailable"))
	s.False(recovered.IsSchedulableForModelWithContext(s.ctx, "claude-original"))
	s.Equal("mock-key-rotated", recovered.GetCredential("api_key"))
	schedulerAccount, err := s.repo.schedulerCache.GetAccount(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().NotNil(schedulerAccount)
	s.True(schedulerAccount.IsSchedulableForModelWithContext(s.ctx, "claude-unavailable"))

	sameProviderDifferentCredential, err := s.repo.GetByID(s.ctx, peer.ID)
	s.Require().NoError(err)
	s.True(sameProviderDifferentCredential.IsSchedulableForModelWithContext(s.ctx, "claude-unavailable"))

	s.Require().NoError(s.repo.SetTempUnschedulable(s.ctx, account.ID, until, "manual pause"))
	manuallyPaused, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	manuallyPaused.Credentials["api_key"] = "mock-key-rotated-again"
	s.Require().NoError(s.repo.UpdateWithAccountBillingSettings(s.ctx, manuallyPaused, edit))
	s.Equal("manual pause", manuallyPaused.TempUnschedulableReason)
	s.NotNil(manuallyPaused.TempUnschedulableUntil)
	stillPaused, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Equal("manual pause", stillPaused.TempUnschedulableReason)
	s.False(stillPaused.IsSchedulable())
}

func (s *AccountRepoSuite) TestGatewayModelCatalogVerificationRecoveryCAS() {
	account := mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "catalog-verify", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "mock-key", "base_url": "https://provider.example"},
	})
	until := time.Now().Add(5 * time.Minute).UTC()
	s.Require().NoError(s.repo.SetModelRateLimit(s.ctx, account.ID, "manual-model", until, "manual"))
	initial, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	gatewayReason := string(service.GatewayFailureReasonUpstreamModel)
	s.Require().NoError(s.repo.SetGatewayModelCooldown(s.ctx, account.ID, initial.UpdatedAt, "verified-model", until, gatewayReason))
	withCooldown, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.False(withCooldown.IsSchedulableForModelWithContext(s.ctx, "verified-model"))

	checked := time.Now().UTC().Add(35 * time.Second)
	candidates, err := s.repo.ListGatewayModelCatalogRecoveryCandidates(s.ctx, checked, 30*time.Second, time.Minute, 2)
	s.Require().NoError(err)
	s.Equal([]int64{account.ID}, candidates)
	observation := service.GatewayModelCatalogObservation{
		Identity: "mock-revision", State: "verified", CheckedAt: checked.Format(time.RFC3339),
		RecoveredModels: []string{"verified-model"}, LastRecovered: map[string]time.Time{"verified-model": checked},
	}
	recovered, err := s.repo.CommitGatewayModelCatalogVerification(s.ctx, initial, observation)
	s.Require().NoError(err)
	s.False(recovered)

	nonGateway := observation
	nonGateway.RecoveredModels = []string{"manual-model"}
	recovered, err = s.repo.CommitGatewayModelCatalogVerification(s.ctx, withCooldown, nonGateway)
	s.Require().NoError(err)
	s.False(recovered)

	s.Require().NoError(s.repo.SetGatewayModelCooldown(s.ctx, account.ID, withCooldown.UpdatedAt, "unverified-model", until, gatewayReason))
	latest, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	outboxSize := func() int {
		var count int
		s.Require().NoError(scanSingleRow(s.ctx, s.repo.sql,
			"SELECT COUNT(*) FROM scheduler_outbox WHERE account_id = $1 AND event_type = $2",
			[]any{account.ID, service.SchedulerOutboxEventAccountChanged}, &count))
		return count
	}
	before := outboxSize()
	_, err = s.repo.sql.ExecContext(s.ctx, "SAVEPOINT gateway_catalog_recovery")
	s.Require().NoError(err)
	recovered, err = s.repo.CommitGatewayModelCatalogVerification(s.ctx, latest, observation)
	s.Require().NoError(err)
	s.True(recovered)
	s.Equal(before+1, outboxSize())
	_, err = s.repo.sql.ExecContext(s.ctx, "ROLLBACK TO SAVEPOINT gateway_catalog_recovery")
	s.Require().NoError(err)
	rolledBack, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.False(rolledBack.IsSchedulableForModelWithContext(s.ctx, "verified-model"))
	s.NotContains(rolledBack.Extra, service.GatewayModelCatalogVerificationExtraKey)
	s.Equal(before, outboxSize())

	recovered, err = s.repo.CommitGatewayModelCatalogVerification(s.ctx, latest, observation)
	s.Require().NoError(err)
	s.True(recovered)
	latest.Extra[service.GatewayModelCatalogVerificationExtraKey] = map[string]any{"identity": "untrusted-form-value"}
	s.Require().NoError(s.repo.UpdateWithAccountBillingSettings(s.ctx, latest, service.AccountBillingSettingsUpdate{SetName: true}))
	cleared, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.True(cleared.IsSchedulableForModelWithContext(s.ctx, "verified-model"), "stale form save must not reintroduce a recovered cooldown")
	s.False(cleared.IsSchedulableForModelWithContext(s.ctx, "manual-model"))
	s.False(cleared.IsSchedulableForModelWithContext(s.ctx, "unverified-model"))
	s.Require().NoError(s.repo.SetGatewayModelCooldown(s.ctx, account.ID, cleared.UpdatedAt, "verified-model", until, gatewayReason))
	recreated, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.False(recreated.IsSchedulableForModelWithContext(s.ctx, "verified-model"))
	current, ok := recreated.Extra[service.GatewayModelCatalogVerificationExtraKey].(map[string]any)
	s.Require().True(ok)
	s.Equal("mock-revision", current["identity"], "account form state cannot override server-owned recovery history")
	history, ok := current["last_recovered"].(map[string]any)
	s.Require().True(ok)
	s.Contains(history, "verified-model")
	candidates, err = s.repo.ListGatewayModelCatalogRecoveryCandidates(s.ctx, checked, 30*time.Second, time.Minute, 2)
	s.Require().NoError(err)
	s.Empty(candidates, "a recently checked account is rate-limited even after a new rejection")
}

func (s *AccountRepoSuite) TestGatewayModelCatalogVerificationRejectsChangedProxy() {
	proxy := mustCreateProxy(s.T(), s.client, &service.Proxy{
		Name: "catalog-route", Protocol: "http", Host: "proxy.example", Port: 3128, Status: service.StatusActive,
	})
	account := mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "catalog-proxy", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, ProxyID: &proxy.ID,
		Credentials: map[string]any{"api_key": "mock-key"},
	})
	initial, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	until := time.Now().Add(5 * time.Minute).UTC()
	s.Require().NoError(s.repo.SetGatewayModelCooldown(s.ctx, account.ID, initial.UpdatedAt, "gpt-mapped", until,
		string(service.GatewayFailureReasonUpstreamModel)))
	snapshot, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().NotNil(snapshot.Proxy)
	s.False(snapshot.IsSchedulableForModelWithContext(s.ctx, "gpt-mapped"))
	updated := snapshot.Proxy.UpdatedAt.Add(time.Minute)
	_, err = s.client.Proxy.UpdateOneID(proxy.ID).SetUpdatedAt(updated).SetHost("other-proxy.example").Save(s.ctx)
	s.Require().NoError(err)
	observation := service.GatewayModelCatalogObservation{
		Identity: "mock-revision", State: "verified", CheckedAt: time.Now().UTC().Format(time.RFC3339),
		RecoveredModels: []string{"gpt-mapped"},
	}
	cleared, err := s.repo.CommitGatewayModelCatalogVerification(s.ctx, snapshot, observation)
	s.Require().NoError(err)
	s.False(cleared)
	latest, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Equal(snapshot.UpdatedAt, latest.UpdatedAt, "editing an attached proxy does not change the account revision")
	s.False(latest.IsSchedulableForModelWithContext(s.ctx, "gpt-mapped"))
	s.NotContains(latest.Extra, service.GatewayModelCatalogVerificationExtraKey)
	cleared, err = s.repo.CommitGatewayModelCatalogVerification(s.ctx, latest, observation)
	s.Require().NoError(err)
	s.True(cleared)
}
