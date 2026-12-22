package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

var errCyPrice = errors.New("cangyuan_price_failed")

type cySavedRoutes struct {
	Signature [32]byte
	Selected  map[string][]string
	Updated   time.Time
	Next      time.Time
	Failure   string
	Changes   []string
}

func cySnapshotKey(id int64) string { return "cangyuan_route_snapshot_" + strconv.FormatInt(id, 10) }
func (s *cyRouteSync) persist(ctx context.Context, id int64, snap cyRouteSnapshot) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	raw, err := json.Marshal(cySavedRoutes{snap.signature, snap.selected, snap.updated, snap.next, snap.failure, snap.changes})
	if err != nil || s.repo.Set(ctx, cySnapshotKey(id), string(raw)) != nil {
		slog.Warn("Could not persist daily image routing snapshot", "account_id", id)
	}
}
func (s *cyRouteSync) restore(ctx context.Context, id int64, sig [32]byte) (cyRouteSnapshot, bool) {
	var v cySavedRoutes
	raw, err := s.repo.GetValue(ctx, cySnapshotKey(id))
	if err != nil || json.Unmarshal([]byte(raw), &v) != nil || v.Signature != sig || (v.Selected == nil && v.Failure == "") {
		return cyRouteSnapshot{}, false
	}
	return cyRouteSnapshot{signature: sig, selected: v.Selected, updated: v.Updated, next: v.Next, failure: v.Failure, changes: v.Changes}, true
}

func cyRouteChanges(before, after map[string][]string) []string {
	if before == nil {
		return nil
	}
	var out []string
	for m, old := range before {
		if next := after[m]; !slices.Equal(old, next) {
			out = append(out, fmt.Sprintf("%s  %s → %s", m, strings.Join(old, ", "), strings.Join(next, ", ")))
		}
	}
	for m, codes := range after {
		if _, ok := before[m]; !ok {
			out = append(out, m+"  + "+strings.Join(codes, ", "))
		}
	}
	slices.Sort(out)
	return out
}

func (s *cyRouteSync) nextDelay() time.Duration {
	now := time.Now()
	delay := cySyncPeriod
	earlier := func(t time.Time) {
		if t.After(now) && t.Sub(now) < delay {
			delay = t.Sub(now)
		}
	}
	s.mu.RLock()
	for _, snap := range s.cache {
		earlier(snap.next)
	}
	s.mu.RUnlock()
	s.prices.mu.RLock()
	earlier(s.prices.until)
	s.prices.mu.RUnlock()
	return delay
}

func (s *SettingService) cyPrices() *cyCatalogCache {
	if s != nil && s.cyRoutes != nil {
		return &s.cyRoutes.prices
	}
	return &cyPublicCatalog
}

const cySavedPriceKey = "cangyuan_image_price_snapshot"

type cySavedPrices struct {
	Until  time.Time
	Failed bool
	Feed   json.RawMessage
}

// A failed check changes the next check time, never the last usable feed.
// Persist the raw listings because the public model DTO omits purchase prices.
func (c *cyCatalogCache) stale() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.failed && len(c.models) > 0
}

func (c *cyCatalogCache) refresh(force bool) ([]CangyuanModel, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c.mu.RLock()
	data := cySavedPrices{Until: c.until, Failed: c.failed, Feed: c.feed}
	models := c.models
	c.mu.RUnlock()
	var restoreErr error
	if data.Until.IsZero() && c.repo != nil {
		var saved cySavedPrices
		raw, e := c.repo.GetValue(ctx, cySavedPriceKey)
		if e != nil && !errors.Is(e, ErrSettingNotFound) {
			restoreErr = e
		}
		if e == nil && json.Unmarshal([]byte(raw), &saved) == nil {
			if restored, e := parseCangyuanCatalog(saved.Feed); e == nil {
				data, models = saved, restored
			} else if saved.Failed && len(models) == 0 {
				data = saved
			}
		}
	}
	if force || !time.Now().Before(data.Until) {
		client := c.client
		if client == nil {
			client = &http.Client{Timeout: 6 * time.Second, Transport: cyOfficialTransport, CheckRedirect: cyNoRedirect}
		}
		raw, err := fetchCangyuanPriceFeed(client)
		var next []CangyuanModel
		var feed json.RawMessage
		if err == nil {
			next, err = parseCangyuanCatalog(raw)
		}
		if err == nil {
			var input struct {
				Success bool               `json:"success"`
				Data    []cyPriceFeedEntry `json:"data"`
			}
			if err = json.Unmarshal(raw, &input); err == nil {
				input.Data = slices.DeleteFunc(input.Data, func(row cyPriceFeedEntry) bool { return !isCangyuanBaseModel(row.Model) || len(row.Listings) == 0 })
				feed, err = json.Marshal(input)
			}
		}
		data.Until = time.Now().Add(cySyncPeriod)
		data.Failed = err != nil
		if err == nil {
			data.Feed, models = feed, next
		} else if restoreErr != nil {
			// A transient read failure must not replace an unseen snapshot or
			// suppress recovery for an entire day.
			return nil, errCyPrice
		} else {
			slog.Warn("Cangyuan price refresh failed", "using_saved_catalog", len(models) > 0)
		}
		if c.repo != nil {
			encoded, e := json.Marshal(data)
			if e != nil || c.repo.Set(ctx, cySavedPriceKey, string(encoded)) != nil {
				slog.Warn("Could not persist daily image price snapshot")
			}
		}
	}
	c.mu.Lock()
	c.models, c.feed, c.until, c.failed = models, data.Feed, data.Until, data.Failed
	c.mu.Unlock()
	if len(models) == 0 {
		return nil, errCyPrice
	}
	return models, nil
}
