package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/image/draw"
)

const (
	codexPreviewTTL     = time.Hour
	codexPreviewMaxEdge = 768
	// A data URL can be echoed by the Desktop client on subsequent turns.
	// Cap the binary at 24 KiB (32 KiB Base64), even for noisy photos.
	codexPreviewMaxBytes = 24 << 10
)

var codexPreviewID = regexp.MustCompile(`^imgjob_[0-9a-f]{32}$`)

// Large images can take over 64 MiB each when decoded. Limit concurrent
// thumbnail decodes independently of account scheduling and image billing.
var codexPreviewDecoders = make(chan struct{}, 2)

// CodexPreviewRef is deliberately separate from the request payload. Delivery
// deletes that payload, including the prompt and any reference images.
func CodexPreviewRef(jobID string) string {
	return "codex-preview/" + jobID
}

func (b *CodexDedicatedImageBridge) codexImageMessage(ctx context.Context, job *ImageGenerationJob, plan *codexDedicatedImagePlan, result *CodexImageResult) (string, error) {
	link := b.saveCodexPreview(ctx, job, result)
	src := codexThumbnail(ctx, result.Base64)
	if src == "" && link == "" {
		return "", errors.New("codex image result could not be delivered")
	}
	var lines []string
	if src != "" {
		// The Markdown title survives history round-trips even if an SDK
		// omits message IDs. It carries no authority to retrieve the result.
		lines = append(lines, fmt.Sprintf(`![%s](%s "%s")`, codexPreviewCaption(plan), src, job.JobID))
	} else {
		// A link-only result must also survive a full-history client replay.
		lines = append(lines, codexImageSummary(job.JobID, codexPreviewCaption(plan)))
	}
	details := make([]string, 0, 3)
	if link != "" {
		details = append(details, "[查看并下载原图]("+link+")")
	}
	if result.ActualSize != "" {
		details = append(details, strings.Replace(result.ActualSize, "x", " × ", 1))
	}
	if link != "" {
		details = append(details, "原图保留 1 小时")
	} else {
		details = append(details, "原图链接暂不可用，请保存上方预览")
	}
	lines = append(lines, strings.Join(details, " · "))
	return strings.Join(lines, "\n\n"), nil
}

func codexPreviewCaption(plan *codexDedicatedImagePlan) string {
	label := strings.TrimSpace(plan.Title)
	if label == "" {
		label = plan.Summary
	}
	// Never echo the full prompt or allow arbitrary Markdown in alt text.
	var caption strings.Builder
	length := 0
	for _, r := range label {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" ，。、·-+", r) {
			_, _ = caption.WriteRune(r)
			length++
			if length == 60 {
				break
			}
		}
	}
	if text := strings.TrimSpace(caption.String()); text != "" {
		return text
	}
	return "生成的图片"
}

func codexThumbnail(ctx context.Context, encoded string) string {
	return resizeCodexImage(ctx, encoded, codexPreviewMaxEdge, codexPreviewMaxBytes)
}

func resizeCodexImage(ctx context.Context, encoded string, maxEdge, maxBytes int) string {
	return renderCodexImageCopy(ctx, encoded, func(src image.Image, format string) string {
		return encodeCodexPreview(ctx, src, format, maxEdge, maxBytes)
	})
}

// Keep the decoder slot until encoding finishes, including large edit copies.
func renderCodexImageCopy(ctx context.Context, encoded string, render func(image.Image, string) string) string {
	select {
	case codexPreviewDecoders <- struct{}{}:
		defer func() { <-codexPreviewDecoders }()
	case <-ctx.Done():
		return ""
	}
	reader := func() io.Reader {
		return io.LimitReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)), cangyuanImageOutputMaxBytes+1)
	}
	cfg, format, err := image.DecodeConfig(reader())
	if err != nil || validateCangyuanDecodedImageDimensions(cfg.Width, cfg.Height) != nil || (format != "png" && format != "jpeg" && format != "webp") {
		return ""
	}
	src, _, err := image.Decode(reader())
	if err != nil || ctx.Err() != nil {
		return ""
	}
	return render(src, format)
}

// An edit references the saved original, never the small chat preview. Only
// encode a disposable copy when the original cannot be uploaded as-is.
func codexEditReference(ctx context.Context, encoded string, maxBytes int) string {
	return renderCodexImageCopy(ctx, encoded, func(src image.Image, _ string) string {
		var out bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if enc.Encode(&out, src) != nil {
			return ""
		}
		if out.Len() <= maxBytes {
			return imageAssetDataURL("image/png", out.Bytes())
		}
		opaque, ok := src.(interface{ Opaque() bool })
		if ok && opaque.Opaque() {
			for _, quality := range []int{96, 90, 82} {
				out.Reset()
				if ctx.Err() != nil || jpeg.Encode(&out, src, &jpeg.Options{Quality: quality}) != nil {
					return ""
				}
				if out.Len() <= maxBytes {
					return imageAssetDataURL("image/jpeg", out.Bytes())
				}
			}
		}
		// Preserve transparency. Always resample from the original to avoid
		// cumulative loss when an unusually large PNG needs multiple passes.
		bounds := src.Bounds()
		longest := max(bounds.Dx(), bounds.Dy())
		for edge := longest * 7 / 8; edge > 0 && ctx.Err() == nil; edge = edge * 7 / 8 {
			w, h := max(1, bounds.Dx()*edge/longest), max(1, bounds.Dy()*edge/longest)
			dst := image.NewNRGBA(image.Rect(0, 0, w, h))
			draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Src, nil)
			out.Reset()
			if enc.Encode(&out, dst) != nil {
				return ""
			}
			if out.Len() <= maxBytes {
				return imageAssetDataURL("image/png", out.Bytes())
			}
		}
		return ""
	})
}

func encodeCodexPreview(ctx context.Context, src image.Image, format string, maxEdge, maxBytes int) string {
	width, height := src.Bounds().Dx(), src.Bounds().Dy()
	// Preserve alpha and lossless text when a small PNG fits the budget.
	edge := min(maxEdge, max(width, height))
	var out bytes.Buffer
	for edge > 0 {
		if ctx.Err() != nil {
			return ""
		}
		w := max(1, width*edge/max(width, height))
		h := max(1, height*edge/max(width, height))
		thumb := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), src, src.Bounds(), draw.Src, nil)
		if format == "png" && (edge <= 256 || !thumb.Opaque()) {
			out.Reset()
			if png.Encode(&out, thumb) == nil && out.Len() <= maxBytes {
				return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
			}
		}
		if !thumb.Opaque() {
			flat := image.NewRGBA(thumb.Bounds())
			draw.Draw(flat, flat.Bounds(), image.White, image.Point{}, draw.Src)
			draw.Draw(flat, flat.Bounds(), thumb, image.Point{}, draw.Over)
			thumb = flat
		}
		for _, q := range []int{82, 62} {
			out.Reset()
			if jpeg.Encode(&out, thumb, &jpeg.Options{Quality: q}) != nil {
				return ""
			}
			if out.Len() <= maxBytes {
				return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(out.Bytes())
			}
		}
		edge = edge * 3 / 4
	}
	return ""
}

func (b *CodexDedicatedImageBridge) saveCodexPreview(ctx context.Context, job *ImageGenerationJob, result *CodexImageResult) string {
	if b.payloads == nil || job.UserID == nil || *job.UserID <= 0 || job.Source != ImageGenerationJobSourceCodex || !codexPreviewID.MatchString(job.JobID) {
		return ""
	}
	ttl := codexPreviewTTL
	if job.CompletedAt != nil {
		// Replaying a completed request must not extend the retention window.
		ttl = time.Until(job.CompletedAt.Add(codexPreviewTTL))
		if ttl <= 0 {
			return ""
		}
		ttl = min(ttl, codexPreviewTTL)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := b.payloads.Save(ctx, CodexPreviewRef(job.JobID), &ImageGenerationPayload{CodexResult: result}, ttl); err != nil {
		return ""
	}
	origin := b.codexPreviewOrigin(ctx)
	if origin == "" {
		return ""
	}
	return origin + "/image-workbench/codex/" + job.JobID
}

func (b *CodexDedicatedImageBridge) codexPreviewOrigin(ctx context.Context) string {
	// Never put an untrusted request Host or forwarded header in assistant text.
	var bases []string
	if b.gateway != nil && b.gateway.settingService != nil && b.gateway.settingService.settingRepo != nil {
		repo := b.gateway.settingService.settingRepo
		if settings, err := repo.GetMultiple(ctx, []string{SettingKeyFrontendURL, SettingKeyAPIBaseURL}); err == nil {
			bases = append(bases, settings[SettingKeyFrontendURL], settings[SettingKeyAPIBaseURL])
		}
	}
	if b.cfg != nil {
		bases = append(bases, b.cfg.Server.FrontendURL)
	}
	for _, base := range bases {
		u, err := url.Parse(strings.TrimSpace(base))
		if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(u.Host, "()<>") {
			continue
		}
		if u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")) {
			return u.Scheme + "://" + u.Host
		}
	}
	return ""
}
