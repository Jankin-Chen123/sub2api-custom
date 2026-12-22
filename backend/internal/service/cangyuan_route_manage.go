package service

import (
	"slices"
	"strings"
)

// Source IDs are shown only in the administrator's read-only view.
type cyAdminSource struct {
	Code      string `json:"code"`
	Model     string `json:"model"`
	Channel   string `json:"channel"`
	Supported bool   `json:"supported"`
}

// Preserve configured source order. nil means a legacy group without a
// binding. A successful response with zero grants is an empty, non-nil map.
func cySelectedModels(models []CangyuanModel, a *Account, selected map[string][]string) ([]CangyuanModel, []cyAdminSource) {
	filtered := make([]CangyuanModel, 0, len(models))
	var sources []cyAdminSource
	mapping := a.GetModelMapping()
	for _, m := range models {
		mapped := mapping[m.Model] == m.Model
		if selected == nil {
			if mapped {
				filtered = append(filtered, m)
			}
			continue
		}
		row := CangyuanModel{Model: m.Model}
		for _, code := range selected[m.Model] {
			item := cyAdminSource{Code: code, Model: m.Model}
			for _, ch := range m.Channels {
				if ch.Code != code {
					continue
				}
				item.Channel = ch.Channel
				item.Supported = mapped
				if mapped {
					row.Channels = append(row.Channels, ch)
				}
				break
			}
			sources = append(sources, item)
		}
		if len(row.Channels) > 0 {
			filtered = append(filtered, row)
		}
	}
	for model, codes := range selected {
		if slices.ContainsFunc(models, func(m CangyuanModel) bool { return m.Model == model }) {
			continue
		}
		for _, code := range codes {
			sources = append(sources, cyAdminSource{Code: code, Model: model})
		}
	}
	slices.SortStableFunc(sources, func(a, b cyAdminSource) int { return strings.Compare(a.Model, b.Model) })
	return filtered, sources
}

func cyUnion[T comparable](a, b []T) []T {
	out := slices.Clone(a)
	for _, v := range b {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// Only merge options for display. Quotes always check the full request
// against one authorized listing, never a combination of different sources.
func CangyuanDisplayModels(models []CangyuanModel) []CangyuanModel {
	out := make([]CangyuanModel, 0, len(models))
	for _, m := range models {
		row := CangyuanModel{Model: m.Model}
		for _, ch := range m.Channels {
			idx := slices.IndexFunc(row.Channels, func(old CangyuanChannel) bool { return old.Channel == ch.Channel })
			if idx < 0 {
				row.Channels = append(row.Channels, ch)
				continue
			}
			dst := &row.Channels[idx]
			dst.Qualities = cyUnion(dst.Qualities, ch.Qualities)
			dst.Ratios = cyUnion(dst.Ratios, ch.Ratios)
			dst.Resolutions = cyUnion(dst.Resolutions, ch.Resolutions)
			dst.Presets = cyUnion(dst.Presets, ch.Presets)
			dst.Formats = cyUnion(dst.Formats, ch.Formats)
			dst.Transparent = dst.Transparent || ch.Transparent
			dst.References = dst.References || ch.References
			dst.Mask = dst.Mask || ch.Mask
			dst.MaxReferences = max(dst.MaxReferences, ch.MaxReferences)
		}
		out = append(out, row)
	}
	return out
}
