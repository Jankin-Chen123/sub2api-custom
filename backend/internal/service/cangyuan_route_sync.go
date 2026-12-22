package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const cySyncPeriod = 24 * time.Hour

type cyRouteSnapshot struct {
	signature [32]byte
	selected  map[string][]string
	updated   time.Time
	next      time.Time
	failure   string
	changes   []string
}

type cyRouteSync struct {
	repo     SettingRepository
	accounts AccountRepository
	cipher   SecretEncryptor
	client   cyRouteClient
	mu       sync.RWMutex
	cache    map[int64]cyRouteSnapshot
	flights  singleflight.Group
	prices   cyCatalogCache
	wake     chan struct{}
}

func newCyRouteSync(repo SettingRepository, accounts AccountRepository, cipher SecretEncryptor) *cyRouteSync {
	return &cyRouteSync{
		repo: repo, accounts: accounts, cipher: cipher,
		cache:  make(map[int64]cyRouteSnapshot),
		prices: cyCatalogCache{repo: repo}, wake: make(chan struct{}, 1),
		client: cyRouteClient{&http.Client{
			Timeout: 10 * time.Second, Transport: cyOfficialTransport, CheckRedirect: cyNoRedirect,
		}},
	}
}

func (s *OpenAIGatewayService) cyRoutes() *cyRouteSync {
	if s == nil || s.settingService == nil {
		return nil
	}
	return s.settingService.cyRoutes
}

func cyBindingKey(id int64) string { return "cangyuan_route_binding_" + strconv.FormatInt(id, 10) }

func cySupportedAccount(a *Account) bool {
	return a != nil && a.IsImageOnly() && a.IsOpenAIApiKey() && isOfficialCangyuanBaseURL(a.GetCredential("base_url")) && validateCangyuanImageOnlyCredentials(a.Credentials) == nil
}

func (s *cyRouteSync) bindings(ctx context.Context, accounts []Account) (map[string]string, error) {
	if s == nil {
		return nil, nil
	}
	keys := []string{}
	for i := range accounts {
		if cySupportedAccount(&accounts[i]) {
			keys = append(keys, cyBindingKey(accounts[i].ID))
		}
	}
	return s.repo.GetMultiple(ctx, keys)
}

func cySignature(raw string, a *Account) [32]byte {
	return sha256.Sum256([]byte(raw + "\x00" + a.GetCredential("api_key")))
}

func (s *cyRouteSync) cached(id int64) cyRouteSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cache[id]
}

func (s *cyRouteSync) publish(id int64, snap cyRouteSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cache[id] = snap
}

func (s *cyRouteSync) sync(ctx context.Context, a *Account, raw string, force bool) (cyRouteSnapshot, error) {
	sig := cySignature(raw, a)
	snap := s.cached(a.ID)
	if !force && snap.signature == sig && time.Now().Before(snap.next) {
		if snap.failure != "" {
			return snap, errCyRead
		}
		return snap, nil
	}
	id, key := a.ID, a.GetCredential("api_key")
	result := s.flights.DoChan(fmt.Sprintf("%d/%x", id, sig), func() (any, error) {
		// A cancelled browser request must not poison shared state.
		refresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
		defer cancel()
		prev := s.cached(id)
		if prev.signature != sig {
			if saved, ok := s.restore(refresh, id, sig); ok {
				prev = saved
				s.publish(id, prev)
			}
		}
		if !force && prev.signature == sig && time.Now().Before(prev.next) {
			if prev.failure != "" {
				return prev, errCyRead
			}
			return prev, nil
		}
		if prev.signature != sig {
			prev = cyRouteSnapshot{signature: sig}
		}
		var binding cyRouteBinding
		var selected map[string][]string
		err := errCyRead
		if json.Unmarshal([]byte(raw), &binding) == nil {
			if access, e := s.cipher.Decrypt(binding.Ciphertext); e == nil {
				selected, err = s.client.fetch(refresh, binding, access, key)
			}
		}
		now := time.Now()
		if err != nil {
			// Preserve the last success for diagnosis only. Never quote stale grants.
			prev.failure = err.Error()
			prev.next = now.Add(cySyncPeriod)
			s.persist(refresh, id, prev)
			s.publish(id, prev)
			slog.Warn("Cangyuan channel sync failed", "account_id", id, "reason", prev.failure)
			return prev, err
		}
		next := cyRouteSnapshot{signature: sig, selected: selected, updated: now, next: now.Add(cySyncPeriod)}
		next.changes = cyRouteChanges(prev.selected, selected)
		s.persist(refresh, id, next)
		s.publish(id, next)
		return next, nil
	})
	select {
	case <-ctx.Done():
		return cyRouteSnapshot{}, ctx.Err()
	case r := <-result:
		v, _ := r.Val.(cyRouteSnapshot)
		return v, r.Err
	}
}

// A busy bound account must not silently turn its group into a legacy group.
func (s *cyRouteSync) groupHasBinding(ctx context.Context, group *int64) (bool, error) {
	if s == nil || group == nil {
		return false, nil
	}
	accounts, err := s.accounts.ListByGroup(ctx, *group)
	if err != nil {
		return false, err
	}
	bindings, err := s.bindings(ctx, accounts)
	return len(bindings) > 0, err
}

func (s *cyRouteSync) forGroup(ctx context.Context, accounts []Account, models []CangyuanModel) ([]CangyuanModel, error) {
	return s.catalogForAccounts(ctx, accounts, models, nil)
}

func (s *cyRouteSync) catalogForAccounts(ctx context.Context, accounts []Account, models []CangyuanModel, group *int64) ([]CangyuanModel, error) {
	bindings, err := s.bindings(ctx, accounts)
	if err != nil {
		return nil, err
	}
	if len(bindings) == 0 && group != nil {
		managed, e := s.groupHasBinding(ctx, group)
		if e != nil {
			return nil, e
		}
		if managed {
			return []CangyuanModel{}, nil
		}
	}
	byName := map[string][]CangyuanChannel{}
	failed := false
	for i := range accounts {
		a := &accounts[i]
		if !cySupportedAccount(a) {
			continue
		}
		var selected map[string][]string
		if len(bindings) > 0 {
			raw, bound := bindings[cyBindingKey(a.ID)]
			if !bound {
				continue
			}
			snapshot, e := s.sync(ctx, a, raw, false)
			if e != nil || snapshot.selected == nil {
				failed = true
				continue
			}
			selected = snapshot.selected
		}
		entries, _ := cySelectedModels(models, a, selected)
		for _, row := range entries {
			for _, ch := range row.Channels {
				if !slices.ContainsFunc(byName[row.Model], func(x CangyuanChannel) bool { return x.Code == ch.Code }) {
					byName[row.Model] = append(byName[row.Model], ch)
				}
			}
		}
	}
	out := []CangyuanModel{}
	for _, m := range models {
		if len(byName[m.Model]) > 0 {
			out = append(out, CangyuanModel{Model: m.Model, Channels: byName[m.Model]})
		}
	}
	if failed && len(out) == 0 {
		return nil, errCyRead
	}
	return out, nil
}

func (s *cyRouteSync) allowsInGroup(ctx context.Context, a *Account, req CangyuanImageRequest, group *int64) (bool, error) {
	if !cySupportedAccount(a) || a.GetModelMapping()[req.Model] != req.Model {
		return false, nil
	}
	if s == nil {
		return true, nil
	}
	raw, err := s.repo.GetValue(ctx, cyBindingKey(a.ID))
	if errors.Is(err, ErrSettingNotFound) {
		if group == nil {
			return false, nil
		}
		managed, e := s.groupHasBinding(ctx, group)
		return !managed && e == nil, e
	}
	if err != nil {
		return false, err
	}
	snap, err := s.sync(ctx, a, raw, false)
	if err != nil {
		return false, err
	}
	return slices.Contains(snap.selected[req.Model], req.SourceID), nil
}

var errCyWithdrawn = errors.New("image source withdrawn")

// Check every active account, including temporarily busy ones, before
// releasing a queued hold. An unavailable policy is not proof of revocation.
func (s *cyRouteSync) withdrawn(ctx context.Context, group *int64, req CangyuanImageRequest) bool {
	if s == nil || group == nil || req.SourceID == "" {
		return false
	}
	accounts, err := s.accounts.ListByGroup(ctx, *group)
	if err != nil {
		return false
	}
	checked := false
	for i := range accounts {
		a := &accounts[i]
		if !cySupportedAccount(a) || a.GetModelMapping()[req.Model] != req.Model {
			continue
		}
		ok, e := s.allowsInGroup(ctx, a, req, group)
		if ok || e != nil {
			return false
		}
		checked = true
	}
	return checked
}

func (s *cyRouteSync) run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.refresh(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Cangyuan background refresh unavailable")
		}
		timer := time.NewTimer(s.nextDelay())
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *cyRouteSync) refresh(ctx context.Context) error {
	accounts, err := s.accounts.FindByExtraField(ctx, AccountPurposeExtraKey, AccountPurposeImageOnly)
	if err != nil {
		return err
	}
	bindings, err := s.bindings(ctx, accounts)
	if err != nil || len(bindings) == 0 {
		return err
	}
	for i := range accounts {
		a := &accounts[i]
		if raw, ok := bindings[cyBindingKey(a.ID)]; ok && ctx.Err() == nil {
			_, _ = s.sync(ctx, a, raw, false)
		}
	}
	_, err = s.prices.load(ctx)
	return err
}

type CyRouteStatus struct {
	AccountID  int64           `json:"account_id"`
	Name       string          `json:"name"`
	Bound      bool            `json:"bound"`
	UserID     int64           `json:"user_id,omitempty"`
	TokenID    int64           `json:"token_id,omitempty"`
	Updated    int64           `json:"updated,omitempty"`
	Failure    string          `json:"failure,omitempty"`
	Models     []CangyuanModel `json:"models"`
	Skipped    int             `json:"skipped"`
	Next       int64           `json:"next,omitempty"`
	Changes    []string        `json:"changes,omitempty"`
	Sources    []cyAdminSource `json:"sources,omitempty"`
	PriceStale bool            `json:"price_stale,omitempty"`
}

func (s *SettingService) CangyuanRoutes(ctx context.Context) ([]CyRouteStatus, error) {
	if s == nil || s.cyRoutes == nil {
		return nil, errCyRead
	}
	r := s.cyRoutes
	accounts, err := r.accounts.FindByExtraField(ctx, AccountPurposeExtraKey, AccountPurposeImageOnly)
	if err != nil {
		return nil, err
	}
	bindings, err := r.bindings(ctx, accounts)
	if err != nil {
		return nil, err
	}
	result := []CyRouteStatus{}
	for i := range accounts {
		a := &accounts[i]
		if !cySupportedAccount(a) {
			continue
		}
		row := CyRouteStatus{AccountID: a.ID, Name: a.Name, Models: []CangyuanModel{}}
		if raw, ok := bindings[cyBindingKey(a.ID)]; ok {
			row.Bound = true
			var b cyRouteBinding
			_ = json.Unmarshal([]byte(raw), &b)
			row.UserID, row.TokenID = b.UserID, b.TokenID
			snap, syncErr := r.sync(ctx, a, raw, false)
			if !snap.next.IsZero() {
				row.Next = snap.next.Unix()
			}
			if syncErr == nil {
				row.Changes = snap.changes
			}
			if !snap.updated.IsZero() {
				row.Updated = snap.updated.Unix()
			}
			if syncErr != nil {
				row.Failure = snap.failure
				if row.Failure == "" {
					row.Failure = errCyRead.Error()
				}
			} else if catalog, e := r.prices.load(ctx); e != nil {
				row.Failure = "cangyuan_price_failed"
			} else {
				row.PriceStale = r.prices.stale()
				selected, sources := cySelectedModels(catalog, a, snap.selected)
				row.Models = CangyuanDisplayModels(selected)
				row.Sources = sources
				for _, source := range sources {
					if !source.Supported {
						row.Skipped++
					}
				}
			}
		}
		result = append(result, row)
	}
	return result, nil
}

// Save only after identity, management access and model access all agree.
// Empty token means refresh an existing binding, never clear restrictions.
func (s *SettingService) SyncCangyuanRoutes(ctx context.Context, id, uid int64, access string) error {
	if s == nil || s.cyRoutes == nil || id <= 0 {
		return errCyRead
	}
	r := s.cyRoutes
	a, err := r.accounts.GetByID(ctx, id)
	if err != nil || !cySupportedAccount(a) {
		return errCyMatch
	}
	access = strings.TrimSpace(access)
	if access == "" {
		raw, e := r.repo.GetValue(ctx, cyBindingKey(id))
		if e != nil || raw == "" {
			return errCyMatch
		}
		if _, e = r.sync(ctx, a, raw, true); e != nil {
			return e
		}
	} else {
		if s.cfg == nil || !s.cfg.Totp.EncryptionKeyConfigured {
			return ErrSecretEncryptionKeyNotConfigured
		}
		if uid <= 0 || strings.ContainsAny(access, "\r\n") {
			return errCyAuth
		}
		key := a.GetCredential("api_key")
		tid, e := r.client.find(ctx, uid, access, key)
		if e != nil {
			return e
		}
		b := cyRouteBinding{UserID: uid, TokenID: tid}
		selected, e := r.client.fetch(ctx, b, access, key)
		if e != nil {
			return e
		}
		b.Ciphertext, e = r.cipher.Encrypt(access)
		if e != nil || b.Ciphertext == "" || b.Ciphertext == access {
			return errCyRead
		}
		raw, e := json.Marshal(b)
		if e != nil || r.repo.Set(ctx, cyBindingKey(id), string(raw)) != nil {
			return errCyRead
		}
		now := time.Now()
		snap := cyRouteSnapshot{signature: cySignature(string(raw), a), selected: selected, updated: now, next: now.Add(cySyncPeriod)}
		r.persist(ctx, id, snap)
		r.publish(id, snap)
	}
	_, err = r.prices.check(ctx, true)
	select {
	case r.wake <- struct{}{}:
	default:
	}
	if err != nil {
		return errCyPrice
	}
	return nil
}

func CyRouteErrorCode(err error) string {
	if errors.Is(err, ErrSecretEncryptionKeyNotConfigured) {
		return "cangyuan_encryption_required"
	}
	for _, known := range []error{errCyMatch, errCyAuth, errCyPolicy, errCyPrice} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return errCyRead.Error()
}
