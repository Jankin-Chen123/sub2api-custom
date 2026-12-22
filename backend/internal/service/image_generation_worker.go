package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrImageGenerationWorkerIdle = errors.New("no image generation job is ready")

type CangyuanImageClient interface {
	SubmitGeneration(ctx context.Context, request CangyuanImageRequest) (*CangyuanImageResult, error)
	SubmitEdit(ctx context.Context, request CangyuanImageRequest) (*CangyuanImageResult, error)
	PollGeneration(ctx context.Context, upstreamTaskID string) (*CangyuanImageResult, error)
	PollEdit(ctx context.Context, upstreamTaskID string) (*CangyuanImageResult, error)
}

type ImageGenerationWorkerOptions struct {
	LeaseDuration     time.Duration
	PollInterval      time.Duration
	RetryDelay        time.Duration
	IdleDelay         time.Duration
	RecoveryInterval  time.Duration
	PayloadTTL        time.Duration
	MaxOutputBytes    int64
	MaxSubmitAttempts int
	RecoveryLimit     int
	Now               func() time.Time
}

type ImageGenerationWorker struct {
	repo               ImageGenerationJobRepository
	payloads           ImageGenerationPayloadStore
	results            ImageGenerationResultStore
	billing            ImageGenerationBilling
	accounts           ImageGenerationAccountSelector
	providers          ImageGenerationProviderFactory
	queue              *ImageGenerationQueueController
	resolveCodexResult func(context.Context, CangyuanImageData, int64) (*CodexImageResult, error)
	opts               ImageGenerationWorkerOptions
}

func NewImageGenerationWorker(
	repo ImageGenerationJobRepository,
	payloads ImageGenerationPayloadStore,
	results ImageGenerationResultStore,
	billing ImageGenerationBilling,
	accounts ImageGenerationAccountSelector,
	providers ImageGenerationProviderFactory,
	opts ImageGenerationWorkerOptions,
) *ImageGenerationWorker {
	return &ImageGenerationWorker{
		repo: repo, payloads: payloads, results: results, billing: billing,
		accounts: accounts, providers: providers, resolveCodexResult: resolveCodexImageResult,
		opts: normalizeImageGenerationWorkerOptions(opts),
	}
}

// SetQueueController keeps direct worker construction backwards compatible
// while allowing the application wiring to inject the server-wide guard.
func (w *ImageGenerationWorker) SetQueueController(queue *ImageGenerationQueueController) {
	if w != nil {
		w.queue = queue
	}
}

func normalizeImageGenerationWorkerOptions(opts ImageGenerationWorkerOptions) ImageGenerationWorkerOptions {
	if opts.LeaseDuration <= 0 {
		opts.LeaseDuration = time.Minute
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = 2 * time.Second
	}
	if opts.RetryDelay <= 0 {
		opts.RetryDelay = 10 * time.Second
	}
	if opts.IdleDelay <= 0 {
		opts.IdleDelay = 500 * time.Millisecond
	}
	if opts.RecoveryInterval <= 0 {
		opts.RecoveryInterval = time.Minute
	}
	if opts.PayloadTTL <= 0 {
		opts.PayloadTTL = 6 * time.Hour
	}
	if opts.MaxOutputBytes <= 0 || opts.MaxOutputBytes > cangyuanImageOutputMaxBytes {
		opts.MaxOutputBytes = cangyuanImageOutputMaxBytes
	}
	if opts.MaxSubmitAttempts <= 0 {
		opts.MaxSubmitAttempts = 3
	}
	if opts.RecoveryLimit <= 0 {
		opts.RecoveryLimit = 100
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return opts
}

func (w *ImageGenerationWorker) RunOnce(ctx context.Context) error {
	if w == nil || w.repo == nil || w.payloads == nil || w.results == nil || w.billing == nil || w.accounts == nil || w.providers == nil {
		return errors.New("image generation worker is not fully configured")
	}
	now := w.opts.Now()
	job, err := w.repo.ClaimNextImageGenerationJob(ctx, now, w.opts.LeaseDuration)
	if errors.Is(err, ErrImageGenerationJobNotFound) {
		return ErrImageGenerationWorkerIdle
	}
	if err != nil {
		return err
	}
	if job == nil {
		return ErrImageGenerationWorkerIdle
	}
	recordImageGenerationClaimed()
	defer recordImageGenerationClaimFinished()

	processCtx, cancel := context.WithCancel(ctx)
	stopLease := make(chan struct{})
	leaseDone := make(chan error, 1)
	go w.renewLease(processCtx, cancel, job, stopLease, leaseDone)
	processErr := w.processClaim(processCtx, job)
	close(stopLease)
	leaseErr := <-leaseDone
	cancel()
	if processErr != nil {
		return processErr
	}
	return leaseErr
}

func (w *ImageGenerationWorker) renewLease(ctx context.Context, cancel context.CancelFunc, job *ImageGenerationJob, stop <-chan struct{}, done chan<- error) {
	interval := w.opts.LeaseDuration / 3
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			done <- nil
			return
		case <-ctx.Done():
			done <- nil
			return
		case <-ticker.C:
			if err := w.repo.RenewImageGenerationJobLease(ctx, job.JobID, job.ClaimVersion, w.opts.Now().Add(w.opts.LeaseDuration)); err != nil {
				recordImageGenerationClaimLeaseRenewalFailure()
				cancel()
				done <- err
				return
			}
		}
	}
}

func (w *ImageGenerationWorker) processClaim(ctx context.Context, job *ImageGenerationJob) error {
	switch job.Status {
	case ImageGenerationJobStatusCreated:
		return w.prepare(ctx, job)
	case ImageGenerationJobStatusSubmitting:
		return w.submit(ctx, job)
	case ImageGenerationJobStatusPolling, ImageGenerationJobStatusSubmitted:
		return w.poll(ctx, job)
	case ImageGenerationJobStatusStoring:
		return w.storeAndSettle(ctx, job)
	case ImageGenerationJobStatusSettling:
		payload, err := w.loadPayload(ctx, job)
		if err != nil && !errors.Is(err, ErrImageGenerationPayloadNotFound) {
			return w.retry(ctx, job, ImageGenerationJobStatusSettling, "image_settlement_failed", "image price snapshot temporarily unavailable")
		}
		return w.settleWithPayload(ctx, job, payload)
	default:
		return fmt.Errorf("unsupported claimed image generation status %q", job.Status)
	}
}

func (w *ImageGenerationWorker) prepare(ctx context.Context, job *ImageGenerationJob) error {
	if _, err := w.loadPayload(ctx, job); err != nil {
		return w.fail(ctx, job, "image_payload_unavailable", "image request payload is unavailable")
	}
	if err := w.billing.Hold(ctx, job); err != nil {
		return w.retry(ctx, job, ImageGenerationJobStatusCreated, "image_hold_failed", "image balance hold is temporarily unavailable")
	}
	heldCost := job.HeldCost
	if job.BillingType == BillingTypeSubscription {
		heldCost = 0
	} else if heldCost <= 0 {
		heldCost = job.EstimatedCost
	}
	return w.repo.QueueImageGenerationJob(ctx, job.JobID, job.ClaimVersion, heldCost, w.opts.Now())
}

func (w *ImageGenerationWorker) submit(ctx context.Context, job *ImageGenerationJob) error {
	payload, err := w.loadPayload(ctx, job)
	if err != nil {
		return w.fail(ctx, job, "image_payload_unavailable", err.Error())
	}
	if w.queue != nil {
		acquired, acquireErr := w.queue.Acquire(ctx, job.JobID)
		if acquireErr != nil {
			return w.retry(ctx, job, ImageGenerationJobStatusQueued, "image_queue_unavailable", "image generation capacity is temporarily unavailable")
		}
		if !acquired {
			return w.retry(ctx, job, ImageGenerationJobStatusQueued, "image_queue_full", "another image generation task is still running")
		}
	}
	var lease *ImageGenerationAccountLease
	if selector, ok := w.accounts.(*DedicatedImageAccountSelector); ok {
		lease, err = selector.selectForSource(ctx, job, payload.Request)
	} else {
		lease, err = w.accounts.Select(ctx, job)
	}
	if errors.Is(err, errCyWithdrawn) {
		return w.fail(ctx, job, "image_invalid_channel", "the requested image channel is no longer enabled")
	}
	if err != nil {
		recordImageGenerationProviderUnavailable()
		return w.retry(ctx, job, ImageGenerationJobStatusQueued, "image_provider_unavailable", "no dedicated image provider is currently available")
	}
	if lease == nil || lease.Account == nil {
		recordImageGenerationProviderUnavailable()
		return w.retry(ctx, job, ImageGenerationJobStatusQueued, "image_provider_unavailable", "no dedicated image provider is currently available")
	}
	if lease.Release != nil {
		defer lease.Release()
	}
	account := lease.Account
	upstreamModel, err := resolveCangyuanImageModel(account, job.PublicModel, lease.ImageOnly)
	if err != nil {
		return w.fail(ctx, job, "image_model_not_allowed", "the selected image account does not map the requested Cangyuan model")
	}
	request := payload.Request
	if request.SourceID != "" && (!isOfficialCangyuanBaseURL(account.GetCredential("base_url")) || upstreamModel != request.Model || account.GetModelMapping()[request.Model] != request.Model) {
		return w.fail(ctx, job, "image_model_not_allowed", "selected account cannot use this image source")
	}
	if tier, legacy := CangyuanImageModelTier(request.Model); legacy && cangyuanBaseModel(upstreamModel) == upstreamModel {
		request.Size = CangyuanTierSize(tier, request.Size)
	}
	request.Model = upstreamModel
	client, err := w.providers.ForAccount(account, lease.ImageOnly)
	if err != nil {
		return w.fail(ctx, job, "image_provider_config_invalid", "the selected image provider configuration is invalid")
	}
	var result *CangyuanImageResult
	recordImageGenerationSubmission()
	upstreamStartedAt := time.Now()
	if job.Operation == ImageGenerationJobOperationEdit {
		result, err = client.SubmitEdit(ctx, request)
	} else {
		result, err = client.SubmitGeneration(ctx, request)
	}
	recordImageGenerationUpstreamLatency(upstreamStartedAt)
	if err != nil {
		return w.handleSubmitError(ctx, job, err)
	}
	if result == nil {
		return w.handleSubmitError(ctx, job, errors.New("image upstream returned an empty response"))
	}
	if result.Failed {
		recordImageGenerationUpstreamError()
		return w.fail(ctx, job, "image_upstream_rejected", "image upstream reported a failed task")
	}
	if result.Completed && len(result.Data) > 0 {
		payload.PendingResult = result
		if err := w.payloads.Save(ctx, *job.PayloadObjectRef, payload, w.opts.PayloadTTL); err != nil {
			// The upstream may already have generated and charged for the image.
			// Never resubmit when the completed output could not be persisted.
			return w.markSubmissionUnknown(ctx, job, "image_result_payload_failed", "completed image output could not be durably staged")
		}
		if err := w.repo.MarkImageGenerationJobStoringFromSubmission(ctx, job.JobID, job.ClaimVersion, account.ID, upstreamModel, "", w.opts.Now()); err != nil {
			return err
		}
		job.Status = ImageGenerationJobStatusStoring
		job.AccountID = int64Pointer(account.ID)
		job.UpstreamModel = stringPointer(upstreamModel)
		return w.storeAndSettle(ctx, job)
	}
	if strings.TrimSpace(result.UpstreamTaskID) == "" {
		return w.markSubmissionUnknown(ctx, job, "image_submission_unknown", "image upstream acceptance could not be determined")
	}
	return w.repo.MarkImageGenerationJobSubmitted(ctx, job.JobID, job.ClaimVersion, account.ID, upstreamModel, result.UpstreamTaskID, w.opts.Now())
}

func resolveCangyuanImageModel(account *Account, requestedModel string, imageOnly bool) (string, error) {
	if account == nil || strings.TrimSpace(requestedModel) == "" {
		return "", errors.New("image account and requested model are required")
	}
	upstreamModel, matched := account.ResolveMappedModel(requestedModel)
	if imageOnly && account.IsImageOnly() && !matched && cangyuanBaseModel(requestedModel) != requestedModel {
		upstreamModel, matched = account.ResolveMappedModel(cangyuanBaseModel(requestedModel))
	}
	if !matched || strings.TrimSpace(upstreamModel) == "" {
		return "", errors.New("requested image model is not mapped")
	}
	if !imageOnly && !account.SupportsCangyuanImageFallback() {
		return "", errors.New("general fallback account is not Cangyuan-compatible")
	}
	if !IsCangyuanImageModel(upstreamModel) {
		return "", errors.New("mapped model is not a supported Cangyuan image model")
	}
	return strings.TrimSpace(upstreamModel), nil
}

func (w *ImageGenerationWorker) handleSubmitError(ctx context.Context, job *ImageGenerationJob, err error) error {
	recordImageGenerationUpstreamError()
	var adapterErr *CangyuanAdapterError
	if errors.As(err, &adapterErr) && adapterErr != nil {
		if adapterErr.SubmissionUnknown {
			return w.markSubmissionUnknown(ctx, job, adapterErr.Code, "image submission outcome is unknown")
		}
		if adapterErr.Retryable && job.AttemptCount < w.opts.MaxSubmitAttempts {
			return w.retry(ctx, job, ImageGenerationJobStatusQueued, adapterErr.Code, "image provider temporarily rejected the submission")
		}
		if adapterErr.Code == "image_reference_upload_failed" {
			return w.fail(ctx, job, adapterErr.Code, "Reference upload failed before image submission. Please try again.")
		}
		if adapterErr.Code == "image_invalid_reference" {
			return w.fail(ctx, job, adapterErr.Code, cangyuanReferenceRejectedMessage)
		}
		return w.fail(ctx, job, adapterErr.Code, "image provider rejected the submission")
	}
	return w.markSubmissionUnknown(ctx, job, "image_submission_unknown", "image submission outcome is unknown")
}

func (w *ImageGenerationWorker) poll(ctx context.Context, job *ImageGenerationJob) error {
	if job.AccountID == nil || job.UpstreamTaskID == nil {
		return w.markSubmissionUnknown(ctx, job, "image_task_binding_missing", "submitted image task lost its upstream binding")
	}
	if w.queue != nil {
		renewed, renewErr := w.queue.Renew(ctx, job.JobID)
		if renewErr != nil {
			return w.retry(ctx, job, ImageGenerationJobStatusPolling, "image_queue_unavailable", "image generation capacity is temporarily unavailable")
		}
		if !renewed {
			return w.retry(ctx, job, ImageGenerationJobStatusPolling, "image_queue_full", "image generation capacity is temporarily full")
		}
	}
	account, err := w.accounts.GetBoundAccount(ctx, *job.AccountID)
	if err != nil {
		return w.retry(ctx, job, ImageGenerationJobStatusPolling, "image_bound_account_unavailable", "the bound image account is temporarily unavailable")
	}
	if leaser, ok := w.accounts.(imageGenerationExecutionLeaser); ok {
		release, acquired, leaseErr := leaser.AcquireExecution(ctx, job, *job.AccountID)
		if leaseErr != nil {
			return w.retry(ctx, job, ImageGenerationJobStatusPolling, "image_provider_unavailable", "image concurrency service is temporarily unavailable")
		}
		if !acquired {
			return w.retry(ctx, job, ImageGenerationJobStatusPolling, "image_provider_busy", "the bound image provider is at its concurrency limit")
		}
		if release != nil {
			defer release()
		}
	}
	client, err := w.providers.ForAccount(account, false)
	if err != nil {
		recordImageGenerationProviderUnavailable()
		return w.retry(ctx, job, ImageGenerationJobStatusPolling, "image_bound_account_unavailable", "the bound image account could not be initialized")
	}
	var result *CangyuanImageResult
	recordImageGenerationPoll()
	upstreamStartedAt := time.Now()
	if job.Operation == ImageGenerationJobOperationEdit {
		result, err = client.PollEdit(ctx, *job.UpstreamTaskID)
	} else {
		result, err = client.PollGeneration(ctx, *job.UpstreamTaskID)
	}
	recordImageGenerationUpstreamLatency(upstreamStartedAt)
	if err != nil {
		recordImageGenerationUpstreamError()
		var adapterErr *CangyuanAdapterError
		if errors.As(err, &adapterErr) && adapterErr != nil && adapterErr.Retryable {
			return w.retry(ctx, job, ImageGenerationJobStatusPolling, adapterErr.Code, "image provider polling is temporarily unavailable")
		}
		code := "image_upstream_rejected"
		if adapterErr != nil && strings.TrimSpace(adapterErr.Code) != "" {
			code = adapterErr.Code
		}
		if code == "image_invalid_reference" {
			return w.fail(ctx, job, code, cangyuanReferenceRejectedMessage)
		}
		return w.fail(ctx, job, code, "image provider polling failed")
	}
	if result == nil {
		recordImageGenerationUpstreamError()
		return w.retry(ctx, job, ImageGenerationJobStatusPolling, "image_upstream_invalid_response", "image provider returned an empty polling response")
	}
	if result.Failed {
		recordImageGenerationUpstreamError()
		return w.fail(ctx, job, "image_upstream_rejected", "image upstream reported a failed task")
	}
	if !result.Completed || len(result.Data) == 0 {
		return w.repo.ScheduleImageGenerationJobPoll(ctx, job.JobID, job.ClaimVersion, w.opts.Now().Add(w.opts.PollInterval))
	}
	payload, err := w.loadPayload(ctx, job)
	if err != nil {
		// Once an upstream task ID exists the original prompt is no longer
		// required for polling. Redis loss can therefore be repaired by staging
		// the completed result into a fresh encrypted payload.
		payload = &ImageGenerationPayload{}
	}
	payload.PendingResult = result
	if err := w.payloads.Save(ctx, *job.PayloadObjectRef, payload, w.opts.PayloadTTL); err != nil {
		return w.retry(ctx, job, ImageGenerationJobStatusPolling, "image_result_payload_failed", "completed image output could not be durably staged")
	}
	if err := w.repo.MarkImageGenerationJobStoring(ctx, job.JobID, job.ClaimVersion, ""); err != nil {
		return err
	}
	job.Status = ImageGenerationJobStatusStoring
	return w.storeAndSettle(ctx, job)
}

func (w *ImageGenerationWorker) storeAndSettle(ctx context.Context, job *ImageGenerationJob) error {
	payload, err := w.loadPayload(ctx, job)
	if err != nil || payload.PendingResult == nil || len(payload.PendingResult.Data) == 0 {
		if job.AccountID != nil && job.UpstreamTaskID != nil {
			// Querying the same bound task is safe; it does not generate a second
			// image. This repairs a Redis loss between polling and object storage.
			return w.retry(ctx, job, ImageGenerationJobStatusPolling, "image_result_payload_missing", "completed image output will be queried again from the bound task")
		}
		// A synchronous response has no task ID to query again. Its submission
		// may already have been billed upstream, so never resubmit automatically.
		return w.markSubmissionUnknown(ctx, job, "image_result_payload_missing", "synchronous image output was lost before object storage")
	}
	if job.Source == ImageGenerationJobSourceCodex {
		return w.stageCodexResultAndSettle(ctx, job, payload)
	}
	refs, actualSize, err := w.results.Store(ctx, job.JobID, payload.PendingResult.Data)
	if err != nil {
		recordImageGenerationStorageFailure()
		return w.retry(ctx, job, ImageGenerationJobStatusStoring, "image_storage_failed", "completed image output could not be stored")
	}
	if err := w.repo.MarkImageGenerationJobSettling(ctx, job.JobID, job.ClaimVersion, refs, actualSize, w.opts.Now()); err != nil {
		return err
	}
	job.Status = ImageGenerationJobStatusSettling
	job.ResultObjectRefs = append([]string(nil), refs...)
	job.ActualSize = stringPointer(actualSize)
	return w.settleWithPayload(ctx, job, payload)
}

func (w *ImageGenerationWorker) stageCodexResultAndSettle(ctx context.Context, job *ImageGenerationJob, payload *ImageGenerationPayload) error {
	if payload == nil || payload.PendingResult == nil || len(payload.PendingResult.Data) != 1 {
		return w.markSubmissionUnknown(ctx, job, "image_result_payload_missing", "completed Codex image output was lost before delivery")
	}
	item := payload.PendingResult.Data[0]
	resolver := w.resolveCodexResult
	if resolver == nil {
		resolver = resolveCodexImageResult
	}
	result, err := resolver(ctx, item, w.opts.MaxOutputBytes)
	if err != nil {
		return w.fail(ctx, job, "image_upstream_invalid_response", "Codex image provider returned invalid image data")
	}
	payload.CodexResult = result
	payload.PendingResult = nil
	if err := w.payloads.Save(ctx, *job.PayloadObjectRef, payload, w.opts.PayloadTTL); err != nil {
		return w.retry(ctx, job, ImageGenerationJobStatusStoring, "image_result_payload_failed", "Codex image output could not be durably staged")
	}
	if err := w.repo.MarkImageGenerationJobSettling(ctx, job.JobID, job.ClaimVersion, []string{}, result.ActualSize, w.opts.Now()); err != nil {
		return err
	}
	job.Status = ImageGenerationJobStatusSettling
	job.ResultObjectRefs = []string{}
	job.ActualSize = stringPointer(result.ActualSize)
	return w.settleWithPayload(ctx, job, payload)
}

func (w *ImageGenerationWorker) settleWithPayload(ctx context.Context, job *ImageGenerationJob, payload *ImageGenerationPayload) error {
	actualCost, err := w.billing.Settle(ctx, cangyuanSettlementJob(job, payload))
	if err != nil {
		recordImageGenerationSettlementFailure()
		return w.retry(ctx, job, ImageGenerationJobStatusSettling, "image_settlement_failed", "image billing settlement is temporarily unavailable")
	}
	if err := w.repo.MarkImageGenerationJobCompleted(ctx, job.JobID, job.ClaimVersion, actualCost, w.opts.Now()); err != nil {
		return err
	}
	recordImageGenerationTerminal(ImageGenerationJobStatusCompleted)
	w.releaseQueueSlot(job)
	if job.Source != ImageGenerationJobSourceCodex {
		w.deletePayloadBestEffort(ctx, job)
	}
	return nil
}

func (w *ImageGenerationWorker) fail(ctx context.Context, job *ImageGenerationJob, code, message string) error {
	if err := w.billing.Release(ctx, job); err != nil {
		return w.retry(ctx, job, retryStatusForImageGenerationJob(job.Status), "image_hold_release_failed", "image balance hold release is temporarily unavailable")
	}
	if err := w.repo.MarkImageGenerationJobFailed(ctx, job.JobID, job.ClaimVersion, code, message, w.opts.Now()); err != nil {
		return err
	}
	recordImageGenerationTerminal(ImageGenerationJobStatusFailed)
	w.releaseQueueSlot(job)
	w.deletePayloadBestEffort(ctx, job)
	return nil
}

func (w *ImageGenerationWorker) markSubmissionUnknown(ctx context.Context, job *ImageGenerationJob, code, message string) error {
	err := w.repo.MarkImageGenerationJobSubmissionUnknown(ctx, job.JobID, job.ClaimVersion, code, message, w.opts.Now())
	if err == nil {
		recordImageGenerationTerminal(ImageGenerationJobStatusSubmissionUnknown)
		// submission_unknown is terminal: the upstream outcome must be
		// reconciled manually and this job will never be polled by the worker
		// again. Keeping its server-wide execution lease until Redis TTL expiry
		// blocks otherwise unrelated image jobs, which is especially visible
		// when the configured maximum active count is one.
		w.releaseQueueSlot(job)
	}
	return err
}

func (w *ImageGenerationWorker) retry(ctx context.Context, job *ImageGenerationJob, status, code, message string) error {
	recordImageGenerationRetry()
	err := w.repo.ReleaseImageGenerationJobForRetry(ctx, job.JobID, job.ClaimVersion, status, code, message, w.opts.Now().Add(w.opts.RetryDelay))
	if err == nil && (status == ImageGenerationJobStatusCreated || status == ImageGenerationJobStatusQueued) {
		w.releaseQueueSlot(job)
	}
	return err
}

func (w *ImageGenerationWorker) releaseQueueSlot(job *ImageGenerationJob) {
	if w == nil || w.queue == nil || job == nil || strings.TrimSpace(job.JobID) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = w.queue.Release(ctx, job.JobID)
}

func (w *ImageGenerationWorker) loadPayload(ctx context.Context, job *ImageGenerationJob) (*ImageGenerationPayload, error) {
	if job == nil || job.PayloadObjectRef == nil || strings.TrimSpace(*job.PayloadObjectRef) == "" {
		return nil, ErrImageGenerationPayloadNotFound
	}
	return w.payloads.Get(ctx, *job.PayloadObjectRef)
}

func (w *ImageGenerationWorker) deletePayloadBestEffort(ctx context.Context, job *ImageGenerationJob) {
	if job != nil && job.PayloadObjectRef != nil {
		_ = w.payloads.Delete(ctx, *job.PayloadObjectRef)
	}
}

func retryStatusForImageGenerationJob(status string) string {
	switch status {
	case ImageGenerationJobStatusCreated:
		return ImageGenerationJobStatusCreated
	case ImageGenerationJobStatusSubmitting:
		return ImageGenerationJobStatusQueued
	case ImageGenerationJobStatusSubmitted, ImageGenerationJobStatusPolling:
		return ImageGenerationJobStatusPolling
	case ImageGenerationJobStatusStoring:
		return ImageGenerationJobStatusStoring
	case ImageGenerationJobStatusSettling:
		return ImageGenerationJobStatusSettling
	default:
		return ImageGenerationJobStatusQueued
	}
}

func int64Pointer(value int64) *int64    { return &value }
func stringPointer(value string) *string { return &value }
