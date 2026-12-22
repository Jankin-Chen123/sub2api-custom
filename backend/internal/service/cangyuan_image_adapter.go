package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	cangyuanDefaultResponseBytes     int64 = 96 << 20
	cangyuanDirectImageHost                = "direct-api.cangyuansuanli.cn"
	cangyuanTaskIDHeader                   = "X-Cangyuan-Task-Id"
	cangyuanReferenceRejectedMessage       = "The image provider could not read the reference image or mask. Please re-upload it and try again."
)

type CangyuanImageData struct {
	URL           string `json:"url,omitempty"`
	B64JSON       string `json:"b64_json,omitempty"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
}

type CangyuanImageResult struct {
	Created        int64
	Status         string
	UpstreamTaskID string
	Data           []CangyuanImageData
	Completed      bool
	Failed         bool
}

type CangyuanAdapterError struct {
	Code              string
	HTTPStatus        int
	Retryable         bool
	SubmissionUnknown bool
	Err               error
}

func (e *CangyuanAdapterError) Error() string {
	if e == nil {
		return "cangyuan image adapter error"
	}
	if e.Err != nil {
		return e.Code + ": " + e.Err.Error()
	}
	return e.Code
}

func (e *CangyuanAdapterError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type CangyuanImageAdapter struct {
	catalog          CangyuanCatalogFunc
	baseURL          string
	official         bool
	apiKey           string
	httpClient       *http.Client
	uploadClient     *http.Client
	maxResponseBytes int64
}

func isOfficialCangyuanBaseURL(baseURL string) bool {
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base == nil || base.User != nil || base.RawQuery != "" || base.Fragment != "" || !strings.EqualFold(base.Scheme, "https") {
		return false
	}
	host := strings.ToLower(base.Hostname())
	path := strings.TrimRight(base.EscapedPath(), "/")
	return (host == cangyuanStandardHost || host == cangyuanDirectImageHost) && (base.Port() == "" || base.Port() == "443") && (path == "" || path == "/v1")
}

func NewCangyuanImageAdapter(baseURL, apiKey string, client *http.Client) (*CangyuanImageAdapter, error) {
	if _, err := buildCangyuanImageEndpoint(baseURL, "/v1/images/generations"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("cangyuan API key is required")
	}
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Minute}
	}
	baseURL = strings.TrimSpace(baseURL)
	official := isOfficialCangyuanBaseURL(baseURL)
	return &CangyuanImageAdapter{
		baseURL:          baseURL,
		official:         official,
		apiKey:           strings.TrimSpace(apiKey),
		httpClient:       client,
		uploadClient:     cangyuanSignedUploadClient,
		maxResponseBytes: cangyuanDefaultResponseBytes,
	}, nil
}

func NewCangyuanImageAdapterFromAccount(account *Account, client *http.Client) (*CangyuanImageAdapter, error) {
	if account == nil || !account.IsImageOnly() {
		return nil, errors.New("a Cangyuan image_only account is required")
	}
	if _, err := NormalizeAccountPurposeExtra(account.Platform, account.Type, account.Credentials, account.Extra); err != nil {
		return nil, err
	}
	baseURL, _ := account.Credentials["base_url"].(string)
	apiKey, _ := account.Credentials["api_key"].(string)
	return NewCangyuanImageAdapter(baseURL, apiKey, client)
}

func (a *CangyuanImageAdapter) SubmitGeneration(ctx context.Context, request CangyuanImageRequest) (*CangyuanImageResult, error) {
	return a.submit(ctx, CangyuanImageOperationGeneration, request)
}

func (a *CangyuanImageAdapter) SubmitEdit(ctx context.Context, request CangyuanImageRequest) (*CangyuanImageResult, error) {
	return a.submit(ctx, CangyuanImageOperationEdit, request)
}

func (a *CangyuanImageAdapter) PollGeneration(ctx context.Context, upstreamTaskID string) (*CangyuanImageResult, error) {
	return a.poll(ctx, CangyuanImageOperationGeneration, upstreamTaskID)
}

func (a *CangyuanImageAdapter) PollEdit(ctx context.Context, upstreamTaskID string) (*CangyuanImageResult, error) {
	return a.poll(ctx, CangyuanImageOperationEdit, upstreamTaskID)
}

func (a *CangyuanImageAdapter) submit(ctx context.Context, operation CangyuanImageOperation, request CangyuanImageRequest) (*CangyuanImageResult, error) {
	request.Images = uniqueCangyuanImageReferences(request.Images)
	var err error
	request, err = NormalizeCangyuanImageRequest(request)
	if err != nil {
		return nil, err
	}
	if err := ValidateCangyuanImageRequest(operation, request); err != nil {
		return nil, err
	}
	if request.SourceID != "" && (a == nil || !a.official) {
		return nil, cyRequestError("image_invalid_channel", "image source requires the official Cangyuan endpoint")
	}
	multipartEdit := operation == CangyuanImageOperationEdit && request.Multipart
	if a != nil && a.official {
		if request.SourceID == "" {
			load := a.catalog
			if load == nil {
				load = func(ctx context.Context, _ *APIKey) ([]CangyuanModel, error) { return cyPublicCatalog.load(ctx) }
			}
			models, err := load(ctx, nil)
			if err != nil {
				return nil, err
			}
			if _, err := pinCangyuanQuote(models, &request, request.Channel, cangyuanPricePolicy{}); err != nil {
				return nil, err
			}
		}
		if !cySourceID.MatchString(request.SourceID) || !isCangyuanBaseModel(request.Model) {
			return nil, cyRequestError("image_invalid_channel", "invalid image source")
		}
		request.Model += "@" + request.SourceID
		request.SourceID, request.Channel = "", ""
		// Upstream async tasks deliver the result URL. The public API and
		// Codex can still encode the downloaded image locally when requested.
		request.ResponseFormat = "url"
		// The standard endpoint can queue a Data URI edit and reject it only
		// during polling. Both official hosts may handle a request after dial
		// failover, so use signed uploads for JSON references of any size.
		if !multipartEdit && (len(request.Images) > 0 || request.Mask != "") {
			if request.Mask != "" {
				masks, uploadErr := a.uploadReferences(ctx, []string{request.Mask})
				if uploadErr != nil {
					return nil, uploadErr
				}
				request.Mask = masks[0]
			}
			request.Images, err = a.uploadReferences(ctx, request.Images)
			if err != nil {
				return nil, err
			}
		}
	}
	var body io.Reader
	contentType := "application/json"
	if multipartEdit {
		encoded, formContentType, err := encodeCangyuanMultipartRequest(request)
		if err != nil {
			return nil, &CangyuanAdapterError{Code: "image_request_encode_failed", Err: err}
		}
		body, contentType = encoded, formContentType
	} else {
		encoded, err := json.Marshal(request)
		if err != nil {
			return nil, &CangyuanAdapterError{Code: "image_request_encode_failed", Err: err}
		}
		body = bytes.NewReader(encoded)
	}
	endpoint := "/v1/images/generations"
	if operation == CangyuanImageOperationEdit {
		endpoint = "/v1/images/edits"
	}
	return a.do(ctx, http.MethodPost, endpoint, body, contentType)
}

func uniqueCangyuanImageReferences(images []string) []string {
	if len(images) == 0 {
		return nil
	}
	unique := make([]string, 0, len(images))
	seen := make(map[string]struct{}, len(images))
	for _, imageRef := range images {
		imageRef = strings.TrimSpace(imageRef)
		if imageRef == "" {
			unique = append(unique, imageRef)
			continue
		}
		if _, ok := seen[imageRef]; ok {
			continue
		}
		seen[imageRef] = struct{}{}
		unique = append(unique, imageRef)
	}
	return unique
}

func (a *CangyuanImageAdapter) poll(ctx context.Context, operation CangyuanImageOperation, upstreamTaskID string) (*CangyuanImageResult, error) {
	upstreamTaskID = strings.TrimSpace(upstreamTaskID)
	if upstreamTaskID == "" {
		return nil, &CangyuanAdapterError{Code: "image_task_id_required", Err: errors.New("upstream task ID is required")}
	}
	taskPath := url.PathEscape(upstreamTaskID)
	result, err := a.do(ctx, http.MethodGet, "/v1/images/tasks/"+taskPath, nil, "")
	var adapterErr *CangyuanAdapterError
	if !errors.As(err, &adapterErr) || (adapterErr.HTTPStatus != http.StatusNotFound && adapterErr.HTTPStatus != http.StatusMethodNotAllowed) {
		return result, err
	}
	// Older deployments still expose operation-specific queries. Only retry
	// the GET on the same account and never submit the task again.
	endpoint := "/v1/images/generations/" + taskPath
	if operation == CangyuanImageOperationEdit {
		endpoint = "/v1/images/edits/" + taskPath
	}
	return a.do(ctx, http.MethodGet, endpoint, nil, "")
}

func (a *CangyuanImageAdapter) do(ctx context.Context, method, endpoint string, body io.Reader, contentType string) (*CangyuanImageResult, error) {
	if a == nil || a.httpClient == nil {
		return nil, &CangyuanAdapterError{Code: "image_adapter_unavailable", Err: errors.New("adapter is not configured")}
	}
	target, err := buildCangyuanImageEndpoint(a.baseURL, endpoint)
	if err != nil {
		return nil, &CangyuanAdapterError{Code: "image_endpoint_invalid", Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, &CangyuanAdapterError{Code: "image_request_invalid", Err: err}
	}
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	if body != nil {
		if strings.TrimSpace(contentType) == "" {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPost && a.official {
		req.Header.Set("X-New-Api-Async", "true")
	}

	resp, err := a.doImageRequest(req)
	if err != nil {
		return nil, &CangyuanAdapterError{
			Code:              "image_upstream_timeout",
			Retryable:         method == http.MethodGet,
			HTTPStatus:        0,
			SubmissionUnknown: method == http.MethodPost,
			Err:               err,
		}
	}
	defer func() { _ = resp.Body.Close() }()

	if method == http.MethodPost && resp.StatusCode == http.StatusGatewayTimeout {
		if taskID := strings.TrimSpace(resp.Header.Get(cangyuanTaskIDHeader)); taskID != "" && len(taskID) <= 512 {
			// Cangyuan timed out waiting for an already accepted task.
			return &CangyuanImageResult{Status: "in_progress", UpstreamTaskID: taskID}, nil
		}
	}

	maxBytes := a.maxResponseBytes
	if maxBytes <= 0 {
		maxBytes = cangyuanDefaultResponseBytes
	}
	status := resp.StatusCode
	accepted := status >= http.StatusOK && status < http.StatusMultipleChoices
	submissionMayHaveSucceeded := method == http.MethodPost && (accepted || status >= http.StatusInternalServerError)
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, &CangyuanAdapterError{
			Code: "image_upstream_read_failed", HTTPStatus: status,
			Retryable: status >= 500, SubmissionUnknown: submissionMayHaveSucceeded, Err: err,
		}
	}
	if int64(len(raw)) > maxBytes {
		return nil, &CangyuanAdapterError{
			Code: "image_upstream_response_too_large", HTTPStatus: status,
			SubmissionUnknown: submissionMayHaveSucceeded,
			Err:               errors.New("upstream response exceeded the configured limit"),
		}
	}
	if !accepted {
		normalizedErr := normalizeCangyuanHTTPError(status, raw)
		// A server/proxy error after a POST may be returned after the provider
		// accepted the generation. Treat that outcome as ambiguous rather than
		// allowing the Worker to submit the same image again. Explicit client
		// errors and rate limits remain safely retryable according to their
		// existing classification.
		if submissionMayHaveSucceeded {
			var adapterErr *CangyuanAdapterError
			if errors.As(normalizedErr, &adapterErr) && adapterErr != nil {
				adapterErr.SubmissionUnknown = true
			}
		}
		return nil, normalizedErr
	}
	result, err := parseCangyuanImageResponse(raw)
	var adapterErr *CangyuanAdapterError
	if method == http.MethodPost && errors.As(err, &adapterErr) && adapterErr.Code == "image_upstream_invalid_response" {
		adapterErr.SubmissionUnknown = true
	}
	return result, err
}

func encodeCangyuanMultipartRequest(request CangyuanImageRequest) (io.Reader, string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	fields := map[string]string{
		"model":           request.Model,
		"prompt":          request.Prompt,
		"size":            request.Size,
		"quality":         request.Quality,
		"output_format":   request.OutputFormat,
		"background":      request.Background,
		"response_format": request.ResponseFormat,
	}
	if request.N > 0 {
		fields["n"] = strconv.Itoa(request.N)
	}
	if request.Async {
		fields["async"] = "true"
	}
	for key, value := range fields {
		if strings.TrimSpace(value) == "" {
			continue
		}
		if err := writer.WriteField(key, value); err != nil {
			return nil, "", err
		}
	}
	for index, reference := range request.Images {
		if err := writeCangyuanMultipartImage(writer, "image", reference, index); err != nil {
			return nil, "", err
		}
	}
	if strings.TrimSpace(request.Mask) != "" {
		if err := writeCangyuanMultipartImage(writer, "mask", request.Mask, 0); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return bytes.NewReader(body.Bytes()), writer.FormDataContentType(), nil
}

func writeCangyuanMultipartImage(writer *multipart.Writer, field, reference string, index int) error {
	reference = strings.TrimSpace(reference)
	if strings.HasPrefix(strings.ToLower(reference), "data:") {
		data, contentType, err := decodeCangyuanImageDataURL(reference)
		if err != nil {
			return err
		}
		part, err := writer.CreateFormFile(field, cangyuanMultipartFilename(field, contentType, index))
		if err != nil {
			return err
		}
		_, err = part.Write(data)
		return err
	}
	if !isHTTPSURL(reference) {
		return errors.New("multipart image must be an HTTPS URL or image data URL")
	}
	return writer.WriteField(field, reference)
}

func cangyuanMultipartFilename(field, contentType string, index int) string {
	extension := ".bin"
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "image/png":
		extension = ".png"
	case "image/jpeg":
		extension = ".jpg"
	case "image/webp":
		extension = ".webp"
	}
	if field == "mask" {
		return "mask" + extension
	}
	return fmt.Sprintf("image-%d%s", index+1, extension)
}

func buildCangyuanImageEndpoint(baseURL, endpoint string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed == nil || !strings.EqualFold(parsed.Scheme, "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", errors.New("a valid HTTPS Cangyuan base URL is required")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return "", errors.New("cangyuan base URL must not contain credentials, query, or fragment")
	}
	basePath := strings.TrimRight(parsed.EscapedPath(), "/")
	endpoint = "/" + strings.TrimLeft(endpoint, "/")
	if strings.HasSuffix(strings.ToLower(basePath), "/v1") && strings.HasPrefix(strings.ToLower(endpoint), "/v1/") {
		endpoint = endpoint[len("/v1"):]
	}
	rawPath := basePath + endpoint
	decodedPath, err := url.PathUnescape(rawPath)
	if err != nil {
		return "", errors.New("cangyuan endpoint contains invalid path escaping")
	}
	parsed.Path = decodedPath
	parsed.RawPath = rawPath
	return parsed.String(), nil
}

type cangyuanImageResponse struct {
	ID        string                  `json:"id"`
	TaskID    string                  `json:"task_id"`
	Created   int64                   `json:"created"`
	CreatedAt int64                   `json:"created_at"`
	Status    string                  `json:"status"`
	State     string                  `json:"state"`
	Data      []cangyuanImageDataItem `json:"data"`
	Error     *cangyuanErrorObject    `json:"error"`
}

type cangyuanImageDataItem struct {
	CangyuanImageData
	Kind string `json:"kind"`
}

type cangyuanErrorObject struct {
	Code    string `json:"code"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (e *cangyuanErrorObject) publicCode() string {
	if e == nil {
		return "image_upstream_rejected"
	}
	// Never forward raw upstream messages, which may contain signed URLs.
	if strings.EqualFold(e.Code, "invalid_request") {
		message := strings.ToLower(strings.TrimSpace(e.Message))
		if strings.HasPrefix(message, "the reference image or mask url is invalid") ||
			strings.HasPrefix(message, "reference image was not delivered correctly") {
			return "image_invalid_reference"
		}
	}
	return normalizeCangyuanErrorCode(e.Code, e.Type)
}

func parseCangyuanImageResponse(raw []byte) (*CangyuanImageResult, error) {
	var response cangyuanImageResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, &CangyuanAdapterError{Code: "image_upstream_invalid_response", Err: errors.New("upstream returned invalid JSON")}
	}
	if response.Error != nil {
		return nil, &CangyuanAdapterError{Code: response.Error.publicCode(), Err: errors.New("upstream returned an error")}
	}
	status := strings.ToLower(strings.TrimSpace(response.Status))
	if status == "" {
		status = strings.ToLower(strings.TrimSpace(response.State))
	}
	taskID := strings.TrimSpace(response.TaskID)
	if taskID == "" {
		taskID = strings.TrimSpace(response.ID)
	}
	result := &CangyuanImageResult{
		Created:        response.Created,
		Status:         status,
		UpstreamTaskID: taskID,
	}
	if result.Created == 0 {
		result.Created = response.CreatedAt
	}
	switch status {
	case "queued", "pending", "submitted", "processing", "running", "in_progress":
		if taskID == "" {
			return nil, &CangyuanAdapterError{Code: "image_upstream_invalid_response", Err: errors.New("asynchronous response has no task ID")}
		}
		return result, nil
	case "failed", "failure", "error", "cancelled", "canceled":
		result.Failed = true
		return result, nil
	}
	for _, item := range response.Data {
		if item.Kind != "" && item.Kind != "image" {
			continue
		}
		if strings.TrimSpace(item.URL) == "" && strings.TrimSpace(item.B64JSON) == "" {
			return nil, &CangyuanAdapterError{Code: "image_upstream_invalid_response", Err: errors.New("completed image item has no URL or base64 data")}
		}
		result.Data = append(result.Data, item.CangyuanImageData)
	}
	if len(result.Data) > 1 {
		return nil, &CangyuanAdapterError{Code: "image_upstream_invalid_response", Err: errors.New("cangyuan tier response contained more than one image")}
	}
	if len(result.Data) == 1 {
		result.Completed = true
		return result, nil
	}
	switch status {
	case "completed", "succeeded", "success":
		return nil, &CangyuanAdapterError{Code: "image_upstream_invalid_response", Err: errors.New("completed response has no image data")}
	default:
		return nil, &CangyuanAdapterError{Code: "image_upstream_invalid_response", Err: errors.New("upstream response has neither image data nor a recognized task status")}
	}
}

func normalizeCangyuanHTTPError(status int, raw []byte) error {
	var response cangyuanImageResponse
	_ = json.Unmarshal(raw, &response)
	code := response.Error.publicCode()
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		code = "image_upstream_auth_failed"
	} else if status == http.StatusTooManyRequests {
		code = "image_upstream_rate_limited"
	} else if status >= 500 {
		code = "image_upstream_unavailable"
	} else if code == "image_upstream_rejected" && status >= 400 && status < 500 {
		code = "image_upstream_rejected"
	}
	return &CangyuanAdapterError{
		Code:       code,
		HTTPStatus: status,
		Retryable:  status == http.StatusTooManyRequests || status >= 500,
		Err:        errors.New("cangyuan rejected the image request"),
	}
}

func normalizeCangyuanErrorCode(code, errorType string) string {
	value := strings.ToLower(strings.TrimSpace(code + " " + errorType))
	switch {
	case strings.Contains(value, "auth"), strings.Contains(value, "api_key"), strings.Contains(value, "unauthorized"):
		return "image_upstream_auth_failed"
	case strings.Contains(value, "rate"), strings.Contains(value, "quota"):
		return "image_upstream_rate_limited"
	case strings.Contains(value, "size"), strings.Contains(value, "resolution"):
		return "image_invalid_size"
	case strings.Contains(value, "model"):
		return "image_model_not_allowed"
	default:
		return "image_upstream_rejected"
	}
}
