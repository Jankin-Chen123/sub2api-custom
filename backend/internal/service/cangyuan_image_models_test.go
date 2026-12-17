package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCangyuanImageBaseModelScheduling(t *testing.T) {
	a := imageOnlyTestAccount()
	for _, mapping := range []any{nil, map[string]any{}, map[string]any{"gpt-image-2.6-sunburst": "gpt-image-2.6-sunburst"}} {
		a.Credentials["model_mapping"] = mapping
		_, err := NormalizeAccountPurposeExtra(a.Platform, a.Type, a.Credentials, a.Extra)
		require.NoError(t, err)
		require.True(t, accountSupportsOpenAIRequest(a, "gpt-image-2.6-sunburst", "", OpenAIImagesCapabilityNative, AccountPurposeImageOnly))
		require.False(t, accountSupportsOpenAIRequest(a, "gpt-5", "", OpenAIImagesCapabilityNative, AccountPurposeImageOnly))
	}
	require.False(t, a.IsModelSupported("gpt-image-2"))
	a.Credentials["model_mapping"] = map[string]string{"gpt-image-2.5": "gpt-image-2.5", "gpt-image-2.6-sunburst": "gpt-image-2.6-sunburst"}
	_, err := NormalizeAccountPurposeExtra(a.Platform, a.Type, a.Credentials, a.Extra)
	require.NoError(t, err)
	require.False(t, a.IsModelSupported("gpt-image-2.5"))
	require.False(t, a.IsModelSupported("gpt-image-2"))
	require.True(t, a.IsModelSupported("gpt-image-2.6-sunburst"))
	preset := map[string]any{}
	for model := range cangyuanImageModels {
		preset[model] = model
	}
	a.Credentials["model_mapping"] = preset
	require.True(t, a.IsModelSupported("gpt-image-2.6-flare"))
	require.False(t, a.IsModelSupported("gpt-image-2@ID18376"))
	a.Credentials["model_mapping"] = map[string]any{"gpt-image-2": "gpt-image-2"}
	require.True(t, a.IsModelSupported("gpt-image-2-4k"))
	a.Extra = nil
	a.Credentials["base_url"] = "https://api.example.com"
	require.False(t, a.SupportsCangyuanImageFallback())
}

func TestCodexDedicatedImageBaseModelWire(t *testing.T) {
	for _, tc := range []struct{ name, model, size, ratio, resolution, quality, wireModel, wireSize, wireQuality, tier string }{
		{"defaults", "", "", "", "", "", "gpt-image-2", "", "", "1K"},
		{"auto", "gpt-image-2", "auto", "", "", "auto", "gpt-image-2", "", "", "1K"},
		{"explicit", "gpt-image-2.6-sunburst", "3840x2160", "16:9", "4K", "max", "gpt-image-2.6-sunburst@ID97900", "3840x2160", "max", "4K"},
		{"tier only", "", "4K", "", "", "", "gpt-image-2@ID13321", "3840x2160", "", "4K"},
		{"portrait", "gpt-image-2.6-flare", "", "9:16", "4K", "", "gpt-image-2.6-flare@ID47305", "2160x3840", "", "4K"},
		{"quality only", "gpt-image-2.5-flare", "", "", "", "high", "gpt-image-2.5-flare@ID51091", "", "high", "1K"},
		{"legacy", "gpt-image-2.5-sunburst-2k", "", "", "", "", "gpt-image-2.5-sunburst@ID35965", "2048x2048", "", "2K"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := &codexDedicatedImagePlan{Model: tc.model, Prompt: "a lighthouse", Size: tc.size, AspectRatio: tc.ratio, Resolution: tc.resolution, Quality: tc.quality}
			require.NoError(t, normalizeAndValidateCodexDedicatedImagePlan(plan))
			size := codexDedicatedImagePlanSize(plan)
			require.Equal(t, tc.tier, imageGenerationJobBillingTier(&ImageGenerationJob{PublicModel: plan.Model, RequestedSize: &size}))
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "https://direct-api.cangyuansuanli.cn/v1/images/generations", r.URL.String())
				var wire map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&wire))
				expected := map[string]any{"model": tc.wireModel, "prompt": plan.Prompt, "n": float64(1), "async": true, "response_format": "url"}
				if tc.wireSize != "" {
					expected["size"] = tc.wireSize
				}
				if tc.wireQuality != "" {
					expected["quality"] = tc.wireQuality
				}
				require.Equal(t, expected, wire)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"task_new","status":"pending"}`))}, nil
			})}
			adapter, err := NewCangyuanImageAdapterFromAccount(imageOnlyTestAccount(), client)
			require.NoError(t, err)
			result, err := adapter.SubmitGeneration(context.Background(), CangyuanImageRequest{Model: plan.Model, Prompt: plan.Prompt, N: 1, Size: size, Quality: plan.Quality})
			require.NoError(t, err)
			require.Equal(t, "task_new", result.UpstreamTaskID)
		})
	}
}
