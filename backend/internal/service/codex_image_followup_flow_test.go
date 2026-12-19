package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Drive the real durable worker while the synchronous bridge is waiting. This
// keeps the test deterministic without sleeps, external queues or credentials.
type codexEditFlowRepo struct {
	*imageGenerationFlowRepo
	original *ImageGenerationJob
	worker   *ImageGenerationWorker
}

func (r *codexEditFlowRepo) GetImageGenerationJobForOwner(ctx context.Context, uid, kid int64, id string) (*ImageGenerationJob, error) {
	if id == r.original.JobID && uid == *r.original.UserID && kid == *r.original.APIKeyID {
		return r.original, nil
	}
	for i := 0; i < 5 && r.job != nil && r.job.Status != ImageGenerationJobStatusCompleted && r.job.Status != ImageGenerationJobStatusFailed; i++ {
		if err := r.worker.RunOnce(ctx); err != nil {
			return nil, err
		}
	}
	return r.imageGenerationFlowRepo.GetImageGenerationJobForOwner(ctx, uid, kid, id)
}

func TestCodexImageFollowupDurableEditUsesOriginalOnce(t *testing.T) {
	b, key, prior, store, planner := newCodexFollowup(t, codexFollowupPlan("edit", codexFirstImage))
	original := store.saved[CodexPreviewRef(codexFirstImage)].CodexResult.Base64
	output := base64.StdEncoding.EncodeToString(codexPreviewTestPNG(96, 72))
	type call struct {
		path, auth, async string
		request           CangyuanImageRequest
	}
	calls := make(chan call, 10)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		c := call{path: req.Method + " " + req.URL.Path, auth: req.Header.Get("Authorization"), async: req.Header.Get("X-New-Api-Async")}
		if req.Method == http.MethodPost {
			if err := json.NewDecoder(req.Body).Decode(&c.request); err != nil {
				w.WriteHeader(400)
				return
			}
		}
		calls <- c
		switch c.path {
		case "POST /v1/images/edits":
			_, _ = fmt.Fprint(w, `{"task_id":"edit-111","status":"queued"}`)
		case "GET /v1/images/tasks/edit-111":
			_, _ = fmt.Fprint(w, `{"task_id":"edit-111","status":"completed","data":[{"b64_json":"`+output+`"}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	adapter, err := NewCangyuanImageAdapter(server.URL, "local-test-only", server.Client())
	require.NoError(t, err)
	// Exercise the official channel serialization against loopback only.
	adapter.official, adapter.catalog = true, testImageCatalog
	account := imageOnlyTestAccount()
	account.ID = 707
	accounts := &imageWorkerAccountSelector{account: account}
	billing := &imageWorkerBilling{}
	repo := &codexEditFlowRepo{imageGenerationFlowRepo: &imageGenerationFlowRepo{imageWorkerRepo: &imageWorkerRepo{}}, original: prior.originals[codexFirstImage]}
	repo.worker = NewImageGenerationWorker(repo, store, &imageWorkerResultStore{}, billing, accounts, &imageWorkerProviderFactory{client: adapter}, ImageGenerationWorkerOptions{LeaseDuration: time.Hour})
	b.repo = repo
	b.orchestrator = NewImageGenerationOrchestrator(repo, store, time.Hour)
	result, raw := codexFollowupHTTP(t, b, key, codexFollowupBody(codexFirstImage))
	require.Len(t, planner.bodies, 1)
	require.NotContains(t, string(planner.bodies[0]), "base64,")
	require.Equal(t, 0, result.ImageCount)
	require.Equal(t, ImageGenerationJobOperationEdit, repo.job.Operation)
	require.Equal(t, ImageGenerationJobStatusCompleted, repo.job.Status)
	require.Equal(t, int64(707), *repo.job.AccountID)
	require.Equal(t, 1, accounts.selectCalls)
	require.Equal(t, 1, billing.settleCalls)
	require.Len(t, calls, 2)
	post, poll := <-calls, <-calls
	require.Equal(t, "POST /v1/images/edits", post.path)
	require.Equal(t, "Bearer local-test-only", post.auth)
	require.Equal(t, "true", post.async)
	require.True(t, strings.HasPrefix(post.request.Model, CangyuanImageBaseModel+"@"))
	require.Equal(t, "改为蓝色背景，保留原图中的细节。", post.request.Prompt)
	require.Equal(t, []string{"data:image/png;base64," + original}, post.request.Images)
	require.Equal(t, "GET /v1/images/tasks/edit-111", poll.path)
	require.Equal(t, output, store.saved[CodexPreviewRef(repo.job.JobID)].CodexResult.Base64)
	require.Equal(t, original, store.saved[CodexPreviewRef(codexFirstImage)].CodexResult.Base64)
	require.Nil(t, store.saved[*repo.job.PayloadObjectRef])
	require.Contains(t, gjson.GetBytes(raw, "output.0.content.0.text").String(), repo.job.JobID)
	require.NotContains(t, string(raw), original)
	require.ErrorIs(t, repo.worker.RunOnce(context.Background()), ErrImageGenerationWorkerIdle)
	require.Empty(t, calls)
}

func TestCodexImageFollowupInspectScalesLargeImagesOnlyForVision(t *testing.T) {
	b, key, _, store, _ := newCodexFollowup(t, codexFollowupPlan("inspect", codexFirstImage))
	data := codexPreviewTestPNG(2048, 1024)
	original := base64.StdEncoding.EncodeToString(data)
	store.saved[CodexPreviewRef(codexFirstImage)].CodexResult.Base64 = original
	b.maxReadBytes = 64 << 20
	ids := []string{codexFirstImage}
	plan := &codexDedicatedImagePlan{ReferenceImageIDs: ids, Action: "inspect"}
	refs, msg := b.loadCodexReferences(context.Background(), key, plan, ids)
	require.Empty(t, msg)
	require.Len(t, refs, 1)
	resized, err := normalizeCodexImageBase64(refs[0], codexInspectMaxBytes)
	require.NoError(t, err)
	w, h, err := parseCangyuanImageSize(resized.ActualSize)
	require.NoError(t, err)
	require.LessOrEqual(t, w, codexInspectMaxEdge)
	require.Equal(t, w, 2*h)
	plan.Action = "edit"
	refs, msg = b.loadCodexReferences(context.Background(), key, plan, ids)
	require.Empty(t, msg)
	require.Equal(t, []string{"data:image/png;base64," + original}, refs)
	require.Equal(t, original, store.saved[CodexPreviewRef(codexFirstImage)].CodexResult.Base64)
}
