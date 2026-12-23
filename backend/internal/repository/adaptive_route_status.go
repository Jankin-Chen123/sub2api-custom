package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// A request may have multiple error log entries. Count its final outcome once
// per account and route. Never load bodies, API keys, or raw error messages.
const adaptiveRouteSQL = `
WITH events AS (
 SELECT account_id, COALESCE(group_id,0) AS gid,
   COALESCE(NULLIF(requested_model,''),model,'') AS requested, COALESCE(upstream_model,'') AS upstream,
   COALESCE(inbound_endpoint,'') AS endpoint, created_at, id,
   COALESCE(NULLIF(request_id,''),'usage:'||id::text) AS rid, false AS failed
 FROM usage_logs
 WHERE created_at >= $1 AND created_at <= $2 AND account_id > 0
 AND COALESCE(request_type,0) NOT IN (4,6)
 AND (input_tokens>0 OR output_tokens>0 OR cache_read_tokens>0 OR cache_creation_tokens>0 OR actual_cost>0)
 UNION ALL
 SELECT account_id, COALESCE(group_id,0), COALESCE(NULLIF(requested_model,''),model,''),
   COALESCE(upstream_model,''), COALESCE(inbound_endpoint,''), created_at, id,
   COALESCE(NULLIF(request_id,''),'error:'||id::text), true
 FROM ops_error_logs
 WHERE created_at >= $1 AND created_at <= $2 AND account_id > 0 AND NOT is_count_tokens
 AND status_code >= 400 AND status_code NOT IN (400,413,422,499)
 AND COALESCE(error_owner,'') <> 'client' AND COALESCE(error_type,'') NOT IN ('cyber_policy','client_cancelled','client_canceled')
 AND (error_owner='provider' OR upstream_status_code IS NOT NULL OR error_phase IN ('network','account_auth'))
 AND COALESCE(NULLIF(upstream_status_code,0),status_code) NOT IN (400,413,422,499)
), dedup AS (
 SELECT DISTINCT ON (account_id,gid,requested,endpoint,rid) *
 FROM events WHERE requested <> '' AND endpoint NOT LIKE '%/count_tokens'
 ORDER BY account_id,gid,requested,endpoint,rid,created_at DESC,failed,id DESC
), ranked AS (
 SELECT *, row_number() OVER (PARTITION BY account_id,gid,requested,upstream,endpoint ORDER BY created_at DESC,id DESC) AS pos
 FROM dedup
)
SELECT account_id,gid,requested,upstream,endpoint,
 CASE WHEN COUNT(*) FILTER (WHERE failed) = 3 THEN 'failed'
      WHEN BOOL_OR(failed) THEN 'unstable' ELSE 'healthy' END, false, ''
 FROM ranked WHERE pos <= 3 GROUP BY 1,2,3,4,5
UNION ALL
SELECT account_id, group_id, model, '', '',
 CASE health_state WHEN 'unhealthy' THEN 'failed' WHEN 'degraded' THEN 'unstable' ELSE 'healthy' END, true, provider
 FROM channel_monitor_account_health_snapshots
 WHERE last_probe_at > $2 - interval '2 hours' AND last_probe_at <= $2 AND expires_at > $2 AND sample_count >= $3
 AND health_state IN ('healthy','degraded','unhealthy')`

func (r *opsRepository) AdaptiveRouteEvidence(ctx context.Context, since, now time.Time, minSamples int) ([]service.RouteEvidence, error) {
	rows, err := r.db.QueryContext(ctx, adaptiveRouteSQL, since, now, minSamples)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []service.RouteEvidence
	for rows.Next() {
		var e service.RouteEvidence
		if err := rows.Scan(&e.AccountID, &e.GroupID, &e.Requested, &e.Upstream, &e.Endpoint, &e.Health, &e.Probe, &e.Provider); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
