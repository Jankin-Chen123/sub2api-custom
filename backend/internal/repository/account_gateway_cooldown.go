package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func stripGatewayModelCatalogVerification(extra map[string]any) map[string]any {
	if _, exists := extra[service.GatewayModelCatalogVerificationExtraKey]; !exists {
		return extra
	}
	stripped := copyJSONMap(extra)
	delete(stripped, service.GatewayModelCatalogVerificationExtraKey)
	return stripped
}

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

// CommitGatewayModelCatalogVerification discards observations that raced with
// account edits or a new model failure. A recovery and the scheduler event are
// published in the same statement, and only matching gateway cooldowns are removed.
func (r *accountRepository) CommitGatewayModelCatalogVerification(ctx context.Context, account *service.Account, observation service.GatewayModelCatalogObservation) (bool, error) {
	payload, err := json.Marshal(observation)
	if err != nil {
		return false, err
	}
	var proxyRevision *time.Time
	if account.Proxy != nil {
		proxyRevision = &account.Proxy.UpdatedAt
	}
	if len(observation.RecoveredModels) == 0 {
		result, err := r.sql.ExecContext(ctx, `
			UPDATE accounts AS a
			SET extra = jsonb_set(COALESCE(a.extra, '{}'::jsonb), ARRAY[$3::text], $4::jsonb, true),
				updated_at = GREATEST(a.updated_at + interval '1 microsecond', clock_timestamp())
			WHERE a.id = $1 AND a.deleted_at IS NULL AND a.updated_at = $2
				AND (a.proxy_id IS NULL OR EXISTS (
					SELECT 1 FROM proxies AS p WHERE p.id = a.proxy_id AND p.deleted_at IS NULL AND p.updated_at = $5
					FOR SHARE
				))
		`, account.ID, account.UpdatedAt, service.GatewayModelCatalogVerificationExtraKey, payload, proxyRevision)
		if err != nil {
			return false, err
		}
		affected, err := result.RowsAffected()
		return affected > 0, err
	}

	result, err := r.sql.ExecContext(ctx, `
		WITH changed AS (
			UPDATE accounts AS a
			SET extra = jsonb_set(
				jsonb_set(a.extra, '{model_rate_limits}', COALESCE((
					SELECT jsonb_object_agg(model, entry)
					FROM jsonb_each(a.extra->'model_rate_limits') AS status(model, entry)
					WHERE model <> ALL($5::text[]) OR entry->>'reason' IS DISTINCT FROM $6
				), '{}'::jsonb), true),
				ARRAY[$3::text], $4::jsonb, true),
				updated_at = GREATEST(a.updated_at + interval '1 microsecond', clock_timestamp())
			WHERE a.id = $1 AND a.deleted_at IS NULL AND a.updated_at = $2
				AND (a.proxy_id IS NULL OR EXISTS (
					SELECT 1 FROM proxies AS p WHERE p.id = a.proxy_id AND p.deleted_at IS NULL AND p.updated_at = $8
					FOR SHARE
				))
				AND jsonb_typeof(a.extra->'model_rate_limits') = 'object'
				AND NOT EXISTS (
					SELECT 1 FROM unnest($5::text[]) AS target(model)
					WHERE a.extra->'model_rate_limits'->(target.model)->>'reason' IS DISTINCT FROM $6
				)
			RETURNING a.id
		)
		INSERT INTO scheduler_outbox (event_type, account_id)
		SELECT $7, id FROM changed
	`, account.ID, account.UpdatedAt, service.GatewayModelCatalogVerificationExtraKey, payload, pq.Array(observation.RecoveredModels),
		string(service.GatewayFailureReasonUpstreamModel), service.SchedulerOutboxEventAccountChanged, proxyRevision)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected > 0 {
		r.syncSchedulerAccountSnapshotDetached(ctx, account.ID)
	}
	return affected > 0, err
}

// ListGatewayModelCatalogRecoveryCandidates selects only recent model failures
// on live native API-key accounts. Gateway-written timestamps are UTC RFC3339
// with whole seconds, so canonical values sort in chronological order.
func (r *accountRepository) ListGatewayModelCatalogRecoveryCandidates(ctx context.Context, now time.Time, age, checkInterval time.Duration, limit int) ([]int64, error) {
	rows, err := r.sql.QueryContext(ctx, `
		SELECT a.id
		FROM accounts AS a
		WHERE a.deleted_at IS NULL AND a.status = 'active' AND a.schedulable
			AND a.type = 'apikey' AND a.platform IN ('anthropic', 'openai')
			AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until <= $1)
			AND (a.rate_limit_reset_at IS NULL OR a.rate_limit_reset_at <= $1)
			AND (a.overload_until IS NULL OR a.overload_until <= $1)
			AND (NOT a.auto_pause_on_expired OR a.expires_at IS NULL OR a.expires_at > $1)
			AND COALESCE(a.extra->($4::text)->>'checked_at', '') <= $5
			AND EXISTS (
				SELECT 1 FROM jsonb_each(CASE WHEN jsonb_typeof(a.extra->'model_rate_limits') = 'object'
					THEN a.extra->'model_rate_limits' ELSE '{}'::jsonb END) AS status(model, entry)
				WHERE entry->>'reason' = $6
					AND entry->>'rate_limit_reset_at' > $2
					AND entry->>'rate_limited_at' <= $3
			)
		ORDER BY COALESCE(a.extra->($4::text)->>'checked_at', ''), a.id
		LIMIT $7
	`, now, now.UTC().Format(time.RFC3339), now.Add(-age).UTC().Format(time.RFC3339),
		service.GatewayModelCatalogVerificationExtraKey, now.Add(-checkInterval).UTC().Format(time.RFC3339),
		string(service.GatewayFailureReasonUpstreamModel), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := make([]int64, 0, limit)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
