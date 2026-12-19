package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const codexPreviewTestID = "imgjob_1234567890abcdef1234567890abcdef"

func codexPreviewTestPNG(w, h int) []byte {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetRGBA(x, y, color.RGBA{R: uint8(x * y), G: uint8(x + 17*y), B: uint8(x*19 + y*11), A: 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, im); err != nil {
		panic(err)
	}
	return out.Bytes()
}

func TestCodexEditReferencePreservesDetailAndTransparency(t *testing.T) {
	const budget = 240_000
	for _, alpha := range []uint8{255, 128} {
		src := image.NewNRGBA(image.Rect(0, 0, 512, 256))
		noise := rand.NewPCG(31, 29)
		for i := 0; i < len(src.Pix); i += 4 {
			rgb := noise.Uint64()
			src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = byte(rgb), byte(rgb>>8), byte(rgb>>16), alpha
		}
		data := encodePNG(t, src)
		require.Greater(t, len(data), budget)
		ref := codexEditReference(context.Background(), base64.StdEncoding.EncodeToString(data), budget)
		raw, mime, err := decodeCangyuanImageDataURL(ref)
		require.NoError(t, err)
		require.LessOrEqual(t, len(raw), budget)
		copyImage, _, err := image.Decode(bytes.NewReader(raw))
		require.NoError(t, err)
		if alpha == 255 {
			require.Equal(t, "image/jpeg", mime)
			require.Equal(t, src.Bounds(), copyImage.Bounds())
		} else {
			require.Equal(t, "image/png", mime)
			require.InDelta(t, 2, float64(copyImage.Bounds().Dx())/float64(copyImage.Bounds().Dy()), 0.01)
			_, _, _, a := copyImage.At(1, 1).RGBA()
			require.InDelta(t, 128, a>>8, 1)
		}
	}
}

func TestCodexPreviewDesktopDelivery(t *testing.T) {
	raw := codexPreviewTestPNG(1536, 1024)
	result := &CodexImageResult{Base64: base64.StdEncoding.EncodeToString(raw), OutputFormat: "png", ActualSize: "1536x1024"}
	ref := ImageGenerationPayloadRef(codexPreviewTestID)
	payloads := &imageOrchestratorPayloadStore{saved: map[string]*ImageGenerationPayload{
		ref: {CodexResult: result, Request: CangyuanImageRequest{Prompt: "PRIVATE_REFERENCE"}},
	}}
	cfg := &config.Config{}
	cfg.Server.FrontendURL = "https://studio.example/"
	b := &CodexDedicatedImageBridge{cfg: cfg, payloads: payloads}
	job := &ImageGenerationJob{JobID: codexPreviewTestID, UserID: int64Pointer(81), Source: ImageGenerationJobSourceCodex, Status: ImageGenerationJobStatusCompleted, PayloadObjectRef: &ref}
	plan := &codexDedicatedImagePlan{Title: "草地上的小狗", Prompt: "PRIVATE_INSTRUCTIONS"}
	_, resp, err := b.buildCodexImageResponse(context.Background(), &OpenAIForwardResult{Model: "gpt-6"}, job, plan)
	require.NoError(t, err)
	output, ok := resp["output"].([]any)
	require.True(t, ok)
	require.Len(t, output, 1)
	msg, ok := output[0].(map[string]any)
	require.True(t, ok)
	content, ok := msg["content"].([]any)
	require.True(t, ok)
	require.Len(t, content, 1)
	part, ok := content[0].(map[string]any)
	require.True(t, ok)
	text, ok := part["text"].(string)
	require.True(t, ok)
	require.Equal(t, "final_answer", msg["phase"])
	require.Contains(t, text, "https://studio.example/image-workbench/codex/"+job.JobID)
	require.Contains(t, text, "1536")
	require.NotContains(t, text, "PRIVATE")
	require.NotContains(t, text, result.Base64)
	require.Less(t, len(text), 34<<10)
	_, encoded, ok := strings.Cut(text, ";base64,")
	require.True(t, ok)
	encoded, _, _ = strings.Cut(encoded, " ")
	data, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err)
	preview, _, err := image.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	w, h := preview.Bounds().Dx(), preview.Bounds().Dy()
	require.LessOrEqual(t, w, 768)
	require.InDelta(t, 1.5, float64(w)/float64(h), 0.02)
	b.finishCodexImageDelivery(job, true)
	require.NotContains(t, payloads.saved, ref)
	saved, err := payloads.Get(context.Background(), CodexPreviewRef(job.JobID))
	require.NoError(t, err)
	require.Equal(t, time.Hour, payloads.ttl)
	require.Equal(t, &ImageGenerationPayload{CodexResult: result}, saved)
	require.Equal(t, result.Base64, saved.CodexResult.Base64)
	retry, err := b.loadCodexImageResult(context.Background(), job)
	require.NoError(t, err)
	require.Equal(t, result, retry)

	// Replay the actual message as sent by the Desktop client. Clean only
	// this gateway's assistant preview. Keep client-owned inputs byte-for-byte.
	userImage := "data:image/png;base64,USERIMAGE"
	userMsg := map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "input_image", "image_url": userImage},
		map[string]any{"type": "input_text", "text": "please continue"},
	}}
	body, err := json.Marshal(map[string]any{"input": []any{msg, userMsg}, "stream": true, "metadata": map[string]any{"nonce": "unchanged"}})
	require.NoError(t, err)
	cleaned := NormalizeCodexPreviewHistory(body)
	require.Less(t, len(cleaned), 1200)
	require.Equal(t, userImage, gjson.GetBytes(cleaned, "input.1.content.0.image_url").String())
	require.Contains(t, gjson.GetBytes(cleaned, "input.0.content.0.text").String(), job.JobID)
	require.Contains(t, gjson.GetBytes(cleaned, "input.0.content.0.text").String(), plan.Title)
	require.NotContains(t, string(cleaned), encoded)
	require.Equal(t, string(cleaned), string(NormalizeCodexPreviewHistory(cleaned)))
	planner, err := buildCodexDedicatedImagePlannerBody(body)
	require.NoError(t, err)
	require.NotContains(t, string(planner), encoded)
	require.Contains(t, string(planner), userImage)
	require.Contains(t, string(planner), job.JobID)
}

func TestCodexPreviewHistoryScope(t *testing.T) {
	text := "![测试](data:image/jpeg;base64,YWJj \"" + codexPreviewTestID + "\")"
	for _, tc := range []struct {
		role, id, body string
		shouldClean    bool
	}{
		{"assistant", "msg_resp_img_1_0", text, true},
		{"assistant", "", text, true},
		{"assistant", "msg_resp_img_1_0", "![other](data:image/png;base64,YWJj)", false},
		{"assistant", "msg_unrelated", text, false},
		{"user", "msg_resp_img_1_0", text, false},
		{"developer", "", text, false},
		{"tool", "", text, false},
	} {
		msg := map[string]any{"type": "message", "role": tc.role, "id": tc.id, "content": tc.body}
		raw, _ := json.Marshal(map[string]any{"input": []any{msg}})
		got := NormalizeCodexPreviewHistory(raw)
		if tc.shouldClean {
			require.NotContains(t, string(got), "base64,")
			require.Contains(t, string(got), codexPreviewTestID)
		} else {
			require.Equal(t, string(raw), string(got))
		}
	}
}

func TestCodexPreviewWebSocketHistory(t *testing.T) {
	text := "![水彩画](data:image/jpeg;base64,YWJj \"" + codexPreviewTestID + "\")"
	body, err := json.Marshal(map[string]any{
		"type": "response.create", "model": "gpt-5.5",
		"input": []any{
			map[string]any{"role": "assistant", "content": text},
			map[string]any{"role": "user", "content": text},
			map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text}}},
		},
	})
	require.NoError(t, err)
	for _, lite := range []bool{false, true} {
		clean, changed, err := normalizeOpenAIResponsesWebSocketCompatibilityBodyWithConfig(nil, body, newOpenAIRejectedFieldTestAccount(), lite)
		require.NoError(t, err)
		require.True(t, changed)
		require.True(t, json.Valid(clean))
		require.Equal(t, 1, bytes.Count(clean, []byte("base64,")))
		require.Equal(t, text, gjson.GetBytes(clean, "input.1.content").String())
		require.Contains(t, gjson.GetBytes(clean, "input.2.content.0.text").String(), codexPreviewTestID)
		require.Contains(t, gjson.GetBytes(clean, "input.0.content").String(), "水彩画")
	}
}

func TestCodexPreviewRetryDoesNotExtendAvailability(t *testing.T) {
	store := &imageOrchestratorPayloadStore{}
	b := &CodexDedicatedImageBridge{cfg: &config.Config{}, payloads: store}
	b.cfg.Server.FrontendURL = "https://studio.example/"
	completed := time.Now().Add(-45 * time.Minute)
	job := &ImageGenerationJob{JobID: codexPreviewTestID, UserID: int64Pointer(8), Source: ImageGenerationJobSourceCodex, CompletedAt: &completed}
	result := &CodexImageResult{Base64: "YWJj"}
	require.NotEmpty(t, b.saveCodexPreview(context.Background(), job, result))
	require.LessOrEqual(t, store.ttl, 15*time.Minute)
	require.Greater(t, store.ttl, 14*time.Minute)
	completed = time.Now().Add(-2 * time.Hour)
	require.Empty(t, b.saveCodexPreview(context.Background(), job, result))
}

type codexPreviewFailStore struct{ imageOrchestratorPayloadStore }

func (*codexPreviewFailStore) Save(context.Context, string, *ImageGenerationPayload, time.Duration) error {
	return errors.New("unavailable")
}

func TestCodexPreviewDoesNotPublishBrokenLinks(t *testing.T) {
	b := &CodexDedicatedImageBridge{payloads: &codexPreviewFailStore{}, cfg: &config.Config{}}
	result := &CodexImageResult{Base64: base64.StdEncoding.EncodeToString(codexPreviewTestPNG(8, 8)), OutputFormat: "png", ActualSize: "8x8"}
	job := &ImageGenerationJob{JobID: codexPreviewTestID, UserID: int64Pointer(1), Source: ImageGenerationJobSourceCodex}
	for _, base := range []string{"", "http://insecure.example", "https://user:pass@example.org/", "javascript:alert(1)", "https://example.org/"} {
		b.cfg.Server.FrontendURL = base
		require.Empty(t, b.saveCodexPreview(context.Background(), job, result))
		if base != "https://example.org/" {
			require.Empty(t, b.codexPreviewOrigin(context.Background()))
		}
	}
}

func TestCodexPreviewLinkOnlyKeepsHistoryReference(t *testing.T) {
	store := &imageOrchestratorPayloadStore{}
	b := &CodexDedicatedImageBridge{payloads: store, cfg: &config.Config{}}
	b.cfg.Server.FrontendURL = "https://studio.example/"
	job := &ImageGenerationJob{JobID: codexPreviewTestID, UserID: int64Pointer(8), Source: ImageGenerationJobSourceCodex}
	// Preserve an explicit reference even when the thumbnail decoder fails.
	text, err := b.codexImageMessage(context.Background(), job, &codexDedicatedImagePlan{Title: "原图"}, &CodexImageResult{Base64: "bad"})
	require.NoError(t, err)
	require.Contains(t, text, "[查看并下载原图]")
	body, err := json.Marshal(map[string]any{"input": []any{map[string]any{"role": "assistant", "content": text}}})
	require.NoError(t, err)
	require.Equal(t, []string{codexPreviewTestID}, collectCodexImageIDs(body, nil))
}
