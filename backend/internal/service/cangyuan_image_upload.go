package service

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- Cangyuan requires a Content-MD5 upload checksum.
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const cangyuanMaxInlineReferenceBytes = 5 << 20

var cangyuanSignedUploadClient = func() *http.Client {
	client := newSSRFSafeHTTPClient(cangyuanAssetDownloadTimeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}()

type cangyuanReferenceUpload struct {
	UploadURL string            `json:"upload_url"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers"`
}

// Values have already passed the Data URI validator. Calculate the decoded
// length without allocating another copy of each image.
func cangyuanInlineReferenceBytes(images []string) int {
	total := 0
	for _, ref := range images {
		if strings.EqualFold(ref[:min(len(ref), 5)], "data:") {
			_, encoded, _ := strings.Cut(ref, ",")
			payload := strings.TrimRight(encoded, "=\r\n")
			length := len(payload) - strings.Count(payload, "\r") - strings.Count(payload, "\n")
			total += length * 3 / 4
		}
	}
	return total
}

func (a *CangyuanImageAdapter) uploadReferences(ctx context.Context, images []string) ([]string, error) {
	refs := make([]string, 0, len(images))
	for _, ref := range images {
		if isHTTPSURL(ref) {
			refs = append(refs, ref)
			continue
		}
		data, contentType, err := decodeCangyuanImageDataURL(ref)
		if err != nil {
			return nil, &CangyuanAdapterError{Code: "image_invalid_reference", HTTPStatus: http.StatusBadRequest, Err: err}
		}
		uploaded, err := a.uploadReference(ctx, data, contentType)
		if err != nil {
			return nil, err
		}
		refs = append(refs, uploaded)
	}
	return refs, nil
}

func (a *CangyuanImageAdapter) uploadReference(ctx context.Context, data []byte, contentType string) (string, error) {
	target, err := buildCangyuanImageEndpoint(a.baseURL, "/v1/images/uploads")
	if err != nil {
		return "", cangyuanReferenceUploadFailure(0, false)
	}
	checksum := md5.Sum(data) // #nosec G401 -- Required by the upload protocol for transport integrity.
	payload, err := json.Marshal(struct {
		Bytes       int    `json:"bytes"`
		ContentType string `json:"content_type"`
		ContentMD5  string `json:"content_md5"`
	}{Bytes: len(data), ContentType: contentType, ContentMD5: base64.StdEncoding.EncodeToString(checksum[:])})
	if err != nil {
		return "", cangyuanReferenceUploadFailure(0, false)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return "", cangyuanReferenceUploadFailure(0, false)
	}
	request.Header.Set("Authorization", "Bearer "+a.apiKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := a.httpClient.Do(request) //nolint:gosec // Only invoked for the fixed Cangyuan direct origin.
	if err != nil {
		return "", cangyuanReferenceUploadFailure(0, true)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", cangyuanReferenceUploadFailure(response.StatusCode, response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500)
	}

	var upload cangyuanReferenceUpload
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&upload); err != nil ||
		!validCangyuanReferenceUploadURL(upload.UploadURL) || !validCangyuanReferenceUploadURL(upload.URL) {
		return "", cangyuanReferenceUploadFailure(0, false)
	}
	put, err := http.NewRequestWithContext(ctx, http.MethodPut, upload.UploadURL, bytes.NewReader(data))
	if err != nil {
		return "", cangyuanReferenceUploadFailure(0, false)
	}
	for key, value := range upload.Headers {
		switch http.CanonicalHeaderKey(key) {
		case "Authorization", "Proxy-Authorization", "Cookie", "Host", "Transfer-Encoding":
			return "", cangyuanReferenceUploadFailure(0, false)
		case "Content-Length":
			if value != strconv.Itoa(len(data)) {
				return "", cangyuanReferenceUploadFailure(0, false)
			}
		default:
			put.Header.Set(key, value)
		}
	}
	uploaded, err := a.uploadClient.Do(put) //nolint:gosec // The signed HTTPS URL uses the public-only dialer with redirects disabled.
	if err != nil {
		return "", cangyuanReferenceUploadFailure(0, true)
	}
	defer func() { _ = uploaded.Body.Close() }()
	if uploaded.StatusCode < 200 || uploaded.StatusCode >= 300 {
		return "", cangyuanReferenceUploadFailure(uploaded.StatusCode, uploaded.StatusCode == http.StatusTooManyRequests || uploaded.StatusCode >= 500)
	}
	return upload.URL, nil
}

func validCangyuanReferenceUploadURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil && parsed.Fragment == ""
}

func cangyuanReferenceUploadFailure(status int, retryable bool) *CangyuanAdapterError {
	return &CangyuanAdapterError{
		Code: "image_reference_upload_failed", HTTPStatus: status, Retryable: retryable,
		Err: errors.New("temporary Cangyuan reference upload failed before image submission"),
	}
}
