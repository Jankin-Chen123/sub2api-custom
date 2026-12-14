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
