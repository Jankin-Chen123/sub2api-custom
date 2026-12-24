package publicerror

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Code-based messages are for gateway-owned codes and the documented upstream
// codes that Upstream explicitly recognizes.
const jsonObjectHint = "使用 json_object 格式时，请在输入消息中明确包含 JSON。"

func missingJSONObjectHint(text string) bool {
	return strings.Contains(text, "must contain the word 'json'") && strings.Contains(text, "json_object")
}

var messagesByCode = map[string]string{
	"invalid_prompt":                         "输入提示无效，请检查请求内容后重试。",
	"invalid_json_schema":                    "JSON Schema 无效，请检查响应格式。",
	"API_KEY_REQUIRED":                       "缺少 API 密钥，请通过请求头提供密钥。",
	"INVALID_API_KEY":                        "API 密钥无效，请检查客户端中的密钥配置。",
	"API_KEY_DISABLED":                       "API 密钥已停用，请在控制台检查密钥状态。",
	"API_KEY_EXPIRED":                        "API 密钥已过期，请更新密钥后重试。",
	"API_KEY_QUOTA_EXHAUSTED":                "API 密钥额度已用完，请检查密钥额度设置。",
	"API_KEY_AUTH_OVERLOADED":                "暂时无法验证 API 密钥，请稍后重试。",
	"INVALID_AUTH_RATE_LIMITED":              "无效鉴权尝试过多，请稍后重试。",
	"api_key_in_query_deprecated":            "请通过 Authorization 请求头传入 API 密钥。",
	"ACCESS_DENIED":                          "当前请求的 IP 未获授权，请检查 API 密钥的 IP 限制。",
	"USER_NOT_FOUND":                         "此 API 密钥关联的用户不可用，请检查密钥配置。",
	"USER_INACTIVE":                          "用户账号已停用，请联系管理员。",
	"GROUP_DELETED":                          "API 密钥所属分组已删除，请选择可用分组。",
	"GROUP_DISABLED":                         "API 密钥所属分组已停用，请选择可用分组。",
	"GROUP_NOT_ALLOWED":                      "当前账号无权使用此 API 密钥所属分组，请选择可用分组。",
	"SUBSCRIPTION_NOT_FOUND":                 "此分组没有有效订阅，请在控制台检查订阅状态。",
	"SUBSCRIPTION_INVALID":                   "订阅当前不可用，请在控制台检查订阅状态。",
	"USAGE_LIMIT_EXCEEDED":                   "订阅额度暂时用完，请等待额度恢复后重试。",
	"INSUFFICIENT_BALANCE":                   "当前站点余额不足，请在控制台检查余额。",
	"billing_error":                          "计费校验未通过，请在控制台检查余额、订阅和额度。",
	"billing_service_error":                  "计费服务暂时不可用，请稍后重试。",
	"insufficient_quota":                     "API 密钥额度已用完，请检查密钥额度设置。",
	"gateway_queue_full":                     "待处理请求过多，请稍后重试。",
	"gateway_concurrency_limit":              "并发请求数已达上限，请减少并发后重试。",
	"rate_limit_exceeded":                    RateLimited,
	"context_length_exceeded":                "输入超过模型的上下文长度限制，请缩短输入或压缩对话历史。",
	"request_too_large":                      "请求体过大，请缩小请求体后重试。",
	"response_too_large":                     "响应内容过大，请减少预期输出后重试。",
	"stream_timeout":                         "响应流等待超时，请稍后重试。",
	"stream_read_error":                      "读取响应流时连接中断，请重试。",
	"stream_incomplete":                      "响应流提前结束，请重试。",
	"previous_response_not_found":            "无法继续此对话，请重新连接并发送完整的对话历史。",
	"previous_response_id_not_found":         "无法继续此对话，请重新连接并发送完整的对话历史。",
	"invalid_previous_response_id":           "previous_response_id 无效，请使用有效的响应 ID 或发送完整的对话历史。",
	"IMAGE_TASK_NOT_FOUND":                   "未找到此图片任务，请检查任务 ID。",
	"IMAGE_TASK_FORBIDDEN":                   "此 API 密钥无权访问该图片任务。",
	"IMAGE_TASK_UNAVAILABLE":                 "暂时无法查询图片任务，请稍后重试。",
	"IMAGE_TASK_ERROR":                       "图片任务处理失败，请稍后重试。",
	"BATCH_IMAGE_JOB_NOT_FOUND":              "未找到此批量图片任务，请检查任务 ID。",
	"BATCH_IMAGE_ITEM_NOT_FOUND":             "未找到此批量图片项，请检查任务 ID 和条目 ID。",
	"BATCH_IMAGE_INVALID_ITEMS":              "批量图片任务的条目无效，请检查提交数据。",
	"BATCH_IMAGE_INVALID_MODEL":              "请指定支持批量生成的图片模型。",
	"BATCH_IMAGE_DUPLICATE_CUSTOM_ID":        "每个图片条目的 custom_id 须唯一。",
	"BATCH_IMAGE_INVALID_REFERENCE_IMAGE":    "参考图片无效，请检查文件格式和内容。",
	"BATCH_IMAGE_REFERENCE_IMAGES_TOO_LARGE": "参考图片过大，请缩小后重试。",
	"BATCH_IMAGE_PROMPT_TOO_LONG":            "图片提示词过长，请缩短后重试。",
	"BATCH_IMAGE_INSUFFICIENT_BALANCE":       "当前站点余额不足，无法提交此批量图片任务。",
	"BATCH_IMAGE_NOT_READY":                  "批量图片任务尚未完成，请稍后查询。",
	"BATCH_IMAGE_OUTPUT_DELETED":             "此批量图片任务的结果已删除。",
	"BATCH_IMAGE_ITEM_FAILED":                "该图片条目生成失败。",
	"BATCH_IMAGE_DOWNLOAD_LIMITED":           "下载请求过多，请稍后重试。",
	"model_specific_rejection":               "当前模型不支持 reasoning.mode，请调整此参数或更换模型。",
	"model_not_supported":                    "所选模型不支持此接口，请选择支持该模型的接口。",
	"model_not_found":                        "所选模型当前不可用，请查看可用模型列表后重试。",
	"compact_not_supported":                  "此模型当前无法处理对话压缩请求，请稍后重试。",
	"cached_content_model_mismatch":          "请求模型必须与创建缓存时使用的模型一致。",
	"duplicate_request_field":                "请求中有重复声明的字段，请移除重复字段。",
	"invalid_encrypted_content":              "加密的上下文已失效，请移除相应内容或重新发送明文对话历史。",
	"invalid_json":                           "请求体不是有效的 JSON，请检查格式后重试。",
	"misalignment_policy_violation":          "请求内容触发安全策略，请调整输入后重试。",
	"moderation_blocked":                     "请求内容触发安全策略，请调整输入后重试。",
	"image_rate_limit":                       "图片生成请求暂时受限，请稍后重试。",
	"content_policy_violation":               "请求内容触发安全策略，请调整输入后重试。",
	"content_filter":                         "请求内容触发安全策略，请调整输入后重试。",
	"cyber_policy":                           "请求内容触发安全策略，请调整输入后重试。",
	"cyber_policy_violation":                 "请求内容触发安全策略，请调整输入后重试。",
	"session_blocked_by_cyber_policy":        "当前会话受安全策略限制，请开启新会话。",
	"invalid_size":                           "图片尺寸不受支持，请调整尺寸后重试。",
	"image_invalid_size":                     "图片尺寸不受支持，请调整尺寸后重试。",
	"image_too_large":                        "图片过大，请缩小图片后重试。",
	"invalid_image":                          "无法读取图片，请检查图片文件后重试。",
	"invalid_image_format":                   "图片格式不受支持，请更换图片格式后重试。",
	"image_parse_error":                      "无法读取图片，请检查图片文件后重试。",
	"invalid_image_url":                      "图片链接无效，请检查链接地址和访问权限。",
	"invalid_tool_arguments":                 "工具参数无效，请检查工具定义和参数格式。",
	"invalid_function_parameters":            "函数参数定义无效，请检查 JSON Schema。",
	"invalid_file":                           "文件参数无效，请检查文件类型和引用。",
	"unsupported_file":                       "文件类型不受支持，请更换文件格式后重试。",
	"image_task_not_found":                   "未找到此图片任务，请检查任务 ID。",
	"IMAGE_QUEUE_FULL":                       "图片生成队列已满，请稍后重试。",
	"IMAGE_QUEUE_UNAVAILABLE":                "图片生成暂时不可用，请稍后重试。",
	"image_upstream_timeout":                 "图片生成超时，请稍后重试。",
	"image_prompt_too_long":                  "图片提示词过长，请缩短后重试。",
	"image_submission_unknown":               "暂无法确认图片任务是否提交成功，请先查询任务状态。",
	"service_tier_not_allowed":               "当前分组不允许所选服务等级，请调整 service_tier 后重试。",
	"reasoning_effort_not_allowed":           "当前分组不允许所选推理强度，请调整 reasoning.effort 后重试。",
	"prompt_guard_blocked":                   "请求内容触发安全策略，请调整输入后重试。",
	"prompt_guard_unavailable":               "服务暂时无法完成请求校验，请稍后重试。",
	"prompt_guard_invalid_response":          "服务暂时无法完成请求校验，请稍后重试。",
	"policy_violation":                       "请求内容触发安全策略，请调整输入后重试。",
	"image_generation_failed":                "图片生成失败，请稍后重试。",
	"idempotency_conflict":                   "此幂等键已用于其他参数，请更换幂等键后重试。",
}

var legacyMessages = map[string]string{
	"Request blocked by safeguards":                                           messagesByCode["content_policy_violation"],
	"No compatible Gemini accounts available for Interactions API":            "当前没有支持 Interactions API 的 Gemini 账号。",
	"video_read requires an OpenAI OAuth or video_read-enabled API key group": "video_read 需要 OpenAI OAuth 或已开启视频读取的 API 密钥分组。",
	"video_read requires an OpenAI OAuth or video_read-enabled API key model": "video_read 需要 OpenAI OAuth 或已开启视频读取的 API 密钥模型。",
	"video_read is not available on the upstream ChatGPT account plan (video_understanding tool is not enabled for this workspace or subscription; use a ChatGPT Plus or Pro account)": "当前账号套餐未开放 video_read，请换用支持视频理解的账号。",

	"Invalid API key":                                       messagesByCode["INVALID_API_KEY"],
	"API key is required":                                   messagesByCode["API_KEY_REQUIRED"],
	"API key is disabled":                                   messagesByCode["API_KEY_DISABLED"],
	"API key 已过期":                                           messagesByCode["API_KEY_EXPIRED"],
	"API key 额度已用完":                                         messagesByCode["API_KEY_QUOTA_EXHAUSTED"],
	"API Key 所属分组已删除":                                       messagesByCode["GROUP_DELETED"],
	"API Key 所属分组已停用":                                       messagesByCode["GROUP_DISABLED"],
	"API Key 所属专属分组不再允许当前用户使用":                              messagesByCode["GROUP_NOT_ALLOWED"],
	"Too many invalid authentication attempts; retry later": messagesByCode["INVALID_AUTH_RATE_LIMITED"],
	"Query parameter api_key is deprecated. Use Authorization header or key instead.": "请通过 Authorization 请求头或 key 参数传入 API 密钥。",
	"API key authentication is temporarily unavailable":                               messagesByCode["API_KEY_AUTH_OVERLOADED"],
	"User associated with API key not found":                                          messagesByCode["USER_NOT_FOUND"],
	"User account is not active":                                                      messagesByCode["USER_INACTIVE"],
	"No active subscription found for this group":                                     messagesByCode["SUBSCRIPTION_NOT_FOUND"],
	"Insufficient account balance":                                                    messagesByCode["INSUFFICIENT_BALANCE"],
	"insufficient balance":                                                            messagesByCode["INSUFFICIENT_BALANCE"],
	"Image generation is not enabled for this group":                                  "当前分组未开放图像生成，请选择支持图像生成的分组。",
	"This group is restricted to Claude Code clients":                                 "当前分组仅开放给 Claude Code 客户端，请更换客户端或分组。",
	"daily usage limit exceeded":                                                      "订阅日额度已用完，请等待额度恢复后重试。",
	"weekly usage limit exceeded":                                                     "订阅周额度已用完，请等待额度恢复后重试。",
	"monthly usage limit exceeded":                                                    "订阅月额度已用完，请等待额度恢复后重试。",
	"api key 5小时限额已用完":                                                                "API 密钥的 5 小时额度已用完，请等待额度恢复后重试。",
	"api key 1天限额已用完":                                                                 "API 密钥日额度已用完，请等待额度恢复后重试。",
	"api key 7天限额已用完":                                                                 "API 密钥周额度已用完，请等待额度恢复后重试。",
	"group requests-per-minute limit exceeded":                                        "当前分组的每分钟请求数已达上限，请稍后重试。",
	"user requests-per-minute limit exceeded":                                         "当前账号的每分钟请求数已达上限，请稍后重试。",
	"prompt is too long":                                                              messagesByCode["context_length_exceeded"],
	"Request body is empty":                                                           "请求体为空，请提供请求数据。",
	"Failed to read request body":                                                     "无法读取请求体，请检查请求数据是否完整。",
	"Timed out reading request body":                                                  "读取请求体超时，请检查网络连接后重试。",
	"Failed to parse request body":                                                    "无法解析请求体，请检查 JSON 格式。",
	"Invalid request body":                                                            "请求体无效，请检查 JSON 格式。",
	"Invalid JSON":                                                                    "请求体不是有效的 JSON，请检查格式后重试。",
	"invalid JSON payload":                                                            "请求数据不是有效的 JSON，请检查格式后重试。",
	"Request body must be valid UTF-8 JSON. Send UTF-8 encoded bytes.":                "请求体须使用 UTF-8 编码的有效 JSON。",
	"OpenAI WSv1 is temporarily unsupported. Please enable responses_websockets_v2.":      "Responses WebSocket v1 暂不可用，请使用 WebSocket v2。",
	"This account only allows Codex official clients":                                     "此接口仅兼容官方 Codex 客户端。",
	"Responses WebSocket API only supports OpenAI-compatible models for composite groups": "此模型不支持 Responses WebSocket，请更换模型。",
	"model switch requires reconnect":                                                     "切换模型前，请重新建立 WebSocket 连接。",
	"model is required":                                                                   "请求缺少 model 字段，请指定模型。",
	"Missing model in URL":                                                                "请求路径缺少模型名称。",
	"Invalid model in URL":                                                                "请求路径中的模型名称无效。",
	"request_id is required":                                                              "请求缺少 request_id 字段。",
	"API key group is required":                                                           "请先为 API 密钥选择可用分组。",
	"API key is not assigned to a group":                                                  "请先为 API 密钥选择可用分组。",
	"API Key is not assigned to any group and cannot be used. Please contact the administrator to assign it to a group.":        "API 密钥尚未分组，请联系管理员设置分组后重试。",
	"This group does not allow /v1/messages dispatch":                                                                           "当前分组未开放 Messages 接口。",
	"This model is not supported on the Chat Completions endpoint":                                                              "此模型不支持 Chat Completions 接口，请更换模型或接口。",
	"Unsupported responses subpath":                                                                                             "此 Responses 子路径不可用，请检查请求路径。",
	"invalid stream field type":                                                                                                 "stream 须为布尔值 true 或 false。",
	"This group is restricted to Claude Code clients (/v1/messages only)":                                                       "当前分组仅开放给 Claude Code 客户端使用 /v1/messages。",
	"previous_response_id is not supported for this composite model; resend the full conversation without previous_response_id": "此模型无法使用 previous_response_id 续接，请发送完整的对话历史。",
	"previous_response_id belongs to a response owned by a different account; continue on the account that owns this response state or start a new response": "无法使用 previous_response_id 续接，请发送完整的对话历史。",
	"Codex alpha search is only available for OpenAI and Composite groups":                                                                                   "当前分组未开放搜索接口。",
	"Codex alpha search only supports OpenAI models for Composite groups":                                                                                    "所选模型不支持此搜索接口，请更换模型。",
	"搜索接口暂不可用。":                                                             "搜索接口暂不可用。",
	"query is required":                                                     "请求缺少 query 字段。",
	"previous_response_id is not available for this user":                   messagesByCode["previous_response_not_found"],
	"previous_response_id must be a response.id (resp_*), not a message id": "previous_response_id 须填写以 resp_ 开头的响应 ID。",
	"function_call_output requires call_id on HTTP requests; continuation via previous_response_id is only supported on Responses WebSocket v2":                                  "请为 function_call_output 提供 call_id。通过 previous_response_id 续接时请使用 Responses WebSocket。",
	"function_call_output requires item_reference ids matching each call_id on HTTP requests; continuation via previous_response_id is only supported on Responses WebSocket v2": "请为每个 call_id 提供匹配的 item_reference。通过 previous_response_id 续接时请使用 Responses WebSocket。",
	"previous_response_id requires an OpenAI API-key account for HTTP requests":                                                                                                  "此接口当前无法使用 previous_response_id 续接，请发送完整的对话历史。",
	"Previous response not found; reconnect with full input history.":                                                                                                            messagesByCode["previous_response_not_found"],
	"Request body buffering capacity is exhausted; retry later":                                                                                                                  Unavailable,
	"Too many pending requests, please retry later":                                                                                                                              messagesByCode["gateway_queue_full"],
	"Too many open WebSocket connections, please retry later":                                                                                                                    "打开的 WebSocket 连接过多，请关闭闲置连接后重试。",
	"WebSocket upgrade required (Upgrade: websocket)":                                                                                                                            "此接口需要 WebSocket 连接，请发送正确的 Upgrade 请求头。",
	"missing first response.create message":                                                                                                                                      "连接后请先发送 response.create 消息。",
	"unsupported websocket message type":                                                                                                                                         "请使用接口支持的 WebSocket 消息类型。",
	"model is required in first response.create payload":                                                                                                                         "首条 response.create 消息缺少 model 字段。",
	"billing check failed":                             messagesByCode["billing_error"],
	"too many concurrent requests, please retry later": messagesByCode["gateway_concurrency_limit"],
	"该会话已被网络安全策略屏蔽，请开启新会话 / This session is blocked by cyber-security policy, please start a new session": messagesByCode["session_blocked_by_cyber_policy"],
	"session blocked by cyber-security policy":                         messagesByCode["session_blocked_by_cyber_policy"],
	"Output blocked by content filtering policy":                       "请求内容触发安全策略，请调整输入后重试。",
	"content moderation blocked this request":                          messagesByCode["content_policy_violation"],
	"Request blocked by upstream cyber-security policy":                messagesByCode["content_policy_violation"],
	"CachedContent not found (or permission denied)":                   "缓存不存在、已过期或当前密钥无权访问，请检查缓存引用。",
	"Cached content is too small":                                      "缓存内容太短，请增加输入内容后重试。",
	"Invalid cachedContent reference":                                  "cachedContent 引用无效，请检查缓存资源名称。",
	"cachedContent is not supported on this route":                     "此接口不支持 cachedContent。",
	"Explicit context caching is not supported for this API key group": "当前 API 密钥所属分组未开放显式上下文缓存。",
	"Invalid pageToken":                                                "pageToken 无效，请使用前一页提供的分页标记。",
	"pageSize must be a non-negative integer":                          "pageSize 须为非负整数。",
	"Invalid days, allowed range is 1-90":                              "days 须为 1 至 90 之间的整数。",
	"Live call not found":                                              "未找到此 Live 通话，请检查通话 ID。",
	"Video request not found":                                          "未找到此视频任务，请检查任务 ID。",
	"image task result not found":                                      messagesByCode["image_task_not_found"],
	"Service temporarily unavailable":                                  Unavailable,
	"服务暂时不可用，请稍后重试。":                                                   Unavailable,
	"服务处理请求时发生错误，请稍后重试。":                                               Internal,
	"请求参数无效，请检查接口要求后重试。":                                               Invalid,
	"请求暂时受限，请稍后重试。":                                                    RateLimited,
}

var safeMessages = func() map[string]struct{} {
	result := make(map[string]struct{}, len(messagesByCode)+len(legacyMessages))
	for _, message := range messagesByCode {
		result[message] = struct{}{}
	}
	for _, message := range legacyMessages {
		result[message] = struct{}{}
	}
	return result
}()

var requestSizeMessage = regexp.MustCompile(`^Request body too large, limit is ([0-9]{1,12})(MB|B)$`)

func localMessage(status int, errType, code, diagnostic string) string {
	diagnostic = strings.TrimSpace(diagnostic)
	if status == http.StatusBadRequest && missingJSONObjectHint(diagnostic) {
		return jsonObjectHint
	}
	// Known local limits can include a number. Other dynamic inputs are not
	// interpolated, including values and names reported by validators.
	if status == http.StatusRequestEntityTooLarge {
		if match := requestSizeMessage.FindStringSubmatch(diagnostic); len(match) == 3 {
			return "请求体过大，大小上限为 " + match[1] + " " + match[2] + "。"
		}
		return messagesByCode["request_too_large"]
	}
	if status >= 500 {
		switch {
		case status == http.StatusGatewayTimeout || code == "image_upstream_timeout":
			return "服务处理超时，请稍后重试。"
		case code == "prompt_guard_unavailable" || code == "prompt_guard_invalid_response":
			return messagesByCode[code]
		case code == "response_too_large" || code == "stream_timeout" || code == "stream_read_error" || code == "stream_incomplete":
			return messagesByCode[code]
		case code == "billing_service_error" || errType == "billing_service_error":
			return messagesByCode["billing_service_error"]
		case status == http.StatusInternalServerError:
			return Internal
		default:
			return Unavailable
		}
	}
	if errType != "upstream_error" && errType != "server_error" {
		if _, ok := safeMessages[diagnostic]; ok {
			return diagnostic
		}
		if message, ok := legacyMessages[diagnostic]; ok {
			return message
		}
		switch {
		case status == http.StatusBadRequest && (strings.HasPrefix(diagnostic, "response.create payload declares field ") ||
			strings.HasPrefix(diagnostic, "websocket request payload declares field ")):
			_, remainder, _ := strings.Cut(diagnostic, " declares field ")
			field, _ := strconv.Unquote(strings.TrimSuffix(remainder, " more than once"))
			return ConflictingField(field).Message
		case status == http.StatusBadRequest && strings.HasPrefix(diagnostic, "gpt-6.1-sol does not support reasoning effort "):
			return "当前模型不支持所选推理强度，请调整 reasoning.effort 后重试。"
		case status == http.StatusBadRequest && strings.HasPrefix(diagnostic, "model ") && strings.HasSuffix(diagnostic, " does not support video_read"):
			return "当前模型不支持 video_read，请更换支持视频理解的模型。"
		case status == http.StatusBadRequest && strings.HasPrefix(diagnostic, "model ") &&
			strings.Contains(diagnostic, " has no pricing configured and cannot be billed"):
			return "所选模型暂不可用，请更换模型或联系支持。"
		case status == http.StatusBadRequest && strings.HasSuffix(diagnostic, "endpoint: omit it and send the full input with store=false"):
			field, _, _ := strings.Cut(diagnostic, " ")
			if field == "conversation" || field == "previous_response_id" {
				return "请移除 " + field + "，设置 store=false 并发送完整输入。"
			}
			return "此接口需要完整输入，请移除会话状态字段并设置 store=false。"
		case status == http.StatusBadRequest && strings.Contains(diagnostic, " requires Responses for tool calls"):
			return "当前模型的工具调用请使用 Responses 接口。"
		case status == http.StatusBadRequest && strings.Contains(diagnostic, "is not supported on OpenCode standard gateway"):
			return "所选模型不支持此接口，请选择支持该模型的接口。"
		case status == http.StatusBadRequest && strings.HasSuffix(diagnostic, " is not available for this group"):
			return "所选模型未在当前分组开放，请查看可用模型列表。"
		case status == http.StatusBadRequest && strings.HasPrefix(diagnostic, "Model "):
			switch {
			case strings.Contains(diagnostic, "continue previous_response_id"):
				return "此模型无法使用 previous_response_id 续接，请发送完整的对话历史。"
			case strings.HasSuffix(diagnostic, "support /responses/compact"):
				return "此模型不支持 /responses/compact 接口，请选择支持对话压缩的模型。"
			case strings.HasSuffix(diagnostic, "support /responses/input_tokens"):
				return "此模型不支持 /responses/input_tokens 接口。"
			case strings.HasSuffix(diagnostic, "configure an explicit composite route"):
				return "当前分组中的模型名称存在歧义，请选择明确的模型名称。"
			default:
				return messagesByCode["model_not_found"]
			}
		case status == http.StatusBadRequest && strings.HasPrefix(diagnostic, "Invalid type for 'stream'"),
			status == http.StatusBadRequest && strings.HasPrefix(diagnostic, "stream must be a boolean"),
			status == http.StatusBadRequest && strings.HasPrefix(diagnostic, "stream field must be a boolean"):
			return "stream 须为布尔值 true 或 false。"
		case status == http.StatusForbidden && strings.HasPrefix(diagnostic, "Access denied. Your IP is "):
			return messagesByCode["ACCESS_DENIED"]
		case status == http.StatusBadRequest && strings.HasPrefix(diagnostic, "ttl exceeds the maximum allowed "):
			return "ttl 超出支持范围，请缩短缓存有效期后重试。"
		case (status == http.StatusNotFound || status == http.StatusForbidden) && strings.HasPrefix(diagnostic, "Model "):
			return messagesByCode["model_not_found"]
		case status == http.StatusBadRequest && strings.HasPrefix(diagnostic, "Ambiguous model "):
			return "模型名称对应多个可用选项，请在模型列表中选择具体名称。"
		case (status == http.StatusNotFound || status == http.StatusBadRequest) && strings.Contains(diagnostic, "is not supported for this platform"):
			return "当前分组未开放此接口，请检查接口路径和分组设置。"
		}
	}
	if message := messagesByCode[code]; message != "" {
		return message
	}
	if message := messagesByCode[errType]; message != "" {
		return message
	}
	switch status {
	case http.StatusUnauthorized:
		return messagesByCode["INVALID_API_KEY"]
	case http.StatusForbidden:
		return "当前请求未获授权，请检查密钥权限和分组设置。"
	case http.StatusNotFound:
		return "找不到请求的资源或接口，请检查路径和资源 ID。"
	case http.StatusConflict:
		return "请求与资源的当前状态冲突，请刷新状态后重试。"
	case http.StatusRequestTimeout:
		return "请求超时，请稍后重试。"
	case http.StatusTooManyRequests:
		return RateLimited
	case 499:
		return "客户端连接已关闭。"
	default:
		return Invalid
	}
}
