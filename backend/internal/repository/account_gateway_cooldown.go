package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// SetGatewayAccountCooldown leaves existing pauses intact and ignores a
// rejection from a snapshot older than the account's latest edit or recovery.
func (r *accountRepository) SetGatewayAccountCooldown(ctx context.Context, id int64, revision time.Time, until time.Time, reason string) error {
	return r.applyGatewayCooldown(ctx, id, `
		WITH changed AS (
			UPDATE accounts
			SET temp_unschedulable_until = $3, temp_unschedulable_reason = $4,
				updated_at = GREATEST(updated_at + interval '1 microsecond', clock_timestamp())
			WHERE id = $1 AND deleted_at IS NULL AND updated_at = $2
				AND (temp_unschedulable_until IS NULL OR temp_unschedulable_until <= NOW())
			RETURNING id
		)
		INSERT INTO scheduler_outbox (event_type, account_id)
		SELECT $5, id FROM changed
	`, id, revision, until, reason, service.SchedulerOutboxEventAccountChanged)
}

// SetGatewayModelCooldown accepts a failure only for the selected account
// revision. The caller has already confirmed the selected model has no active
// cooldown. A concurrent write changes the revision and wins the race.
func (r *accountRepository) SetGatewayModelCooldown(ctx context.Context, id int64, revision time.Time, model string, until time.Time, reason string) error {
	payload, err := json.Marshal(map[string]string{
		"rate_limited_at":     time.Now().UTC().Format(time.RFC3339),
		"rate_limit_reset_at": until.UTC().Format(time.RFC3339),
		"reason":              reason,
	})
	if err != nil {
		return err
	}
	return r.applyGatewayCooldown(ctx, id, `
		WITH changed AS (
			UPDATE accounts
			SET extra = jsonb_set(
				jsonb_set(COALESCE(extra, '{}'::jsonb), '{model_rate_limits}', COALESCE(extra->'model_rate_limits', '{}'::jsonb), true),
				ARRAY['model_rate_limits', $3], $4::jsonb, true
			), updated_at = GREATEST(updated_at + interval '1 microsecond', clock_timestamp())
			WHERE id = $1 AND deleted_at IS NULL AND updated_at = $2
			RETURNING id
		)
		INSERT INTO scheduler_outbox (event_type, account_id)
		SELECT $5, id FROM changed
	`, id, revision, model, payload, service.SchedulerOutboxEventAccountChanged)
}

// clearGatewayCredentialCooldowns runs with the account row locked by the
// credentials update. The caller saves the returned limits and commits them,
// the account-level pause and the scheduler outbox with the edited credentials.
func clearGatewayCredentialCooldowns(ctx context.Context, q sqlQueryer, id int64) (map[string]any, error) {
	var stored []byte
	err := scanSingleRow(ctx, q, `
		UPDATE accounts
		SET temp_unschedulable_until = CASE WHEN starts_with(temp_unschedulable_reason, $2) OR starts_with(temp_unschedulable_reason, $3)
				THEN NULL ELSE temp_unschedulable_until END,
			temp_unschedulable_reason = CASE WHEN starts_with(temp_unschedulable_reason, $2) OR starts_with(temp_unschedulable_reason, $3)
				THEN NULL ELSE temp_unschedulable_reason END
		WHERE id = $1 AND deleted_at IS NULL
		RETURNING extra->'model_rate_limits'
	`, []any{id, `{"source":"` + string(service.GatewayFailureReasonUpstreamBalance) + `",`,
		`{"source":"` + string(service.GatewayFailureReasonUpstreamKey) + `",`}, &stored)
	if err != nil {
		return nil, err
	}
	value, _, err := decodeAccountExtraJSON(stored)
	if err != nil {
		return nil, err
	}
	limits, _ := value.(map[string]any)
	for model, item := range limits {
		limit, _ := item.(map[string]any)
		if limit["reason"] == string(service.GatewayFailureReasonUpstreamModel) {
			delete(limits, model)
		}
	}
	return limits, nil
}

func (r *accountRepository) applyGatewayCooldown(ctx context.Context, id int64, query string, args ...any) error {
	result, err := r.sql.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected > 0 {
		r.syncSchedulerAccountSnapshotDetached(ctx, id)
	}
	return err
}
