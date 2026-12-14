package publicerror

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

var responseID = regexp.MustCompile(`^resp_[A-Za-z0-9_-]{1,128}$`)

// RewriteEvent replaces the error information in a declared upstream SSE/WS
// error frame. Successful frames are returned byte-for-byte. errorName may
// supply an SSE "event:" name for encodings with no type field in their data.
func RewriteEvent(payload []byte, eventName string, protocol Protocol) ([]byte, bool) {
	return RewriteEventWithResponse(payload, eventName, protocol, "", "")
}

// ObserveResponseID records a response ID only from a lifecycle event which
// has already entered the response stream, before any terminal failure.
func ObserveResponseID(payload []byte, eventName, current string) string {
	if eventName == "" {
		eventName = gjson.GetBytes(payload, "type").Str
	}
	if eventName == "response.created" || (eventName == "response.in_progress" && current == "") {
		id := gjson.GetBytes(payload, "response.id").Str
		if responseID.MatchString(id) {
			return id
		}
		return ""
	}
	return current
}

// RewriteEventWithResponse restores the requested model and a previously
// observed response ID on a failed terminal event.
func RewriteEventWithResponse(payload []byte, eventName string, protocol Protocol, publicModel, publicID string) ([]byte, bool) {
	if eventName == "" {
		eventName = gjson.GetBytes(payload, "type").Str
	}
	switch eventName {
	case "response.failed", "response.error", "error", "response.completed", "response.done",
		"response.incomplete", "response.cancelled", "response.canceled", "":
	default:
		if !bytes.Contains(payload, []byte(`"error"`)) ||
			!gjson.GetBytes(payload, "error").IsObject() {
			return payload, false
		}
		eventName = "error"
	}

	outer := gjson.ParseBytes(payload)
	nestedError := outer.Get("response.error")
	topError := outer.Get("error")
	status := int(outer.Get("status").Int())
	if protocol == Gemini {
		status = int(topError.Get("code").Int())
	}

	switch eventName {
	case "response.failed":
		e := Upstream(status, payload)
		return encode(gin.H{
			"type":            "response.failed",
			"sequence_number": sequenceNumber(outer),
			"response":        failedResponse(outer.Get("response"), e, publicModel, publicID),
		}), true
	case "error", "response.error":
		e := Upstream(status, payload)
		if protocol == OpenAI && !hasError(topError) && !hasError(nestedError) {
			// Responses sends a top-level error object with type="error".
			code := e.Code
			if code == "" {
				code = "server_error"
			}
			var param any
			if e.Param != "" {
				param = e.Param
			}
			return encode(gin.H{
				"type": eventName, "sequence_number": sequenceNumber(outer),
				"code": code, "message": e.Message, "param": param,
			}), true
		}
		event := e.Envelope(protocol)
		if protocol == OpenAI {
			event["type"] = eventName
			if outer.Get("event_id").Exists() {
				event["event_id"] = "evt_" + uuid.NewString()
			}
			if outer.Get("sequence_number").Exists() {
				event["sequence_number"] = sequenceNumber(outer)
			}
			if status != 0 {
				event["status"] = e.Status
			}
		}
		return encode(event), true
	case "":
		if !hasError(topError) || outer.Get("object").Exists() || outer.Get("choices").Exists() || outer.Get("candidates").Exists() {
			return payload, false
		}
		return encode(Upstream(status, payload).Envelope(protocol)), true
	default:
		if !hasError(nestedError) && !hasError(topError) {
			return payload, false
		}
		e := Upstream(status, payload)
		// Completion payloads can contain successful text and tool output.
		// Replace only the explicit error objects and keep their other fields.
		if hasError(nestedError) {
			payload, _ = sjson.SetBytes(payload, "response.error", e.Object())
		}
		if hasError(topError) {
			payload, _ = sjson.SetBytes(payload, "error", e.Object())
		}
		return payload, true
	}
}

// RewriteFailedResponse handles a non-streaming Responses object returned with
// HTTP 200 and status=failed, independent of the error transport status.
func RewriteFailedResponse(payload []byte) []byte {
	if gjson.GetBytes(payload, "status").Str == "failed" {
		return encode(failedResponse(gjson.ParseBytes(payload), Upstream(0, payload), "", ""))
	}
	if rewritten, changed := RewriteEvent(payload, "", OpenAI); changed {
		return rewritten
	}
	return payload
}

func hasError(value gjson.Result) bool {
	return value.Exists() && value.Type != gjson.Null
}

func failedResponse(original gjson.Result, e Error, publicModel, id string) gin.H {
	if !responseID.MatchString(id) {
		id = "resp_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	createdAt := original.Get("created_at").Int()
	if createdAt <= 0 {
		createdAt = time.Now().Unix()
	}
	errorObject := e.Object()
	if e.Code == "" {
		errorObject["code"] = "server_error"
	}
	response := gin.H{
		"id": id, "object": "response", "created_at": createdAt,
		"status": "failed", "output": []any{}, "error": errorObject,
	}
	if publicModel != "" {
		response["model"] = publicModel
	}
	return response
}

func sequenceNumber(frame gjson.Result) int64 {
	n := frame.Get("sequence_number").Int()
	if n < 0 {
		return 0
	}
	return n
}

func encode(value gin.H) []byte {
	// All payloads are composed of known JSON scalar, slice and map types.
	payload, _ := json.Marshal(value)
	return payload
}
