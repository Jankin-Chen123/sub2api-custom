package service

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// Match only the Markdown block emitted by codexImageMessage. Never strip
// arbitrary data URLs, client input_image items, tool outputs or pasted code.
var codexPreviewMarkdown = regexp.MustCompile(`^!\[([^\]\r\n]{1,60})\]\(data:image/(?:png|jpeg);base64,[a-zA-Z0-9+/=]+ "(imgjob_[0-9a-f]{32})"\)`)

var codexPreviewSummary = regexp.MustCompile(`^\[已生成图片 (imgjob_[0-9a-f]{32}) · [^\]\r\n]{1,60}\]`)

const (
	codexHistoryLimit   = 12
	codexReferenceLimit = 4
)

func codexImageSummary(id, caption string) string {
	return "[已生成图片 " + id + " · " + caption + "]"
}

func appendCodexImageID(ids []string, id string) []string {
	if !codexPreviewID.MatchString(id) || slices.Contains(ids, id) {
		return ids
	}
	ids = append(ids, id)
	if len(ids) > codexHistoryLimit {
		return ids[1:]
	}
	return ids
}

// collectCodexImageIDs accepts only normalized assistant results and IDs
// restored from an owner-scoped continuation. Neither grants read access.
func collectCodexImageIDs(body []byte, prior []string) []string {
	var ids []string
	for _, id := range prior {
		ids = appendCodexImageID(ids, id)
	}
	if !bytes.Contains(body, []byte("imgjob_")) {
		return ids
	}
	forEachCodexImageText(body, func(text gjson.Result) {
		if match := codexPreviewSummary.FindStringSubmatch(text.Str); match != nil {
			ids = appendCodexImageID(ids, match[1])
		}
	})
	return ids
}

// NormalizeCodexPreviewHistory removes thumbnails only on the trip back from
// Codex. Keep display history in the client, and send the text model a compact
// reference. Splice JSON string values to preserve other fields verbatim.
func NormalizeCodexPreviewHistory(body []byte) []byte {
	if !bytes.Contains(body, []byte("imgjob_")) || !bytes.Contains(body, []byte("base64,")) {
		return body
	}
	var out bytes.Buffer
	offset := 0
	forEachCodexImageText(body, func(field gjson.Result) {
		if field.Type != gjson.String || !strings.HasPrefix(field.Str, "![") {
			return
		}
		match := codexPreviewMarkdown.FindStringSubmatch(field.Str)
		if match == nil || field.Index < offset || field.Index+len(field.Raw) > len(body) {
			return
		}
		rest := field.Str[len(match[0]):]
		summary := codexImageSummary(match[2], match[1])
		raw, _ := json.Marshal(summary + rest)
		_, _ = out.Write(body[offset:field.Index])
		_, _ = out.Write(raw)
		offset = field.Index + len(field.Raw)
	})
	if offset == 0 {
		return body
	}
	_, _ = out.Write(body[offset:])
	return out.Bytes()
}

func forEachCodexImageText(body []byte, visit func(gjson.Result)) {
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return
	}
	input.ForEach(func(_, msg gjson.Result) bool {
		if msg.Get("role").String() != "assistant" {
			return true
		}
		if kind := msg.Get("type").String(); kind != "" && kind != "message" {
			return true
		}
		if id := msg.Get("id").String(); id != "" && !strings.HasPrefix(id, "msg_"+codexDedicatedImageResponsePrefix) {
			return true
		}
		content := msg.Get("content")
		if content.Type == gjson.String {
			visit(content)
		} else if content.IsArray() {
			content.ForEach(func(_, part gjson.Result) bool {
				if part.Get("type").String() == "output_text" {
					visit(part.Get("text"))
				}
				return true
			})
		}
		return true
	})
}
