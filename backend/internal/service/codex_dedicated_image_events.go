package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func writeCodexDedicatedImageSSE(c *gin.Context, response map[string]any) error {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "private, no-store")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	events, err := buildCodexDedicatedImageEventPayloads(response)
	if err != nil {
		return err
	}
	for _, raw := range events {
		if _, err := fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", gjson.GetBytes(raw, "type").String(), raw); err != nil {
			return err
		}
	}
	return nil
}

func codexDedicatedImageMessageItem(responseID string, index int, text, phase string) map[string]any {
	return map[string]any{
		"id": "msg_" + responseID + "_" + strconv.Itoa(index), "type": "message", "role": "assistant", "status": "completed", "phase": phase,
		"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
	}
}

// HTTP streaming and WebSocket clients must receive the same ordered
// Responses message lifecycle. Each delta is a complete Markdown block, so a
// client never has to display an incomplete data URL as ordinary text.
func buildCodexDedicatedImageEventPayloads(response map[string]any) ([]json.RawMessage, error) {
	output, _ := response["output"].([]any)
	if len(output) == 0 {
		return nil, errors.New("empty Codex image response")
	}
	events := make([]map[string]any, 0, 3+6*len(output))
	emit := func(kind string, fields map[string]any) {
		fields["type"] = "response." + kind
		fields["sequence_number"] = len(events)
		events = append(events, fields)
	}
	created := cloneMap(response)
	created["status"] = "in_progress"
	created["output"] = []any{}
	emit("created", map[string]any{"response": created})
	emit("in_progress", map[string]any{"response": created})
	for index, raw := range output {
		msg, _ := raw.(map[string]any)
		parts, _ := msg["content"].([]any)
		if msg["type"] != "message" || len(parts) != 1 {
			return nil, errors.New("invalid Codex image message")
		}
		part, _ := parts[0].(map[string]any)
		text, ok := part["text"].(string)
		if !ok || part["type"] != "output_text" {
			return nil, errors.New("invalid Codex image message content")
		}
		started := cloneMap(msg)
		started["status"] = "in_progress"
		started["content"] = []any{}
		empty := cloneMap(part)
		empty["text"] = ""
		emit("output_item.added", map[string]any{"output_index": index, "item": started})
		field := func(name string, value any) map[string]any {
			return map[string]any{"item_id": msg["id"], "output_index": index, "content_index": 0, name: value}
		}
		emit("content_part.added", field("part", empty))
		emit("output_text.delta", field("delta", text))
		emit("output_text.done", field("text", text))
		emit("content_part.done", field("part", part))
		emit("output_item.done", map[string]any{"output_index": index, "item": msg})
	}
	emit("completed", map[string]any{"response": response})
	payloads := make([]json.RawMessage, 0, len(events))
	for _, event := range events {
		raw, err := json.Marshal(event)
		if err != nil {
			return nil, err
		}
		payloads = append(payloads, raw)
	}
	return payloads, nil
}

func extractCodexPlannerEventPayloads(raw, requestBody []byte) ([]json.RawMessage, error) {
	if codexDedicatedImageRequestStream(requestBody) {
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(make([]byte, 64*1024), 8<<20)
		result := make([]json.RawMessage, 0)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "" || payload == "[DONE]" {
				continue
			}
			if !json.Valid([]byte(payload)) {
				return nil, errors.New("codex planner returned invalid SSE JSON")
			}
			result = append(result, json.RawMessage(payload))
		}
		return result, scanner.Err()
	}
	if !json.Valid(raw) {
		return nil, errors.New("codex planner returned invalid JSON")
	}
	return []json.RawMessage{json.RawMessage(bytes.TrimSpace(raw))}, nil
}

// extractCodexPlannerReplayInput returns the completed planner output items
// that must be carried into the next HTTP-bridged WebSocket turn. This is
// required when the selected general account is an OpenAI-compatible account
// whose gateway path does not retain Responses state upstream: the next turn
// may contain only a previous_response_id and the new user input.
func extractCodexPlannerReplayInput(raw, requestBody []byte) ([]json.RawMessage, error) {
	seen := make(map[string]struct{})
	result := make([]json.RawMessage, 0)
	appendItem := func(item json.RawMessage) {
		item = json.RawMessage(bytes.TrimSpace(item))
		if len(item) == 0 || !json.Valid(item) {
			return
		}
		itemType := strings.TrimSpace(gjson.GetBytes(item, "type").String())
		if !isCodexPlannerReplayItemType(itemType) {
			return
		}
		key := strings.TrimSpace(gjson.GetBytes(item, "id").String())
		if key == "" {
			key = strings.TrimSpace(gjson.GetBytes(item, "call_id").String())
		}
		if key == "" {
			key = string(item)
		}
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		result = append(result, item)
	}
	appendOutput := func(value gjson.Result) {
		if !value.Exists() || !value.IsArray() {
			return
		}
		for _, item := range value.Array() {
			appendItem(json.RawMessage(item.Raw))
		}
	}

	if codexDedicatedImageRequestStream(requestBody) {
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		scanner.Buffer(make([]byte, 64*1024), 8<<20)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "" || payload == "[DONE]" || !json.Valid([]byte(payload)) {
				continue
			}
			value := gjson.Parse(payload)
			if value.Get("type").String() == "response.output_item.done" {
				appendItem(json.RawMessage(value.Get("item").Raw))
			}
			if value.Get("type").String() == "response.completed" {
				appendOutput(value.Get("response.output"))
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
		return result, nil
	}
	if !json.Valid(raw) {
		return nil, errors.New("codex planner returned invalid JSON")
	}
	appendOutput(gjson.GetBytes(raw, "output"))
	return result, nil
}

func isCodexPlannerReplayItemType(itemType string) bool {
	switch strings.TrimSpace(itemType) {
	case "message", "reasoning", "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output", "tool_search_call", "tool_search_output", "mcp_tool_call", "mcp_tool_call_output":
		return true
	default:
		return false
	}
}

func cloneGinContextForCodexPlanner(parent *gin.Context, ctx context.Context, body []byte, recorder *httptest.ResponseRecorder) (*gin.Context, error) {
	if parent == nil || parent.Request == nil {
		return nil, errors.New("codex planner request context is unavailable")
	}
	planner, _ := gin.CreateTestContext(recorder)
	planner.Request = parent.Request.Clone(ctx)
	planner.Request.Body = io.NopCloser(bytes.NewReader(body))
	planner.Request.ContentLength = int64(len(body))
	planner.Params = append(planner.Params[:0], parent.Params...)
	for key, value := range parent.Keys {
		planner.Set(key, value)
	}
	return planner, nil
}

func replayCodexPlannerResponse(c *gin.Context, recorder *httptest.ResponseRecorder) error {
	if c == nil || recorder == nil {
		return errors.New("codex planner response context is unavailable")
	}
	for key, values := range recorder.Header() {
		for _, value := range values {
			c.Writer.Header().Add(key, value)
		}
	}
	status := recorder.Code
	if status == 0 {
		status = http.StatusOK
	}
	c.Status(status)
	_, err := c.Writer.Write(recorder.Body.Bytes())
	return err
}

func writeJSONBytes(c *gin.Context, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	c.Status(http.StatusOK)
	_, err = c.Writer.Write(raw)
	return err
}
