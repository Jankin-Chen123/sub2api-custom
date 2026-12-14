package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGatewayModelCooldownUsesEachGroupsOutboundChannelAlias(t *testing.T) {
	const alias = "public-claude"
	const unavailable = "claude-haiku-unavailable"
	const available = "claude-haiku-available"
	groupA, groupB := int64(10), int64(20)
	cache := newEmptyChannelCache()
	channel := &Channel{ID: 1, Status: StatusActive}
	for _, id := range []int64{groupA, groupB} {
		cache.channelByGroupID[id] = channel
		cache.groupPlatform[id] = PlatformAnthropic
	}
	cache.mappingByGroupModel[channelModelKey{groupA, PlatformAnthropic, alias}] = "provider-haiku"
	cache.mappingByGroupModel[channelModelKey{groupB, PlatformAnthropic, alias}] = available
	cache.loadedAt = time.Now()
	channels := &ChannelService{}
	channels.cache.Store(cache)
	gateway := &GatewayService{channelService: channels}

	account := &Account{
		ID: 88, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"model_mapping": map[string]any{"provider-haiku": unavailable}},
		Extra: map[string]any{modelRateLimitsKey: map[string]any{
			unavailable: map[string]any{
				"rate_limit_reset_at": time.Now().Add(time.Minute).UTC().Format(time.RFC3339),
				"reason":              string(GatewayFailureReasonUpstreamModel),
			},
		}},
	}
	ctx := context.Background()
	require.False(t, gateway.isAccountSchedulableForModelSelection(ctx, &groupA, account, alias))
	require.True(t, gateway.isAccountSchedulableForModelSelection(ctx, &groupB, account, alias))
	require.True(t, gateway.isAccountSchedulableForModelSelection(ctx, &groupA, account, "different-claude"))
}
