package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Management credentials are only sent to the console origin. This client
// never follows redirects, posts a request, or requests an unmasked API key.
type cyRouteClient struct{ http *http.Client }

type cyRouteBinding struct {
	UserID     int64  `json:"user_id"`
	TokenID    int64  `json:"token_id"`
	Ciphertext string `json:"ciphertext"`
}

type cyRouteRule struct {
	Enabled  *bool    `json:"enabled"`
	Sources  []string `json:"sources"`
	Disabled []string `json:"disabled_sources"`
	Fallback bool     `json:"fallback"`
}

type cyRouteToken struct {
	ID     int64  `json:"id"`
	Status int    `json:"status"`
	Key    string `json:"key"`
	Policy *struct {
		Mode   string                 `json:"mode"`
		Models map[string]cyRouteRule `json:"models"`
	} `json:"lane_policy"`
}

var (
	errCyRead   = errors.New("cangyuan_read_failed")
	errCyAuth   = errors.New("cangyuan_auth_failed")
	errCyMatch  = errors.New("cangyuan_key_mismatch")
	errCyPolicy = errors.New("cangyuan_policy_missing")
)

func (c cyRouteClient) get(ctx context.Context, path, token string, uid int64, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+cangyuanStandardHost+path, nil)
	if err != nil {
		return errCyRead
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if uid > 0 {
		req.Header.Set("New-Api-User", strconv.FormatInt(uid, 10))
	}
	res, err := c.http.Do(req)
	if err != nil {
		return errCyRead
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return errCyAuth
	}
	if res.StatusCode != 200 {
		return errCyRead
	}
	var envelope struct {
		Success *bool           `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil || json.Unmarshal(raw, &envelope) != nil {
		return errCyRead
	}
	if envelope.Success != nil && !*envelope.Success {
		return errCyAuth
	}
	if (uid > 0 && envelope.Success == nil) || string(envelope.Data) == "null" || json.Unmarshal(envelope.Data, out) != nil {
		return errCyRead
	}
	return nil
}

func cyMaskedKey(key string) string {
	key = strings.TrimPrefix(strings.TrimSpace(key), "sk-")
	if len(key) <= 8 {
		return ""
	}
	return key[:4] + "**********" + key[len(key)-4:]
}

func (c cyRouteClient) find(ctx context.Context, uid int64, access, key string) (int64, error) {
	mask := cyMaskedKey(key)
	if mask == "" {
		return 0, errCyMatch
	}
	var id int64
	for page, seen := 1, 0; ; page++ {
		var data struct {
			Total int `json:"total"`
			Items []struct {
				ID  int64  `json:"id"`
				Key string `json:"key"`
			} `json:"items"`
		}
		if err := c.get(ctx, fmt.Sprintf("/api/token/?p=%d&size=50", page), access, uid, &data); err != nil {
			return 0, err
		}
		for _, item := range data.Items {
			if strings.TrimPrefix(item.Key, "sk-") == mask {
				if id != 0 || item.ID <= 0 {
					return 0, errCyMatch
				}
				id = item.ID
			}
		}
		seen += len(data.Items)
		if seen == data.Total {
			break
		}
		if len(data.Items) == 0 || seen > data.Total {
			return 0, errCyRead
		}
	}
	if id == 0 {
		return 0, errCyMatch
	}
	return id, nil
}

// Only explicitly selected sources may be pinned. A provider fallback flag
// never grants this relay permission to buy a different source via @ID.
func (c cyRouteClient) fetch(ctx context.Context, b cyRouteBinding, access, key string) (map[string][]string, error) {
	if b.UserID <= 0 || b.TokenID <= 0 || access == "" || cyMaskedKey(key) == "" {
		return nil, errCyMatch
	}
	var token cyRouteToken
	if err := c.get(ctx, "/api/token/"+strconv.FormatInt(b.TokenID, 10), access, b.UserID, &token); err != nil {
		return nil, err
	}
	if token.ID != b.TokenID || strings.TrimPrefix(token.Key, "sk-") != cyMaskedKey(key) || token.Status != 1 {
		return nil, errCyMatch
	}
	if token.Policy == nil || token.Policy.Mode != "per_model" {
		return nil, errCyPolicy
	}
	var models []struct {
		ID string `json:"id"`
	}
	if err := c.get(ctx, "/v1/models", key, 0, &models); err != nil {
		return nil, err
	}
	selected := map[string][]string{}
	for _, m := range models {
		rule, ok := token.Policy.Models[m.ID]
		if !ok || !isCangyuanBaseModel(m.ID) || (rule.Enabled != nil && !*rule.Enabled) {
			continue
		}
		for _, code := range rule.Sources {
			if cySourceID.MatchString(code) && !slices.Contains(rule.Disabled, code) && !slices.Contains(selected[m.ID], code) {
				selected[m.ID] = append(selected[m.ID], code)
			}
		}
	}
	return selected, nil
}
