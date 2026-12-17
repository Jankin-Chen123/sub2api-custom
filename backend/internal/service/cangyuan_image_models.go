package service

import (
	"fmt"
	"math"
	"strings"
)

const CangyuanImageBaseModel = "gpt-image-2"

func cangyuanBaseModel(model string) string {
	if tier, ok := CangyuanImageModelTier(model); ok {
		return strings.TrimSuffix(model, "-"+strings.ToLower(tier))
	}
	return model
}

// CangyuanRequestTier is the concurrency class. Provider billing uses pixel count.
func CangyuanRequestTier(model, size string) string {
	if tier, ok := CangyuanImageModelTier(model); ok {
		return tier
	}
	if tier, ok := ClassifyImageBillingTier(size); ok {
		return tier
	}
	return ImageBillingSize1K
}

// CangyuanTierSize converts a tier hint to pixels, keeping explicit
// dimensions intact. Fit ratios within the edge and pixel limits.
func CangyuanTierSize(tier, size string) string {
	if tier == "" || (size != "" && !strings.Contains(size, ":")) {
		return size
	}
	if size == "" {
		switch tier {
		case "1K":
			return "1024x1024"
		case "2K":
			return "2048x2048"
		case "4K":
			return "3840x2160"
		}
	}
	if _, ok := cangyuanFixedImageRatios[size]; !ok {
		return size
	}
	if size == "16:9" || size == "9:16" {
		w, h := 1280, 720
		if tier == "2K" {
			w, h = 2048, 1152
		}
		if tier == "4K" {
			w, h = 3840, 2160
		}
		if size == "9:16" {
			w, h = h, w
		}
		return fmt.Sprintf("%dx%d", w, h)
	}
	var w, h int
	if _, err := fmt.Sscanf(size, "%d:%d", &w, &h); err != nil {
		return size
	}
	budget := map[string]float64{"1K": 1048576, "2K": 4194304, "4K": 8294400}[tier]
	if budget == 0 {
		return size
	}
	scale := math.Min(math.Sqrt(budget/float64(w*h)), float64(cangyuanMaxEdge)/float64(max(w, h)))
	width, height := int(float64(w)*scale/16)*16, int(float64(h)*scale/16)*16
	return fmt.Sprintf("%dx%d", min(width, 3*height), min(height, 3*width))
}
