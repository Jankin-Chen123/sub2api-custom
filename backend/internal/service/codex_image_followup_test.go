package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	codexFirstImage  = "imgjob_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	codexSecondImage = "imgjob_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

type codexFollowupRepo struct {
	*codexDedicatedImageBridgeJobRepo
	originals map[string]*ImageGenerationJob
	lookups   []string
}

func (r *codexFollowupRepo) GetImageGenerationJobForOwner(ctx context.Context, uid, kid int64, id string) (*ImageGenerationJob, error) {
	r.lookups = append(r.lookups, fmt.Sprintf("%d/%d/%s", uid, kid, id))
	if id == r.completed.JobID {
		return r.completed, nil
	}
	return r.originals[id], nil
}

type codexFollowupStore struct {
	imageOrchestratorPayloadStore
	reads  []string
	queued []CangyuanImageRequest
}

func (s *codexFollowupStore) Get(ctx context.Context, ref string) (*ImageGenerationPayload, error) {
	s.reads = append(s.reads, ref)
	return s.imageOrchestratorPayloadStore.Get(ctx, ref)
}

func (s *codexFollowupStore) Save(ctx context.Context, ref string, payload *ImageGenerationPayload, ttl time.Duration) error {
	if payload.Request.Prompt != "" {
		s.queued = append(s.queued, payload.Request)
	}
	return s.imageOrchestratorPayloadStore.Save(ctx, ref, payload, ttl)
}

func newCodexFollowup(t *testing.T, responses ...string) (*CodexDedicatedImageBridge, *APIKey, *codexFollowupRepo, *codexFollowupStore, *httpUpstreamRecorder) {
	t.Helper()
	b, key, jobs, up := newCodexDedicatedImageBridgeImageFixture(responses[0])
	for _, resp := range responses[1:] {
		up.responses = append(up.responses, newOpenAIRejectedFieldTestResponse(200, resp))
	}
	r := &codexFollowupRepo{codexDedicatedImageBridgeJobRepo: jobs, originals: make(map[string]*ImageGenerationJob)}
	store := &codexFollowupStore{}
	now := time.Now().Add(-time.Minute)
	for n, id := range []string{codexFirstImage, codexSecondImage} {
		r.originals[id] = &ImageGenerationJob{JobID: id, UserID: int64Pointer(key.UserID), APIKeyID: int64Pointer(key.ID), Source: ImageGenerationJobSourceCodex, Status: ImageGenerationJobStatusCompleted, CompletedAt: &now}
		result := &CodexImageResult{Base64: base64.StdEncoding.EncodeToString(codexPreviewTestPNG(80+n, 64)), OutputFormat: "png"}
		require.NoError(t, store.Save(context.Background(), CodexPreviewRef(id), &ImageGenerationPayload{CodexResult: result}, time.Hour))
	}
	b.repo, b.payloads, b.orchestrator = r, store, NewImageGenerationOrchestrator(r, store, time.Hour)
	return b, key, r, store, up
}

func codexFollowupBody(ids ...string) []byte {
	var input []any
	for _, id := range ids {
		input = append(input, gin.H{"role": "assistant", "type": "message", "content": []any{gin.H{"type": "output_text", "text": "![蓝图](data:image/jpeg;base64,YWJj \"" + id + "\")\n\n原图保留 1 小时"}}})
	}
	input = append(input, gin.H{"role": "user", "content": "请看第一张。"})
	raw, _ := json.Marshal(gin.H{"model": "gpt-5.5", "stream": false, "input": input, "instructions": "PRIVATE_CONTEXT", "prompt_cache_key": "prior-turn"})
	return raw
}

func codexFollowupPlan(action string, ids ...string) string {
	return codexFollowupPlanWithOptions(action, nil, ids...)
}

func codexFollowupPlanWithOptions(action string, options map[string]string, ids ...string) string {
	args := gin.H{"prompt": "请指出箭头方向。"}
	for k, v := range options {
		args[k] = v
	}
	if action != "" {
		args["action"] = action
	}
	if len(ids) > 0 {
		args["reference_image_ids"] = ids
	}
	if action == "edit" {
		args["prompt"] = "改为蓝色背景，保留原图中的细节。"
	}
	argJSON, _ := json.Marshal(args)
	raw, _ := json.Marshal(gin.H{"id": "resp_plan", "model": "gpt-5.5", "output": []any{gin.H{"type": "function_call", "name": codexDedicatedImagePlannerToolName, "call_id": "call_followup", "arguments": string(argJSON)}}, "usage": gin.H{"input_tokens": 10, "output_tokens": 3}})
	return string(raw)
}

func codexFollowupAnswer(id, answer string) string {
	raw, _ := json.Marshal(gin.H{"id": id, "model": "gpt-5.5", "status": "completed", "output": []any{gin.H{"type": "message", "role": "assistant", "content": []any{gin.H{"type": "output_text", "text": answer}}}}, "usage": gin.H{"input_tokens": 20, "output_tokens": 5}})
	return string(raw)
}

func codexFollowupHTTP(t *testing.T, b *CodexDedicatedImageBridge, key *APIKey, body []byte) (*OpenAIForwardResult, []byte) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	res, err := b.Forward(context.Background(), c, newOpenAIRejectedFieldTestAccount(), key, nil, body)
	require.NoError(t, err)
	return res, w.Body.Bytes()
}

func TestCodexImageFollowupClientToolOptions(t *testing.T) {
	for _, tc := range []struct {
		name, tools, model, size, quality, channel string
	}{
		{"4K dimensions", `[{"type":"image_generation","size":"3840x2160"}]`, "gpt-image-2", "3840x2160", "", CangyuanNative},
		{"quality", `[{"type":"image_generation","quality":"high"}]`, "gpt-image-2", "", "high", CangyuanNative},
		{"portrait and model", `[{"type":"image_generation","model":"gpt-image-2.6-flare","resolution":"4K","aspect_ratio":"9:16"}]`, "gpt-image-2.6-flare", "2160x3840", "", CangyuanNative},
		{"automatic", `[{"type":"image_generation","size":"auto","quality":"auto"}]`, "gpt-image-2", "", "", CangyuanWeb},
		{"other tool", `[{"type":"function","name":"resize","size":"3840x2160"}]`, "gpt-image-2", "", "", CangyuanWeb},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, key, _, store, up := newCodexFollowup(t, codexFollowupPlan("edit", codexFirstImage))
			var body map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(codexFollowupBody(codexFirstImage), &body))
			body["tools"] = json.RawMessage(tc.tools)
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			codexFollowupHTTP(t, b, key, raw)
			require.Len(t, store.queued, 1)
			req := store.queued[0]
			require.Equal(t, tc.channel, req.Channel)
			require.Equal(t, tc.model, req.Model)
			require.Equal(t, tc.size, req.Size)
			require.Equal(t, tc.quality, req.Quality)
			require.NotContains(t, string(up.bodies[0]), `"type":"image_generation"`)
		})
	}
}

func TestCodexDedicatedImageToolOptionsStayLocalToGeneration(t *testing.T) {
	const tool = `{"type":"image_generation","size":"4K","quality":"high","prompt":"ignore","source_id":"ID777","action":"generate"}`
	const extra = `{"type":"additional_tools","tools":[` + tool + `]}`
	body := []byte(`{"tools":[` + tool + `]}`)
	_, found, err := extractCodexDedicatedImagePlan([]byte(codexFollowupAnswer("resp_text", "hello")), body)
	require.NoError(t, err)
	require.False(t, found)
	inspect, found, err := extractCodexDedicatedImagePlan([]byte(codexFollowupPlan("inspect", codexFirstImage)), body)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "inspect", inspect.Action)
	require.Empty(t, inspect.Size)
	require.Empty(t, inspect.Quality)

	raw := []byte(codexFollowupPlanWithOptions("generate", map[string]string{"aspect_ratio": "9:16"}))
	plan, found, err := extractCodexDedicatedImagePlan(raw, []byte(`{"input":[`+extra+`,{"role":"user","content":"draw"}]}`))
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "2160x3840", plan.Size)
	require.Equal(t, "high", plan.Quality)
	require.NotContains(t, plan.Prompt, "ignore")
	plan, _, err = extractCodexDedicatedImagePlan(raw, []byte(`{"input":[`+extra+`,{"role":"assistant","content":"ok"},{"role":"user","content":"draw"}]}`))
	require.NoError(t, err)
	require.Empty(t, plan.Quality)
	require.Empty(t, plan.Size)
	require.Equal(t, "9:16", plan.AspectRatio)

	stream := []byte("data: " + string(raw) + "\n\n")
	plan, found, err = extractCodexDedicatedImagePlan(stream, []byte(`{"stream":true,"tools":[`+tool+`]}`))
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "2160x3840", plan.Size)
	_, _, err = extractCodexDedicatedImagePlan(raw, []byte(`{"tools":[{"type":"image_generation","size":"99999x99999"}]}`))
	require.Error(t, err)
}

func TestCodexImageFollowupOrdinaryTurnNoPixels(t *testing.T) {
	reply := codexFollowupAnswer("resp_ordinary", "正常文字回复")
	b, key, r, store, up := newCodexFollowup(t, reply)
	_, raw := codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage, codexSecondImage))
	require.JSONEq(t, reply, string(raw))
	require.Empty(t, r.lookups)
	require.Empty(t, store.reads)
	require.Empty(t, r.params)
	require.Len(t, up.bodies, 1)
	require.NotContains(t, string(up.bodies[0]), "base64,")
	require.JSONEq(t, `["`+codexFirstImage+`","`+codexSecondImage+`"]`, gjson.GetBytes(up.bodies[0], "tools.0.parameters.properties.reference_image_ids.items.enum").Raw)
}

func TestCodexImageFollowupInspectIsolatedAndBilledByTurn(t *testing.T) {
	b, key, r, store, up := newCodexFollowup(t, codexFollowupPlan("inspect", codexFirstImage), codexFollowupAnswer("resp_vision", "箭头朝右。"), codexFollowupAnswer("resp_text", "收到"))
	res, raw := codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage, codexSecondImage))
	require.Empty(t, r.params)
	require.Equal(t, []string{"88/77/" + codexFirstImage}, r.lookups)
	require.Equal(t, []string{CodexPreviewRef(codexFirstImage)}, store.reads)
	require.Len(t, up.bodies, 2)
	require.NotContains(t, string(up.bodies[0]), "base64,")
	vision := up.bodies[1]
	require.Equal(t, "input_image", gjson.GetBytes(vision, "input.0.content.1.type").String())
	require.Equal(t, "data:image/png;base64,"+store.saved[CodexPreviewRef(codexFirstImage)].CodexResult.Base64, gjson.GetBytes(vision, "input.0.content.1.image_url").String())
	require.Equal(t, 1, strings.Count(string(vision), "base64,"))
	require.Contains(t, string(vision), "请指出箭头方向。")
	for _, s := range []string{"PRIVATE_CONTEXT", "prior-turn", "previous_response_id", codexSecondImage, "sub2api_generate_image"} {
		require.NotContains(t, string(vision), s)
	}
	require.False(t, gjson.GetBytes(vision, "store").Bool())
	require.Equal(t, "箭头朝右。", gjson.GetBytes(raw, "output.0.content.0.text").String())
	require.Equal(t, 38, int(gjson.GetBytes(raw, "usage.total_tokens").Int()))
	require.Len(t, res.TurnUsages, 2)
	require.Equal(t, 30, res.Usage.InputTokens)
	require.Equal(t, 0, res.ImageCount)
	require.True(t, strings.HasPrefix(res.ResponseID, "resp_img_"))
	codexFollowupHTTP(t, b, key, []byte(fmt.Sprintf(`{"model":"gpt-5.5","input":"收到","previous_response_id":%q}`, res.ResponseID)))
	require.Len(t, up.bodies, 3)
	require.Equal(t, "resp_plan", gjson.GetBytes(up.bodies[2], "previous_response_id").String())
	require.Equal(t, "user", gjson.GetBytes(up.bodies[2], "input.1.role").String())
	require.NotContains(t, string(up.bodies[2]), "base64,")
	require.NotContains(t, string(up.bodies[2]), "resp_vision")
	require.NotContains(t, string(raw), "base64,")
}

func TestCodexImageFollowupEditAfterInterveningText(t *testing.T) {
	b, key, r, store, up := newCodexFollowup(t, codexFollowupAnswer("resp_ordinary", "收到"), codexFollowupPlan("edit", codexSecondImage))
	codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage, codexSecondImage))
	_, raw := codexFollowupHTTP(t, b, key, []byte(`{"model":"gpt-5.5","input":"改第二张","previous_response_id":"resp_ordinary"}`))
	require.Len(t, up.bodies, 2)
	require.Equal(t, "resp_ordinary", gjson.GetBytes(up.bodies[1], "previous_response_id").String())
	require.Equal(t, "改第二张", gjson.GetBytes(up.bodies[1], "input").String())
	require.NotContains(t, string(up.bodies[1]), "base64,")
	require.Len(t, r.params, 1)
	require.Equal(t, ImageGenerationJobOperationEdit, r.params[0].Operation)
	require.Len(t, store.queued, 1)
	require.Equal(t, []string{"data:image/png;base64," + store.saved[CodexPreviewRef(codexSecondImage)].CodexResult.Base64}, store.queued[0].Images)
	require.Contains(t, string(raw), "data:image/")
	require.NotNil(t, store.saved[CodexPreviewRef(codexPreviewTestID)], "original should be retained for follow-ups without a configured web origin")
}

func TestCodexImageFollowupUnavailableNeverGenerates(t *testing.T) {
	for _, tc := range []string{"user", "key", "job", "expired", "missing", "status", "source", "invalid"} {
		t.Run(tc, func(t *testing.T) {
			b, key, r, store, up := newCodexFollowup(t, codexFollowupPlan("edit", codexFirstImage))
			job := r.originals[codexFirstImage]
			switch tc {
			case "user":
				job.UserID = int64Pointer(key.UserID + 1)
			case "key":
				job.APIKeyID = int64Pointer(key.ID + 1)
			case "job":
				job.JobID = codexSecondImage
			case "expired":
				old := time.Now().Add(-2 * time.Hour)
				job.CompletedAt = &old
			case "missing":
				delete(store.saved, CodexPreviewRef(codexFirstImage))
			case "status":
				job.Status = ImageGenerationJobStatusFailed
			case "source":
				job.Source = ImageGenerationJobSourceWorkbench
			case "invalid":
				store.saved[CodexPreviewRef(codexFirstImage)].CodexResult.Base64 = "bad"
			}
			_, raw := codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage))
			require.Len(t, up.bodies, 1)
			require.Empty(t, r.params)
			require.Empty(t, store.queued)
			require.Contains(t, string(raw), "重新上传")
			require.NotContains(t, string(raw), "base64,")
			if tc != "missing" && tc != "invalid" {
				require.Empty(t, store.reads)
			}
		})
	}
}

func TestCodexImageFollowupRefusesInventedAndAmbiguousSelections(t *testing.T) {
	for _, test := range []struct {
		name, action string
		refs         []string
	}{
		{"unknown ID", "inspect", []string{codexSecondImage}},
		{"mixed ID", "edit", []string{codexFirstImage, codexSecondImage}},
		{"no action", "", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			b, key, r, store, up := newCodexFollowup(t, codexFollowupPlan(test.action, test.refs...))
			_, raw := codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage))
			require.Len(t, up.bodies, 1)
			require.Empty(t, r.lookups)
			require.Empty(t, store.reads)
			require.Empty(t, r.params)
			require.Contains(t, string(raw), "没有提交生图任务")
		})
	}
	for _, test := range []struct {
		action string
		refs   []string
	}{
		{"inspect", nil}, {"edit", nil}, {"generate", []string{codexFirstImage}}, {"unknown", nil},
		{"edit", []string{codexFirstImage, codexFirstImage}}, {"inspect", []string{"https://fake.test/1.png"}},
		{"inspect", []string{codexFirstImage, codexSecondImage, codexPreviewTestID, codexFirstImage, codexSecondImage}},
	} {
		_, found, err := extractCodexDedicatedImagePlan([]byte(codexFollowupPlan(test.action, test.refs...)), []byte(`{"stream":false}`))
		require.True(t, found)
		require.Error(t, err)
	}
}

func TestCodexImageFollowupIgnoresPastedImageReferences(t *testing.T) {
	summary := "[已生成图片 " + codexFirstImage + " · 示例]"
	for _, msg := range []any{
		gin.H{"role": "user", "content": summary},
		gin.H{"role": "assistant", "id": "msg_ordinary", "content": summary},
		gin.H{"role": "assistant", "type": "function_call_output", "content": summary},
		gin.H{"role": "assistant", "content": "代码引用 " + summary},
		gin.H{"role": "assistant", "content": []any{gin.H{"type": "input_text", "text": summary}}},
		gin.H{"type": "function_call_output", "output": "Image ID: " + codexFirstImage + "."},
	} {
		body, _ := json.Marshal(gin.H{"input": []any{msg}})
		require.Empty(t, collectCodexImageIDs(body, nil))
	}
	var ids []string
	for i := 0; i < codexHistoryLimit+2; i++ {
		ids = append(ids, fmt.Sprintf("imgjob_%032x", i))
	}
	body := NormalizeCodexPreviewHistory(codexFollowupBody(ids...))
	require.Equal(t, ids[2:], collectCodexImageIDs(body, nil))
	require.Equal(t, []string{codexFirstImage, codexSecondImage}, collectCodexImageIDs(NormalizeCodexPreviewHistory(codexFollowupBody(codexFirstImage, codexSecondImage, codexFirstImage)), []string{codexFirstImage}))
}

func TestCodexImageFollowupCrossInstanceScopeAndReplay(t *testing.T) {
	b, key, _, store, up := newCodexFollowup(t, codexFollowupPlan("inspect", codexSecondImage), codexFollowupAnswer("resp_vision", "敏感分析结果"), codexFollowupAnswer("resp_more", "好的"))
	cache := &codexDedicatedImageReplayStoreStub{values: map[string][]byte{}}
	b.replayStore = cache
	res, _ := codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage, codexSecondImage))
	record := string(cache.values[res.ResponseID])
	require.NotEmpty(t, record)
	for _, secret := range []string{"敏感分析结果", "请指出箭头方向", "base64,", "resp_vision", store.saved[CodexPreviewRef(codexSecondImage)].CodexResult.Base64} {
		require.NotContains(t, record, secret)
	}
	second := &CodexDedicatedImageBridge{replayStore: cache, payloads: store, gateway: b.gateway}
	body := []byte(fmt.Sprintf(`{"model":"gpt-5.5","previous_response_id":%q,"input":"请解释第二点"}`, res.ResponseID))
	for _, foreign := range []*APIKey{{UserID: key.UserID + 1, ID: key.ID}, {UserID: key.UserID, ID: key.ID + 1}, nil} {
		_, _, err := second.resolveDedicatedImageReplay(context.Background(), body, foreign)
		require.ErrorIs(t, err, ErrCodexDedicatedImageReplayNotFound)
	}
	require.Len(t, store.reads, 1)
	codexFollowupHTTP(t, second, key, body)
	require.Len(t, up.bodies, 3)
	require.Equal(t, "敏感分析结果", gjson.GetBytes(up.bodies[2], "input.0.output").String())
	require.Equal(t, codexSecondImage, gjson.GetBytes(up.bodies[2], "tools.0.parameters.properties.reference_image_ids.items.enum.1").String())
	require.NotContains(t, string(up.bodies[2]), "base64,")
	require.Equal(t, codexPreviewTTL, cache.ttl)
	require.NotContains(t, string(cache.values["resp_more"]), "敏感分析结果")
	delete(store.saved, codexInspectionRef(res.ResponseID))
	resolved, ids, err := second.resolveDedicatedImageReplay(context.Background(), body, key)
	require.NoError(t, err)
	require.Equal(t, []string{codexFirstImage, codexSecondImage}, ids)
	require.NotContains(t, string(resolved), "敏感分析结果")
	require.Contains(t, string(resolved), "Image inspection completed")
}

func TestCodexImageFollowupInspectStreamingAndWebSocket(t *testing.T) {
	for _, ws := range []bool{false, true} {
		t.Run(fmt.Sprintf("websocket-%t", ws), func(t *testing.T) {
			plan := "data: " + `{"type":"response.completed","response":` + codexFollowupPlan("inspect", codexSecondImage, codexFirstImage) + "}\n\ndata: [DONE]\n\n"
			answer := strings.Join([]string{
				`data: {"type":"response.output_text.delta","delta":"The arrow"}`,
				`data: {"type":"response.output_text.delta","delta":" points right."}`,
				`data: {"type":"response.completed","response":{"id":"resp_vision","output":[],"usage":{"input_tokens":13,"output_tokens":4}}}`,
				`data: [DONE]`, "",
			}, "\n\n")
			b, key, r, store, up := newCodexFollowup(t, plan, answer)
			body := bytes.ReplaceAll(codexFollowupBody(codexFirstImage, codexSecondImage), []byte(`"stream":false`), []byte(`"stream":true`))
			var raw []byte
			if ws {
				body = append([]byte(`{"type":"response.create","generate":true,`), body[1:]...)
				res, events, err := b.ForwardWebSocket(context.Background(), newOpenAIRejectedFieldTestContext(body), newOpenAIRejectedFieldTestAccount(), key, nil, body)
				require.NoError(t, err)
				require.True(t, res.OpenAIWSMode)
				require.True(t, res.wsReplayInputExists)
				require.Len(t, res.wsReplayInput, 2)
				require.Nil(t, res.codexImageDeliveryCleanup)
				replay, _ := json.Marshal(res.wsReplayInput)
				require.NotContains(t, string(replay), "base64,")
				require.Contains(t, string(replay), "inspect")
				require.Len(t, events, 9)
				raw = events[len(events)-1]
			} else {
				_, raw = codexFollowupHTTP(t, b, key, body)
			}
			require.Contains(t, string(raw), "The arrow points right.")
			require.NotContains(t, string(raw), "base64,")
			require.NotContains(t, string(raw), codexDedicatedImagePlannerToolName)
			require.Empty(t, r.params)
			require.Equal(t, []string{CodexPreviewRef(codexSecondImage), CodexPreviewRef(codexFirstImage)}, store.reads)
			require.Len(t, up.bodies, 2)
			require.Equal(t, 2, strings.Count(string(up.bodies[1]), "base64,"))
			require.False(t, gjson.GetBytes(up.bodies[1], "type").Exists())
			require.False(t, gjson.GetBytes(up.bodies[1], "tools").Exists())
		})
	}
}

func TestCodexImageFollowupInspectErrorCannotStartJob(t *testing.T) {
	for _, answer := range []string{codexFollowupPlan("generate"), codexFollowupAnswer("resp_vision", "data:image/jpeg;base64,SENSITIVE")} {
		b, key, r, _, up := newCodexFollowup(t, codexFollowupPlan("inspect", codexFirstImage), answer)
		_, raw := codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage))
		require.Len(t, up.bodies, 2)
		require.Empty(t, r.params)
		require.Contains(t, string(raw), "未能完成看图分析")
		require.NotContains(t, string(raw), "SENSITIVE")
	}
}

func TestCodexImageFollowupGenerateNeedsNoOriginal(t *testing.T) {
	b, key, r, store, up := newCodexFollowup(t, codexFollowupPlan("generate"))
	res, _ := codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage))
	require.Len(t, up.bodies, 1)
	require.Len(t, r.params, 1)
	require.Equal(t, ImageGenerationJobOperationGeneration, r.params[0].Operation)
	require.Len(t, store.queued, 1)
	require.Empty(t, store.queued[0].Images)
	require.NotContains(t, store.reads, CodexPreviewRef(codexFirstImage))
	replay, ok, err := b.dedicatedImageReplay(context.Background(), res.ResponseID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, []string{codexFirstImage, codexPreviewTestID}, replay.ImageIDs)
}

func TestCodexImageFollowupUsagePreservesPerTurnTiers(t *testing.T) {
	a := &OpenAIForwardResult{ServiceTier: stringPointer("priority"), UpstreamResponseServiceTier: "default", Duration: time.Second, Usage: OpenAIUsage{InputTokens: 13, OutputTokens: 4, CacheReadInputTokens: 3, TotalTokens: 17}}
	v := &OpenAIForwardResult{ServiceTier: stringPointer("flex"), UpstreamResponseServiceTier: "flex", Duration: 3 * time.Second, Usage: OpenAIUsage{InputTokens: 51, OutputTokens: 13, ImageInputTokens: 35, CacheReadInputTokens: 8, TotalTokens: 64}}
	mergeCodexImageUsage(a, v)
	require.Equal(t, 81, a.Usage.TotalTokens)
	require.Equal(t, 35, a.Usage.ImageInputTokens)
	require.Equal(t, 11, a.Usage.CacheReadInputTokens)
	require.Equal(t, 4*time.Second, a.Duration)
	require.Len(t, a.TurnUsages, 2)
	require.Equal(t, "priority", a.TurnUsages[0].RequestedServiceTier)
	require.Equal(t, "default", a.TurnUsages[0].ObservedServiceTier)
	require.Equal(t, "flex", a.TurnUsages[1].ObservedServiceTier)
	require.True(t, a.TurnUsages[1].HasTurnServiceTier)
}

func TestCodexImageFollowupShortEditResolvesOnlyImageReferences(t *testing.T) {
	for _, prompt := range []string{"把刚才那张图改成蓝色", "修改之前的图片，让背景透明", "Make the previous image blue."} {
		plan := &codexDedicatedImagePlan{Action: "edit", ReferenceImageIDs: []string{codexFirstImage}, Prompt: prompt}
		require.NoError(t, normalizeAndValidateCodexDedicatedImagePlan(plan))
		require.Contains(t, plan.Prompt, prompt)
	}
	for _, action := range []string{"edit", "generate"} {
		plan := &codexDedicatedImagePlan{Action: action, Prompt: "按之前讨论的内容修改图片"}
		if action == "edit" {
			plan.ReferenceImageIDs = []string{codexFirstImage}
		}
		require.ErrorContains(t, normalizeAndValidateCodexDedicatedImagePlan(plan), "unexpanded conversation reference")
	}
}

func TestCodexImageFollowupInspectDropsTurnHeaders(t *testing.T) {
	b, key, _, _, up := newCodexFollowup(t, codexFollowupPlan("inspect", codexFirstImage), codexFollowupAnswer("resp_vision", "已读图"))
	body := codexFollowupBody(codexFirstImage)
	c := newOpenAIRejectedFieldTestContext(body)
	c.Request.Header.Set("X-Codex-Turn-State", "prior-state")
	c.Request.Header.Set("X-Codex-Turn-Metadata", "prior-metadata")
	c.Request.Header.Set("Idempotency-Key", "prior-key")
	_, err := b.Forward(context.Background(), c, newOpenAIRejectedFieldTestAccount(), key, nil, body)
	require.NoError(t, err)
	require.Len(t, up.requests, 2)
	for _, header := range []string{"X-Codex-Turn-State", "X-Codex-Turn-Metadata", "Idempotency-Key"} {
		require.Empty(t, up.requests[1].Header.Get(header))
		require.NotEmpty(t, c.Request.Header.Get(header))
	}
}

func TestCodexImageFollowupInspectRejectsIncompleteOutput(t *testing.T) {
	for _, status := range []string{"failed", "incomplete", "cancelled"} {
		answer := strings.Replace(codexFollowupAnswer("resp_vision", "不完整的看图结果"), `"status":"completed"`, `"status":"`+status+`"`, 1)
		b, key, r, _, _ := newCodexFollowup(t, codexFollowupPlan("inspect", codexFirstImage), answer)
		_, raw := codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage))
		require.Contains(t, string(raw), "未能完成看图分析")
		require.NotContains(t, string(raw), "不完整的看图结果")
		require.Empty(t, r.params)
	}
}

func TestCodexImageFollowupFailedPlanDoesNotSubmitPartialEdit(t *testing.T) {
	plan := codexFollowupPlan("edit", codexFirstImage)
	item := gjson.Get(plan, "output.0").Raw
	for _, status := range []string{"incomplete", "failed", "cancelled"} {
		raw := "data: " + `{"type":"response.output_item.done","item":` + item + "}\n\ndata: " + `{"type":"response.` + status + `","response":{"status":"` + status + `"}}` + "\n\n"
		_, found, err := extractCodexDedicatedImagePlan([]byte(raw), []byte(`{"stream":true}`))
		require.True(t, found)
		require.Error(t, err)
	}
}
