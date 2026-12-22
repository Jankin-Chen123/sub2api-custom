package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func cyResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCangyuanModelNodeFallback(t *testing.T) {
	for _, status := range []int{502, 401, 403, 429} {
		upstream := &httpUpstreamRecorder{responses: []*http.Response{cyResponse(status, "{}"), cyResponse(200, `{"data":[{"id":"gpt-image-2"}]}`)}}
		s := &AccountTestService{httpUpstream: upstream, cfg: upstreamModelSyncTestConfig()}
		a := imageOnlyTestAccount()
		a.Credentials["base_url"] = "https://direct-api.cangyuansuanli.cn/v1"
		ids, err := s.fetchCangyuanModelIDs(context.Background(), a)
		if status != 502 {
			require.Error(t, err)
			require.Len(t, upstream.requests, 1)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, []string{"gpt-image-2"}, ids)
		require.Len(t, upstream.requests, 2)
		require.Equal(t, "https://ai.cangyuansuanli.cn/v1/models", upstream.lastReq.URL.String())
		require.Equal(t, "Bearer test-key", upstream.lastReq.Header.Get("Authorization"))
		require.Equal(t, "https://direct-api.cangyuansuanli.cn/v1", a.GetCredential("base_url"))
	}
}

func TestCangyuanSubmissionFailoverOnlyBeforeConnection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		first  error
		status int
		calls  int
	}{
		{"dial", &net.OpError{Op: "dial", Err: errors.New("unreachable")}, 0, 2},
		{"read", &net.OpError{Op: "read", Err: errors.New("reset")}, 0, 1},
		{"ambiguous", io.EOF, 0, 1},
		{"upstream failure", nil, 502, 1},
		{"rejected", nil, 401, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					require.Equal(t, "direct-api.cangyuansuanli.cn", r.URL.Host)
					if tc.first != nil {
						return nil, tc.first
					}
					return cyResponse(tc.status, "{}"), nil
				}
				require.Equal(t, "https://ai.cangyuansuanli.cn/v1/images/generations", r.URL.String())
				require.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
				b, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.Contains(t, string(b), "gpt-image-2@ID999")
				return cyResponse(200, `{"id":"task_new","status":"pending"}`), nil
			})}
			a, err := NewCangyuanImageAdapter("https://direct-api.cangyuansuanli.cn", "test-key", client)
			require.NoError(t, err)
			_, err = a.SubmitGeneration(context.Background(), CangyuanImageRequest{Model: "gpt-image-2", Prompt: "test", SourceID: "ID999"})
			require.Equal(t, tc.calls, calls)
			if tc.calls == 2 {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestCangyuanPricingNodeFallback(t *testing.T) {
	var hosts []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hosts = append(hosts, r.URL.Host)
		require.Empty(t, r.Header.Get("Authorization"))
		require.Equal(t, "/api/pricing", r.URL.Path)
		if len(hosts) == 1 {
			return nil, &net.OpError{Op: "dial", Err: errors.New("unreachable")}
		}
		return cyResponse(200, `{"success":true,"data":[{"model_name":"gpt-image-2","listings":[{"code":"ID123","name":"网页","billing_signature":"image:fixed","group_ratio":1,"price":{"billing_unit":"per_image","currency":"USD","input_price":1},"spec":{"capability":"image","modes":["t2i"]}}]}]}`), nil
	})}
	raw, err := fetchCangyuanPriceFeed(client)
	require.NoError(t, err)
	models, err := parseCangyuanCatalog(raw)
	require.NoError(t, err)
	require.Len(t, models, 1)
	require.Equal(t, []string{"ai.cangyuansuanli.cn", "direct-api.cangyuansuanli.cn"}, hosts)
}
func TestCangyuanModelTimeoutAndCancellation(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if cancelled {
			cancel()
		}
		upstream := &httpUpstreamRecorder{err: context.DeadlineExceeded}
		s := &AccountTestService{httpUpstream: upstream, cfg: upstreamModelSyncTestConfig()}
		_, err := s.fetchCangyuanModelIDs(ctx, imageOnlyTestAccount())
		cancel()
		require.Error(t, err)
		if cancelled {
			require.LessOrEqual(t, len(upstream.requests), 1)
		} else {
			require.Len(t, upstream.requests, 2)
			require.Equal(t, "direct-api.cangyuansuanli.cn", upstream.lastReq.URL.Host)
		}
	}
}

func TestCangyuanPollFallsBackWithoutResubmitting(t *testing.T) {
	var hosts []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/v1/images/tasks/task_42", r.URL.Path)
		hosts = append(hosts, r.URL.Host)
		if len(hosts) == 1 {
			return cyResponse(503, "{}"), nil
		}
		return cyResponse(200, `{"id":"task_42","status":"pending"}`), nil
	})}
	a, err := NewCangyuanImageAdapter("https://ai.cangyuansuanli.cn/v1", "test-key", client)
	require.NoError(t, err)
	_, err = a.PollGeneration(context.Background(), "task_42")
	require.NoError(t, err)
	require.Equal(t, []string{"ai.cangyuansuanli.cn", "direct-api.cangyuansuanli.cn"}, hosts)
}
