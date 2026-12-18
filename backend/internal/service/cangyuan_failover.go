package service

import (
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const cangyuanStandardHost = "ai.cangyuansuanli.cn"

// Share connection pools across jobs. Limit dial time only, never the duration
// of a running generation or a reference upload.
var cyOfficialTransport = func() *http.Transport {
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: 10 * time.Second}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = base.Clone()
	}
	tr.DialContext = (&net.Dialer{Timeout: 4 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return tr
}()

func alternateCangyuanHost(host string) string {
	switch strings.ToLower(host) {
	case cangyuanStandardHost:
		return cangyuanDirectImageHost
	case cangyuanDirectImageHost:
		return cangyuanStandardHost
	}
	return ""
}

func cyNoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Only the two known official origins share credentials. Do not follow a
// redirect or replay a POST after a response, write failure or ambiguous timeout.
func (a *CangyuanImageAdapter) doImageRequest(req *http.Request) (*http.Response, error) {
	if !a.official {
		return a.httpClient.Do(req)
	}
	client := *a.httpClient
	client.CheckRedirect = cyNoRedirect
	if client.Transport == nil {
		client.Transport = cyOfficialTransport
	}
	resp, err := client.Do(req)
	alternate := alternateCangyuanHost(req.URL.Hostname())
	if alternate == "" || req.Context().Err() != nil || (req.Body != nil && req.GetBody == nil) {
		return resp, err
	}
	if err == nil {
		if req.Method != http.MethodGet || resp.StatusCode < 500 {
			return resp, nil
		}
		_ = resp.Body.Close()
	} else {
		var op *net.OpError
		if !errors.As(err, &op) || op.Op != "dial" {
			return resp, err
		}
	}
	retry := req.Clone(req.Context())
	retry.URL.Host = alternate
	retry.Host = alternate
	if req.Body != nil {
		retry.Body, err = req.GetBody()
		if err != nil {
			return nil, err
		}
	}
	return client.Do(retry)
}

func (s *AccountTestService) fetchCangyuanModelIDs(ctx context.Context, a *Account) ([]string, error) {
	first, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ids, err := s.FetchUpstreamSupportedModels(first, a)
	if err == nil || ctx.Err() != nil {
		return ids, err
	}
	var syncErr *UpstreamModelSyncError
	var networkErr net.Error
	if !errors.As(err, &syncErr) || syncErr.Kind != UpstreamModelSyncErrorUpstream ||
		(syncErr.StatusCode < 500 && !errors.As(err, &networkErr) && !errors.Is(err, io.EOF)) {
		return nil, err
	}
	base, parseErr := url.Parse(strings.TrimSpace(a.GetCredential("base_url")))
	if parseErr != nil {
		return nil, err
	}
	base.Host = alternateCangyuanHost(base.Hostname())
	if base.Host == "" {
		return nil, err
	}
	fallback := *a
	fallback.Credentials = maps.Clone(a.Credentials)
	fallback.Credentials["base_url"] = base.String()
	return s.FetchUpstreamSupportedModels(ctx, &fallback)
}

// Pricing is public and shared by all accounts. Only cache a fully validated
// response from one origin. Never merge prices or substitute estimated rates.
func fetchCangyuanPrices(client *http.Client) ([]CangyuanModel, error) {
	var lastErr error
	for _, host := range []string{cangyuanStandardHost, cangyuanDirectImageHost} {
		resp, err := client.Get("https://" + host + "/api/pricing")
		if err != nil {
			lastErr = err
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = errors.New("image prices unavailable")
			if resp.StatusCode < 500 {
				break
			}
			continue
		}
		return parseCangyuanCatalog(raw)
	}
	return nil, lastErr
}
