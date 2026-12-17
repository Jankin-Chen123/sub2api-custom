package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	CangyuanImage25FlareModel1K    = "gpt-image-2.5-flare-1k"
	CangyuanImage25FlareModel2K    = "gpt-image-2.5-flare-2k"
	CangyuanImage25FlareModel4K    = "gpt-image-2.5-flare-4k"
	CangyuanImage25SunburstModel1K = "gpt-image-2.5-sunburst-1k"
	CangyuanImage25SunburstModel2K = "gpt-image-2.5-sunburst-2k"
	CangyuanImage25SunburstModel4K = "gpt-image-2.5-sunburst-4k"
)

func TestBuildCangyuanImageEndpointAvoidsDuplicateV1(t *testing.T) {
	tests := map[string]string{
		"https://ai.cangyuansuanli.cn":    "https://ai.cangyuansuanli.cn/v1/images/generations",
		"https://ai.cangyuansuanli.cn/":   "https://ai.cangyuansuanli.cn/v1/images/generations",
		"https://ai.cangyuansuanli.cn/v1": "https://ai.cangyuansuanli.cn/v1/images/generations",
	}
	for baseURL, expected := range tests {
		actual, err := buildCangyuanImageEndpoint(baseURL, "/v1/images/generations")
		require.NoError(t, err)
		require.Equal(t, expected, actual)
	}
}

func TestCangyuanImageModelTiersIncludeGPTImage25Families(t *testing.T) {
	tests := map[string]string{
		CangyuanImageModel1K:           "1K",
		CangyuanImageModel2K:           "2K",
		CangyuanImageModel4K:           "4K",
		CangyuanImage25FlareModel1K:    "1K",
		CangyuanImage25FlareModel2K:    "2K",
		CangyuanImage25FlareModel4K:    "4K",
		CangyuanImage25SunburstModel1K: "1K",
		CangyuanImage25SunburstModel2K: "2K",
		CangyuanImage25SunburstModel4K: "4K",
	}
	for model, expectedTier := range tests {
		tier, ok := CangyuanImageModelTier(model)
		require.True(t, ok, model)
		require.Equal(t, expectedTier, tier, model)
	}
	_, fixed := CangyuanImageModelTier("gpt-image-2.5")
	require.False(t, fixed)
}

func TestValidateCangyuanImageRequestSizes(t *testing.T) {
	valid := []CangyuanImageRequest{
		{Model: CangyuanImageModel1K, Prompt: "test", Size: "1024x1024", N: 1, OutputResolution: "1K"},
		{Model: CangyuanImageModel2K, Prompt: "test", Size: "2048x2048", N: 1, ImageSize: "2k"},
		{Model: CangyuanImageModel4K, Prompt: "test", Size: "3840x2160", N: 1, OutputResolution: "4K"},
		{Model: CangyuanImageModel4K, Prompt: "test", Size: "16:9", N: 1},
		{Model: CangyuanImageModel2K, Prompt: "test", AspectRatio: "3:4", N: 1},
		{Model: CangyuanImage25FlareModel1K, Prompt: "test", Size: "1:1", Quality: "xhigh", N: 1},
		{Model: CangyuanImage25SunburstModel4K, Prompt: "test", Size: "3840x2160", Quality: "max", N: 1},
		{Model: CangyuanImage25FlareModel2K, Prompt: "test", Size: "5:4", N: 1},
		{Model: CangyuanImage25SunburstModel2K, Prompt: "test", Size: "4:5", N: 1},
		{Model: CangyuanImageModel2K, Prompt: "test", Size: "7:6", N: 1},
		{Model: CangyuanImageModel4K, Prompt: "test", Size: "9:21", N: 1},
	}
	for _, request := range valid {
		require.NoError(t, ValidateCangyuanImageRequest(CangyuanImageOperationGeneration, request))
	}

	invalid := []CangyuanImageRequest{
		{Model: CangyuanImageModel1K, Prompt: "test", Size: "1030x1024", N: 1},
		{Model: CangyuanImageModel1K, Prompt: "test", Size: "1000x1000", N: 1},
		{Model: CangyuanImageModel1K, Prompt: "test", Size: "512x512", N: 1},
		{Model: CangyuanImageModel1K, Prompt: "test", Size: "2048x2048", N: 1},
		{Model: CangyuanImageModel4K, Prompt: "test", Size: "4096x4096", N: 1},
		{Model: CangyuanImageModel4K, Prompt: "test", Size: "3840x1024", N: 1},
		{Model: CangyuanImageModel4K, Prompt: "test", Size: "3840x2304", N: 1},
		{Model: CangyuanImageModel2K, Prompt: "test", Size: "2048x2048", N: 2},
		{Model: CangyuanImageModel2K, Prompt: "test", Size: "2048x2048", N: 1, OutputResolution: "4K"},
		{Model: CangyuanImageModel4K, Prompt: "test", AspectRatio: "4:1", N: 1},
		{Model: CangyuanImage25FlareModel2K, Prompt: "test", Size: "4:7", N: 1},
		{Model: CangyuanImageModel4K, Prompt: "test", Size: "16:9", AspectRatio: "16:9", N: 1},
		{Model: CangyuanImageModel2K, Prompt: "test", Size: "2048x2048", Quality: "ultra", N: 1},
	}
	for _, request := range invalid {
		err := ValidateCangyuanImageRequest(CangyuanImageOperationGeneration, request)
		require.Error(t, err)
	}
}

func TestValidateCangyuanImageRequestRejectsOversizedPrompt(t *testing.T) {
	request := CangyuanImageRequest{
		Model:  CangyuanImageModel1K,
		Prompt: strings.Repeat("你", cangyuanMaxPromptRunes+1),
		Size:   "1024x1024",
		N:      1,
	}

	err := ValidateCangyuanImageRequest(CangyuanImageOperationGeneration, request)
	var adapterErr *CangyuanAdapterError
	require.ErrorAs(t, err, &adapterErr)
	require.Equal(t, "image_prompt_too_long", adapterErr.Code)
	require.Equal(t, http.StatusBadRequest, adapterErr.HTTPStatus)
}

func TestValidateCangyuanDecodedImageDimensionsBoundsDecodeBombs(t *testing.T) {
	require.NoError(t, validateCangyuanDecodedImageDimensions(3840, 2160))
	require.Error(t, validateCangyuanDecodedImageDimensions(16384, 1))
	require.Error(t, validateCangyuanDecodedImageDimensions(8192, 4096))
}

func TestCangyuanImageAdapterDeduplicatesReferenceAliasesBeforeSubmit(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		require.Equal(t, []any{"https://example.com/a.png", "https://example.com/b.png"}, request["images"])
		require.Equal(t, "16:9", request["size"])
		require.Equal(t, true, request["async"])
		require.NotContains(t, request, "aspect_ratio")
		require.NotContains(t, request, "image_size")
		require.NotContains(t, request, "output_resolution")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"url":"https://images.example/result.png"}]}`))
	}))
	defer server.Close()

	adapter, err := NewCangyuanImageAdapter(server.URL, "test-secret", server.Client())
	require.NoError(t, err)
	_, err = adapter.SubmitGeneration(context.Background(), CangyuanImageRequest{
		Model: CangyuanImageModel4K, Prompt: "poster", AspectRatio: "16:9", N: 1,
		Images: []string{"https://example.com/a.png", "https://example.com/a.png", "https://example.com/b.png"},
	})
	require.NoError(t, err)
}

func TestNormalizeCangyuanImageRequestCanonicalizesLegacyFields(t *testing.T) {
	request, err := NormalizeCangyuanImageRequest(CangyuanImageRequest{
		Model: CangyuanImage25SunburstModel2K, Prompt: "poster", AspectRatio: "21:9",
		ImageSize: "2K", OutputResolution: "2k", Quality: "auto",
	})
	require.NoError(t, err)
	require.Equal(t, "21:9", request.Size)
	require.Empty(t, request.AspectRatio)
	require.Empty(t, request.ImageSize)
	require.Empty(t, request.OutputResolution)
	require.Empty(t, request.Quality)
	require.True(t, request.Async)
}

func TestCangyuanImageAdapterSubmitGenerationSync(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/images/generations", r.URL.Path)
		require.Equal(t, "Bearer test-secret", r.Header.Get("Authorization"))
		require.Equal(t, "application/json", r.Header.Get("Content-Type"))
		var request CangyuanImageRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		require.Equal(t, CangyuanImageModel1K, request.Model)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"created":1785800000,"data":[{"url":"https://images.example/result.png"}]}`))
	}))
	defer server.Close()

	adapter, err := NewCangyuanImageAdapter(server.URL+"/v1", "test-secret", server.Client())
	require.NoError(t, err)
	result, err := adapter.SubmitGeneration(context.Background(), CangyuanImageRequest{
		Model: CangyuanImageModel1K, Prompt: "test", Size: "1024x1024", N: 1, ResponseFormat: "url",
	})
	require.NoError(t, err)
	require.True(t, result.Completed)
	require.Len(t, result.Data, 1)
	require.NotEmpty(t, result.Data[0].URL)
}

func TestCangyuanImageAdapterEditMultipartUsesRepeatedImageFiles(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/images/edits", r.URL.Path)
		require.Contains(t, r.Header.Get("Content-Type"), "multipart/form-data")
		require.NoError(t, r.ParseMultipartForm(2<<20))
		require.Equal(t, []string{"gpt-image-2-2k"}, r.MultipartForm.Value["model"])
		require.Equal(t, []string{"true"}, r.MultipartForm.Value["async"])
		require.Empty(t, r.MultipartForm.Value["aspect_ratio"])
		require.Empty(t, r.MultipartForm.Value["image_size"])
		require.Empty(t, r.MultipartForm.Value["output_resolution"])
		require.Len(t, r.MultipartForm.File["image"], 2)
		require.Equal(t, "image-1.png", r.MultipartForm.File["image"][0].Filename)
		require.Equal(t, "image-2.png", r.MultipartForm.File["image"][1].Filename)
		require.Len(t, r.MultipartForm.File["mask"], 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"ZmFrZQ=="}]}`))
	}))
	defer server.Close()

	adapter, err := NewCangyuanImageAdapter(server.URL, "test-secret", server.Client())
	require.NoError(t, err)
	input := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 32, 32)))
	secondImage := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	secondImage.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	secondInput := encodePNG(t, secondImage)
	mask := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 32, 32)))
	result, err := adapter.SubmitEdit(context.Background(), CangyuanImageRequest{
		Model: CangyuanImageModel2K, Prompt: "edit", Size: "2048x2048", N: 1,
		ResponseFormat: "b64_json", ImageSize: "2K", OutputResolution: "2k", Multipart: true,
		Images: []string{imageAssetDataURL("image/png", input), imageAssetDataURL("image/png", secondInput)},
		Mask:   imageAssetDataURL("image/png", mask),
	})
	require.NoError(t, err)
	require.True(t, result.Completed)
}

func TestCangyuanImageAdapterAsyncSubmissionAndStickyPollPath(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/images/generations":
			_, _ = w.Write([]byte(`{"task_id":"private/task","status":"queued"}`))
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/v1/images/generations/private%2Ftask":
			_, _ = w.Write([]byte(`{"task_id":"private/task","status":"completed","data":[{"b64_json":"ZmFrZQ=="}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	adapter, err := NewCangyuanImageAdapter(server.URL, "test-secret", server.Client())
	require.NoError(t, err)
	submitted, err := adapter.SubmitGeneration(context.Background(), CangyuanImageRequest{
		Model: CangyuanImageModel1K, Prompt: "test", Size: "1024x1024", N: 1, Async: true,
	})
	require.NoError(t, err)
	require.False(t, submitted.Completed)
	require.Equal(t, "private/task", submitted.UpstreamTaskID)

	completed, err := adapter.PollGeneration(context.Background(), submitted.UpstreamTaskID)
	require.NoError(t, err)
	require.True(t, completed.Completed)
	require.NotEmpty(t, completed.Data[0].B64JSON)
}

func TestCangyuanImageAdapterDirectEditAndUnifiedPoll(t *testing.T) {
	var requests []string
	png := imageAssetDataURL("image/png", encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 32, 32))))
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.Method+" "+r.URL.String())
		require.Equal(t, "Bearer test-secret", r.Header.Get("Authorization"))
		switch r.Method {
		case http.MethodPost:
			var request CangyuanImageRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
			require.True(t, request.Async)
			require.Equal(t, "url", request.ResponseFormat)
			require.Equal(t, []string{png}, request.Images)
			require.Equal(t, "true", r.Header.Get("X-New-Api-Async"))
			return &http.Response{
				StatusCode: http.StatusGatewayTimeout,
				Header:     http.Header{"X-Cangyuan-Task-Id": {"task_42"}},
				Body:       io.NopCloser(strings.NewReader("{}")),
			}, nil
		default:
			return &http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(strings.NewReader(`{"id":"task_42","object":"image.task","type":"edit","status":"completed","created_at":1732867200,
					"data":[{"kind":"text","text":"caption"},{"kind":"image","url":"https://images.example/result.png","metadata":{}}]}`)),
			}, nil
		}
	})}
	adapter, err := NewCangyuanImageAdapter("https://ai.cangyuansuanli.cn/v1", "test-secret", client)
	require.NoError(t, err)
	adapter.catalog = testImageCatalog
	result, err := adapter.SubmitEdit(context.Background(), CangyuanImageRequest{
		Model: CangyuanImageModel1K, Prompt: "edit", ResponseFormat: "b64_json", Images: []string{png},
	})
	require.NoError(t, err)
	require.Equal(t, "task_42", result.UpstreamTaskID)
	require.False(t, result.Completed)
	result, err = adapter.PollEdit(context.Background(), result.UpstreamTaskID)
	require.NoError(t, err)
	require.True(t, result.Completed)
	require.EqualValues(t, 1732867200, result.Created)
	require.Equal(t, []CangyuanImageData{{URL: "https://images.example/result.png"}}, result.Data)
	require.Equal(t, []string{
		"POST https://direct-api.cangyuansuanli.cn/v1/images/edits",
		"GET https://direct-api.cangyuansuanli.cn/v1/images/tasks/task_42",
	}, requests)
}

func TestCangyuanImageAdapterSendsMaskOnOfficialBaseModel(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var sent CangyuanImageRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&sent))
		require.Equal(t, "https://example.com/mask.png", sent.Mask)
		require.Equal(t, "gpt-image-2.5-sunburst@ID35965", sent.Model)
		require.Equal(t, "2048x2048", sent.Size)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"task_new","status":"pending"}`))}, nil
	})}
	adapter, err := NewCangyuanImageAdapter("https://direct-api.cangyuansuanli.cn", "test-secret", client)
	require.NoError(t, err)
	adapter.catalog = testImageCatalog
	_, err = adapter.SubmitEdit(context.Background(), CangyuanImageRequest{
		Model: CangyuanImage25SunburstModel2K, Prompt: "edit", Images: []string{"https://example.com/image.png"}, Mask: "https://example.com/mask.png",
	})
	require.NoError(t, err)
}

func TestCangyuanImageAdapterUploadsLargeReferencesBeforeStartingJob(t *testing.T) {
	input := image.NewNRGBA(image.Rect(0, 0, 1400, 1200))
	_, err := rand.Read(input.Pix)
	require.NoError(t, err)
	pngBytes := encodePNG(t, input)
	require.Greater(t, len(pngBytes), cangyuanMaxInlineReferenceBytes)

	for _, uploadSucceeds := range []bool{true, false} {
		t.Run(map[bool]string{true: "upload then submit", false: "failed upload does not submit"}[uploadSucceeds], func(t *testing.T) {
			var calls []string
			var checksum string
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, r.Method+" "+r.URL.Path)
				require.Equal(t, "Bearer test-secret", r.Header.Get("Authorization"))
				var response string
				switch r.URL.Path {
				case "/v1/images/uploads":
					var request struct {
						Bytes       int    `json:"bytes"`
						ContentType string `json:"content_type"`
						ContentMD5  string `json:"content_md5"`
					}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
					require.Equal(t, len(pngBytes), request.Bytes)
					require.Equal(t, "image/png", request.ContentType)
					digest, err := base64.StdEncoding.DecodeString(request.ContentMD5)
					require.NoError(t, err)
					require.Len(t, digest, 16)
					checksum = request.ContentMD5
					response = `{"upload_url":"https://upload.example/reference?signature=example","url":"https://assets.example/reference.png","headers":{"Content-Type":"image/png","Content-MD5":"` + checksum + `"}}`
				case "/v1/images/edits":
					var request CangyuanImageRequest
					require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
					require.Equal(t, []string{"https://example.com/original.png", "https://assets.example/reference.png"}, request.Images)
					response = `{"id":"task_uploaded","status":"queued"}`
				default:
					t.Fatalf("unexpected upstream request: %s %s", r.Method, r.URL)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(response))}, nil
			})}
			adapter, err := NewCangyuanImageAdapter("https://ai.cangyuansuanli.cn", "test-secret", client)
			require.NoError(t, err)
			adapter.catalog = testImageCatalog
			adapter.uploadClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, r.Method+" "+r.URL.Path)
				require.Equal(t, "upload.example", r.URL.Host)
				require.Equal(t, "example", r.URL.Query().Get("signature"))
				require.Empty(t, r.Header.Get("Authorization"))
				require.Equal(t, "image/png", r.Header.Get("Content-Type"))
				require.Equal(t, checksum, r.Header.Get("Content-MD5"))
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.True(t, bytes.Equal(pngBytes, body), "signed PUT must use unmodified image bytes")
				status := http.StatusOK
				if !uploadSucceeds {
					status = http.StatusServiceUnavailable
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}
			result, err := adapter.SubmitEdit(context.Background(), CangyuanImageRequest{
				Model: CangyuanImageModel1K, Prompt: "edit",
				Images: []string{"https://example.com/original.png", imageAssetDataURL("image/png", pngBytes)},
			})
			if !uploadSucceeds {
				var adapterErr *CangyuanAdapterError
				require.ErrorAs(t, err, &adapterErr)
				require.Equal(t, "image_reference_upload_failed", adapterErr.Code)
				require.False(t, adapterErr.SubmissionUnknown)
				require.Equal(t, []string{"POST /v1/images/uploads", "PUT /reference"}, calls)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "task_uploaded", result.UpstreamTaskID)
			require.Equal(t, []string{"POST /v1/images/uploads", "PUT /reference", "POST /v1/images/edits"}, calls)
		})
	}
}

func TestCangyuanImageAdapterUsesLegacyEditPollForUnsupportedUnifiedRoute(t *testing.T) {
	var paths []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/v1/images/tasks/task_42" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		_, _ = w.Write([]byte(`{"id":"task_42","status":"in_progress"}`))
	}))
	defer server.Close()
	adapter, err := NewCangyuanImageAdapter(server.URL, "test-secret", server.Client())
	require.NoError(t, err)
	result, err := adapter.PollEdit(context.Background(), "task_42")
	require.NoError(t, err)
	require.Equal(t, "in_progress", result.Status)
	require.Equal(t, []string{"/v1/images/tasks/task_42", "/v1/images/edits/task_42"}, paths)
}

func TestCangyuanImageAdapterNormalizesErrorsWithoutBodyLeak(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"type":"new_api_error","code":"","message":"secret upstream detail"}}`))
	}))
	defer server.Close()

	adapter, err := NewCangyuanImageAdapter(server.URL, "test-secret", server.Client())
	require.NoError(t, err)
	_, err = adapter.SubmitGeneration(context.Background(), CangyuanImageRequest{
		Model: CangyuanImageModel1K, Prompt: "test", Size: "1024x1024", N: 1,
	})
	var adapterErr *CangyuanAdapterError
	require.ErrorAs(t, err, &adapterErr)
	require.Equal(t, "image_upstream_auth_failed", adapterErr.Code)
	require.NotContains(t, err.Error(), "secret upstream detail")
}

func TestCangyuanImageAdapterRejectsAmbiguousSuccessfulResponse(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"created":1785800000}`))
	}))
	defer server.Close()
	adapter, err := NewCangyuanImageAdapter(server.URL, "test-secret", server.Client())
	require.NoError(t, err)
	_, err = adapter.SubmitGeneration(context.Background(), CangyuanImageRequest{
		Model: CangyuanImageModel1K, Prompt: "test", Size: "1024x1024", N: 1,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "image_upstream_invalid_response")
}

func TestCangyuanImageAdapterRejectsMultipleResultsForTierRequest(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"url":"https://images.example/one.png"},{"url":"https://images.example/two.png"}]}`))
	}))
	defer server.Close()
	adapter, err := NewCangyuanImageAdapter(server.URL, "test-secret", server.Client())
	require.NoError(t, err)
	_, err = adapter.SubmitGeneration(context.Background(), CangyuanImageRequest{
		Model: CangyuanImageModel1K, Prompt: "one image", Size: "1024x1024", N: 1,
	})
	var adapterErr *CangyuanAdapterError
	require.ErrorAs(t, err, &adapterErr)
	require.Equal(t, "image_upstream_invalid_response", adapterErr.Code)
}

func TestCangyuanImageAdapterContractErrors(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		body          string
		wantCode      string
		wantRetryable bool
		wantUnknown   bool
	}{
		{name: "rate limited", status: http.StatusTooManyRequests, body: `{"error":{"type":"rate_limit_exceeded","message":"provider detail"}}`, wantCode: "image_upstream_rate_limited", wantRetryable: true, wantUnknown: false},
		{name: "new api error without provider code", status: http.StatusBadRequest, body: `{"error":{"type":"new_api_error","message":"provider detail"}}`, wantCode: "image_upstream_rejected", wantRetryable: false, wantUnknown: false},
		{name: "bad gateway", status: http.StatusBadGateway, body: `{"error":{"type":"upstream_error","message":"provider detail"}}`, wantCode: "image_upstream_unavailable", wantRetryable: true, wantUnknown: true},
		{name: "server error", status: http.StatusInternalServerError, body: `{"error":{"type":"internal_error","message":"provider detail"}}`, wantCode: "image_upstream_unavailable", wantRetryable: true, wantUnknown: true},
		{name: "invalid JSON", status: http.StatusOK, body: `{not-json`, wantCode: "image_upstream_invalid_response", wantRetryable: false, wantUnknown: true},
		{name: "unconfirmed timeout", status: http.StatusGatewayTimeout, body: `{}`, wantCode: "image_upstream_unavailable", wantRetryable: true, wantUnknown: true},
		{name: "explicit error in successful response", status: http.StatusOK, body: `{"error":{"code":"invalid_size"}}`, wantCode: "image_invalid_size", wantRetryable: false, wantUnknown: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()

			adapter, err := NewCangyuanImageAdapter(server.URL, "test-secret", server.Client())
			require.NoError(t, err)
			_, err = adapter.SubmitGeneration(context.Background(), CangyuanImageRequest{
				Model: CangyuanImageModel1K, Prompt: "test", Size: "1024x1024", N: 1,
			})
			var adapterErr *CangyuanAdapterError
			require.ErrorAs(t, err, &adapterErr)
			require.Equal(t, test.wantCode, adapterErr.Code)
			require.Equal(t, test.wantRetryable, adapterErr.Retryable)
			require.Equal(t, test.wantUnknown, adapterErr.SubmissionUnknown)
			require.NotContains(t, err.Error(), "provider detail")
		})
	}
}

func TestCangyuanImageAdapterTimeoutIsSubmissionUnknown(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	adapter, err := NewCangyuanImageAdapter("https://cangyuan.example", "test-secret", client)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err = adapter.SubmitGeneration(ctx, CangyuanImageRequest{
		Model: CangyuanImageModel1K, Prompt: "test", Size: "1024x1024", N: 1,
	})
	var adapterErr *CangyuanAdapterError
	require.ErrorAs(t, err, &adapterErr)
	require.Equal(t, "image_upstream_timeout", adapterErr.Code)
	require.True(t, adapterErr.SubmissionUnknown)
	require.False(t, errors.Is(err, context.Canceled), "adapter must expose a stable code even when the request context is canceled")
}

func TestValidateCangyuanResolvedEditAssets(t *testing.T) {
	input := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 32, 32)))
	maskImage := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	maskImage.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 128})
	mask := encodePNG(t, maskImage)
	require.NoError(t, ValidateCangyuanResolvedEditAssets(
		[]CangyuanResolvedImageAsset{{ContentType: "image/png", Data: input}},
		&CangyuanResolvedImageAsset{ContentType: "image/png", Data: mask},
	))

	wrongSize := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 16, 16)))
	err := ValidateCangyuanResolvedEditAssets(
		[]CangyuanResolvedImageAsset{{ContentType: "image/png", Data: input}},
		&CangyuanResolvedImageAsset{ContentType: "image/png", Data: wrongSize},
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "image_invalid_mask")
}

func TestValidateCangyuanEditReferenceCountAfterDedup(t *testing.T) {
	request := CangyuanImageRequest{
		Model:  CangyuanImageModel1K,
		Prompt: "edit",
		Size:   "1024x1024",
		N:      1,
		Images: []string{"https://example.com/a.png", "https://example.com/a.png"},
	}
	require.NoError(t, ValidateCangyuanImageRequest(CangyuanImageOperationEdit, request))

	request.Images = nil
	for index := 0; index < 10; index++ {
		request.Images = append(request.Images, "https://example.com/"+strings.Repeat("x", index+1)+".png")
	}
	require.Error(t, ValidateCangyuanImageRequest(CangyuanImageOperationEdit, request))
}

func TestValidateCangyuanImageRequestChecksDataURLAndMask(t *testing.T) {
	input := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 32, 32)))
	maskImage := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	maskImage.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 128})
	mask := encodePNG(t, maskImage)
	request := CangyuanImageRequest{
		Model:  CangyuanImageModel1K,
		Prompt: "edit",
		Size:   "1024x1024",
		N:      1,
		Images: []string{"data:image/png;base64," + base64.StdEncoding.EncodeToString(input)},
		Mask:   "data:image/png;base64," + base64.StdEncoding.EncodeToString(mask),
	}
	require.NoError(t, ValidateCangyuanImageRequest(CangyuanImageOperationEdit, request))

	request.Mask = "data:image/png;base64,not-base64"
	err := ValidateCangyuanImageRequest(CangyuanImageOperationEdit, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "image_invalid_mask")
}

func TestValidateCangyuanImageRequestRejectsDataURLMIMEConfusion(t *testing.T) {
	input := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 32, 32)))
	request := CangyuanImageRequest{
		Model:  CangyuanImageModel1K,
		Prompt: "edit",
		Size:   "1024x1024",
		N:      1,
		Images: []string{"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(input)},
	}
	err := ValidateCangyuanImageRequest(CangyuanImageOperationEdit, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "image_invalid_reference")
}

func encodePNG(t *testing.T, value image.Image) []byte {
	t.Helper()
	var output bytes.Buffer
	require.NoError(t, png.Encode(&output, value))
	return output.Bytes()
}
