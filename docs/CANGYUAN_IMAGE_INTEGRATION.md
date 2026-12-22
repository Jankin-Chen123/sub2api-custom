# 沧元专用生图集成开发指南

> 2026-12-17 更新。新版沧元使用基础模型，尺寸和画质分开传递。旧版 POC 的结果仅供历史排查。上线前请检查生图任务、Worker、Codex 桥接、分组权限和对象存储配置。

本文说明如何在 sub2api 的同一分组中安全混用普通账号与沧元专用生图账号，并为直接 Images API、Codex 自动生图和用户生图工作台提供统一执行基础。行为验收以 `openspec/changes/add-cangyuan-dedicated-image-routing/` 为准。

## 按账号同步沧元渠道

在「系统设置 → 生图设置 → 沧元渠道同步」选择已配置的沧元生图专用账号，填写沧元个人资料中的数字用户 ID 和访问令牌，点击「验证并绑定」。每个站内生图账号独立绑定。生图 API Key 仍由账号管理维护。保存访问令牌前需要配置持久的 `TOTP_ENCRYPTION_KEY`。不要随意更换已在使用的加密密钥，否则已有密文可能无法读取。

- 初次绑定使用沧元 `GET /api/token/` 分页匹配脱敏密钥。仅接受唯一匹配的有效密钥，再以 `GET /api/token/{id}` 校对编号、脱敏值和按模型配置的路由。更换账号的生图 Key 后需重新验证绑定。令牌使用已有的 AES-GCM 加密服务保存，管理接口不返回明文或密文。
- 每次同步分开请求管理接口和 `GET /v1/models`。前者使用访问令牌与 `New-Api-User`，后者只使用生图 Key。绑定后的可售渠道取本站模型映射、密钥可见模型、路由中明确选中的来源与可解析的公开计价目录的交集。排除禁用模型、禁用来源和不支持的计价方式。同组有已绑定账号时，未绑定账号不参与目录、报价和提交，即使已绑定账号暂时繁忙也不降级。全组尚未绑定时沿用原有目录。站内模型映射仍是准入条件，不自动修改。
- 每个已绑定账号首次验证后每 24 小时检查一次。公开价格目录跨账号共享，同样按 24 小时缓存。进程启动时读取持久化结果，只有过期、没有有效快照或绑定凭据改变时才重新检查。后台「立即检查」跳过缓存，检查当前账号的路由和模型，并刷新共享价格，下一次检查从本次结束起算。页面会列出最近成功时间、下次检查时间和本次来源变化。
- 价格检查失败时保留上次成功的价格目录，服务重启后仍可恢复。后台提示正在使用旧价，直到成功获取并解析新目录才替换。首次同步没有可用价格时无法报价。渠道授权单独检查，确认撤销的来源立即从可用目录移除，无法确认密钥权限时暂停该账号的新报价。失败后按下次检查时间重试，也可点击「立即检查」。
- 「查看上游来源」只读展示上游配置。渠道启停与顺序在沧元网站设置，本站忽略旧的本地来源规则。价格仍由现有价格配置和分组计费规则决定。同一规格的授权来源有不同成本时，价格配置显示成本、自动售价和毛利区间，手动定价下限取其中最高成本。
- 工作台从目录读取渠道显示名、可用画质、比例、尺寸预设、普通及高画质像素分档、参考图和蒙版能力。第三方原生渠道按来源声明开放 PNG、JPEG 和 WebP，透明背景不可搭配 JPEG。缺少明确参考图规格时保留既有 9 张限制，`max_images` 不作为参考图上限。Codex 无显式参数走网页端，指定尺寸、质量、输出格式或透明背景时走第三方原生。工作台打开、重新可见、同浏览器其他标签页通知更新及每 24 小时会刷新本站目录。所选渠道消失时需重新选择。
- 同一模型和渠道有多个来源时，按沧元设置的顺序使用第一个支持全部请求参数的来源。不按负载、耗时或失败次数排序，不另设来源冷却，也不跨渠道改派。
- 报价锁定来源和计费快照，提交前复核执行账号。平台兜底开关不扩大本站采购范围。已提交任务仍使用原账号轮询。已确认全部匹配账号撤销授权时，尚未提交的任务释放预扣。账号繁忙和检查失败不作为撤权依据。
- 管理端 `GET /api/v1/admin/settings/image-routes` 返回各账号状态与渠道。向相同路径发送 `PUT`，首次绑定或轮换需要 `account_id`、`user_id` 和 `access_token`，手动同步仅传 `account_id`。两种操作都只向沧元发送读取请求，不提交生图任务。

## 当前实现边界

- 已实现：`general/image_only` 强隔离、沧元 adapter、PostgreSQL 任务状态机、加密 PostgreSQL 临时 payload、对象存储、余额/订阅幂等结算、Images API、鉴权 content 代理和用户工作台。
- 默认关闭：`dedicated_image.enabled=false`、`worker_enabled=false`、`fallback_to_general=false`；升级不会自动改变现有流量。
- Codex 桥接默认关闭：除 `dedicated_image.enabled` 与 `worker_enabled` 外，还必须显式开启 `dedicated_image.codex_bridge_enabled`；HTTP `/responses`（含 SSE）与 Responses WebSocket 的协议桥接代码及本地 fake 回归已接入，WebSocket 整个会话走普通账号的 HTTP planner。真实本机 `codex-cli 0.116.0` 的 HTTP/SSE 与 WebSocket 非 JSON 交互模式已显示 `generated image`，证明核心客户端图片呈现链路；`--json` 只输出另一种事件投影。Responses Lite 不进入该桥接，完整断线/usage 语义仍待验收，因此正式开关继续保持关闭。
- Codex 规划阶段只选择 `general` 且具备 Responses 能力的账号；`image_only` 账号只由持久图片 Worker 调用。这样 HTTP 的 `previous_response_id` 与 WebSocket 的长上下文回放不会把对话交给沧元账号，也不会静默降级到只支持 Chat Completions 的账号。
- 真实上游状态：使用本地 key 在香港节点环境下完成了 `/v1/models`、1K/2K/4K generation、1K `b64_json`、1K 异步提交/轮询、JSON 基础 edit、multipart 重复 `image` 和 multipart mask 的脱敏 POC；JSON-mask 直传返回 502，因此带 mask 请求会自动内部转 multipart。本轮结论仅适用于香港节点环境，也未把任何 key、上游任务 ID 或签名 URL 写入文档。完整边界仍以 `docs/CANGYUAN_REAL_POC_RESULTS.md` 为准。
- 对象存储限制：任务只保存对象 key，读取使用当前对象存储配置。结果保留期内不得切换 endpoint/bucket；若必须切换，应先迁移旧对象或保持旧存储可读。

### 启用配置

```yaml
dedicated_image:
  enabled: true
  worker_enabled: true
  codex_bridge_enabled: false # 真实 POC 与回归通过后再改为 true
  fallback_to_general: false
  lease_duration_seconds: 60
  poll_interval_seconds: 2
  retry_delay_seconds: 10
  idle_delay_milliseconds: 500
  recovery_interval_seconds: 60
  sync_wait_timeout_seconds: 360
  payload_ttl_hours: 6
  max_submit_attempts: 3
  recovery_limit: 100
  result_prefix: images/cangyuan
  max_output_bytes: 67108864
```

还必须启用并完整配置现有 `image_storage`。建议首次上线保持 `fallback_to_general=false`，只给测试分组配置 `image_only` 账号。

## 1. 最终用户体验

管理员把沧元 API Key 作为一个现有 OpenAI API Key 账号加入目标组，账号用途选择“生图专用账号（沧元）”，使用预填的 Base URL，点击“拉取上游模型”，勾选需要的基础模型后保存。用户仍只持有自己的 Sub2API API Key。

- 普通聊天、写代码、工具调用：继续使用组内普通账号。
- 直接调用 Images API：优先使用组内沧元账号。
- Codex 明确要求生图：原普通账号先理解当前完整对话并整理图片计划，沧元只执行图片生成，结果回到同一 Codex 任务。
- 生图工作台：用户选择自己的 Sub2API API Key、基础模型和生图渠道，在“额外参数”中按渠道设置尺寸和画质，确认报价后查看进度和下载结果。

这不是把用户对话“切给沧元”。文本会话和图片任务是两条关联但独立的链路。

## 2. 已有能力与需要补齐的部分

### 可复用

- `backend/internal/handler/openai_images.go`：Images API envelope 与入口。
- `backend/internal/service/openai_images.go`：现有图片转发、模型映射、计费和审核链路。
- `backend/internal/handler/image_task_handler.go`、`backend/internal/service/image_task.go`：现有异步 API 形态与对象存储思路。
- `backend/internal/service/image_generation_intent.go`：显式生图意图检测和被动 namespace 排除。
- `backend/internal/service/openai_account_scheduler.go`：优先级、并发和账号选择基础。
- `backend/internal/service/openai_codex_transform.go`：Codex native 图片工具注入基础。
- `backend/internal/service/openai_gateway_forward.go`、`backend/internal/handler/openai_gateway_handler.go`：HTTP/SSE/Responses WebSocket 转发。
- `buildOpenAIEndpointURL` 和 `GetOpenAIBaseURL()`：自定义 Base URL 及防重复 `/v1`。

### 必须新增或替换

- 账号用途强隔离。
- 沧元专用协议适配器和真实契约测试。
- Codex 工具截获、上下文规划和图片结果回填。
- PostgreSQL 持久图片任务与多实例 Worker。
- 工作台用户 API 和页面。

现有 `docs/ASYNC_IMAGE_TASKS.md` 描述的是已发布的 Redis/进程内异步实现。在本设计完成前它仍是当前行为文档；新实现上线时必须同步修订该文档，不能提前把计划写成既成事实。

## 3. 账号配置

以下示例展示管理员手动拉取后仅勾选 GPT Image 2 的保存结果。

```json
{
  "extra": {
    "account_purpose": "image_only"
  },
  "credentials": {
    "api_key": "<encrypted by existing account flow>",
    "base_url": "https://ai.cangyuansuanli.cn/v1",
    "model_mapping": { "gpt-image-2": "gpt-image-2" }
  }
}
```

规则：

- `account_purpose` 只有 `general` 和 `image_only`。
- 缺失默认 `general`，因此数据库不需要为旧账号补写数据。
- `image_only` 第一版必须是 OpenAI API Key 账号；UI 明确标注沧元。
- Base URL 不应要求管理员手写 `/v1/images/...`。
- `model_mapping` 仅保存手动勾选的同名基础模型。空白名单、通配符、自定义目标和旧版分辨率后缀都不能作为新配置保存。
- 首次使用、旧账号迁移、更换密钥或上游新增模型时，手动拉取 `/v1/models`，核对选择并保存。重新拉取会替换当前选择。

## 4. 路由算法

调度输入新增内部字段 `stage`：

```go
type RequestStage string

const (
    StageText           RequestStage = "text"
    StageImagePlanning  RequestStage = "image_planning"
    StageImageExecution RequestStage = "image_execution"
)
```

候选过滤伪代码：

```text
if stage in [text, image_planning]:
    candidates = accounts where purpose == general

if stage == image_execution:
    candidates = accounts where purpose == image_only
      and account belongs to resolved group
      and model is supported and allowed by any explicit restrictions
      and account is enabled/healthy
      and concurrency is available

    if candidates empty and explicit fallback enabled:
        candidates = general accounts explicitly configured for the Cangyuan adapter
```

过滤之后继续用现有 priority、并发和调度算法。用途过滤必须发生在所有重试和候选重建之前，防止普通请求从旁路进入 image-only。

`fallback_to_general` 同时控制专线任务兜底与标准图片别名的入口兼容行为。对已经进入持久任务的请求，候选普通账号必须同时满足：OpenAI API Key 类型、HTTPS `base_url`、非空 `api_key`，并且为已锁定线路的任务提供沧元官方地址与同名基础模型白名单。任务提交时仍会再次校验请求模型和映射；不兼容配置会终态失败，不会无限重试。对 `gpt-image-1`、`gpt-image-1.5`、`gpt-image-2` 这类已识别但沧元无法完整表达的 Images 请求，关闭回落时入口直接返回明确的 4xx；显式开启后才保留旧通用 Images 路由。生产环境建议保持关闭，避免不支持生图的普通账号产生连续 403/502。

### 任务粘性

提交前的明确连接失败可以重新选另一个合格专用账号。只要请求可能已到上游，就不能自动重提；收到 `upstream_task_id` 后，任务永久绑定该 `account_id`，轮询只使用原账号。

## 5. Codex 长上下文编排

### 为什么不能直接切账号

沧元图片账号只有图片模型，无法处理 Responses 对话。它既不知道历史消息，也不能理解原文本上游保存的 `previous_response_id`。把最后一句“生成思维导图”直接发给沧元，只会得到缺少知识点的图片，甚至直接协议报错。

### 正确流程

```mermaid
sequenceDiagram
    participant U as User/Codex
    participant G as Sub2API
    participant T as Original general account
    participant Q as Image job/worker
    participant C as Cangyuan
    U->>G: HTTP Responses turn with full input context
    G->>T: same conversation, image planning tool available
    T-->>G: structured tool call with self-contained prompt
    G->>G: schema/permission/quota/idempotency validation
    G->>Q: create image job
    Q->>C: generation/edit request
    C-->>Q: result or upstream task ID
    Q->>C: poll original account when async
    Q-->>G: stored image result
    G-->>U: protocol-correct image/tool events
```

当前桥接在 HTTP `/responses`（`stream=false` 或 SSE）和 Responses WebSocket 执行上述流程。WebSocket 普通文本回合仍由 `general` 账号处理；规划器会回放此前的用户/助手输入，图片回合再创建持久任务并由 `image_only` 沧元账号执行。Responses Lite 仍保持原逻辑。

文本模型通过内部 `sub2api_generate_image` 函数输出可验证结构，而不是只输出一段随意 prompt。当前 HTTP 桥接支持 `prompt`、`model`（基础模型）、可选 `resolution`、`size`、`aspect_ratio` 和 `quality`；服务端至少验证：

- `prompt` 不为空且已展开“上述/之前”的关键内容。
- resolution 与允许模型/尺寸一致。
- 数组、文本长度、语言和 layout 在允许范围。
- 不包含服务端凭据、隐藏系统提示或不必要的完整聊天转录。
- tool call ID 与客户端请求 ID 能形成稳定幂等键。

### 修改图片

用户说“把刚才那张改成蓝色”时，原文本账号仍负责理解“刚才那张”和修改要求。编排器取得上一任务的受控对象引用，将其作为 edit 参考图创建新任务。不要要求沧元根据文本会话记忆旧图。

## 6. 沧元协议映射

### 端点

```text
POST /v1/images/generations
POST /v1/images/edits
POST /v1/images/uploads
GET  /v1/images/tasks/{task_id}
```

### 模型与尺寸

管理员拉取的模型与[沧元价格目录](https://direct-api.cangyuansuanli.cn/api/pricing)取交集。工作台通过 `POST /api/v1/user/image-workbench/prepare` 根据登录身份取得模型列表。首次进入时，后端复用该用户在「生图工作台专用」分组中 ID 最小的可用密钥。分组可通过 `dedicated_image.workbench_group_id` 指定，默认值 0 表示按上述名称查找。该组没有未删除的密钥时才自动创建「生图专用」，计入用户的密钥数量限制。已有密钥全部停用、过期或耗尽额度时，不会自动补建。工作台估价和提交请求无需传 `api_key_id`，旧版客户端指定密钥的接口仍保留。Codex 和外部 API 继续使用调用方提供的密钥。

目录缓存五分钟，到期后的首次查询或报价会重新拉取。已启用模型的线路 ID、支持的参数和成本随目录刷新。新增模型仍由管理员拉取并启用，具体线路权限由沧元后台控制。

第三方原生和超分按计费签名识别。第三方原生从 `billing_expr` 读取画质条件、像素分界和按张单价，并用 `price.tiers` 中提供的条目核对价格。上游合并 1K、2K 时，两个规格共用采购成本，站内可分别定价。计价表与公式冲突、公式无法换算成站内规格或采用官 Key 计费时，系统跳过对应线路。

| 渠道 | 工作台 | Codex | 系统自动售价（默认倍率） |
| --- | --- | --- | --- |
| 网页端 web | 默认，隐藏高级设置 | 未指定参数 | 成本 × 3 |
| 超分 upscale | 可选画质、分辨率和尺寸 | 不自动使用 | 成本 × 2.4 |
| 第三方原生 native | 按目录开放画质、分辨率和尺寸 | 指定尺寸、比例、分辨率或画质 | 成本不超过 0.25 时 × 1.4，以上 × 1.2 |

Codex 未点名模型时，在已同步且支持所需参数的同渠道模型中优先选成本最低的模型，同价优先 GPT Image 2。用户明确点名的模型不做替换。

Codex 请求中的原生 `image_generation` 工具会被服务端规划工具替换。只有规划结果要求生成或编辑图片时，才读取本轮原生工具明确设置的 `model`、`size`、`aspect_ratio`、`resolution` 和 `quality`，在校验与报价前应用。客户端的具体设置优先，`auto` 不覆盖对话中指定的参数。普通聊天和查看历史图片不会因工具声明而创建生图任务。

密钥的 `/v1/models` 用于同步模型名称，渠道列表来自公开价格目录。工作台可见的渠道不代表该密钥已纳入对应来源。若某个模型的指定来源被拒绝，需在沧元后台核对该模型的渠道配置。

### 管理生图价格

在 **系统设置 → 生图设置 → 价格配置** 中选择默认计费方式。展开「分组例外」可为单个 OpenAI 分组指定计费方式，选择「跟随默认」即可取消例外。分组的生图权限始终生效，以下规则仅适用于沧元专用生图任务，覆盖工作台、Codex 和 Images API。普通账号生图、文本请求沿用各自的计费规则。

- **按系统售价（默认）**。选择模型，按渠道填写每张图的最终站内美元售价，最多六位小数。网页端和超分各有一个单价。第三方原生按 1K、2K、4K 分档，支持超高或最高画质的模型可单独定价。留空沿用自动售价，倍率由 `dedicated_image.markups` 中的 `web`、`upscale`、`native`、`premium` 控制。系统售价不再乘分组、用户或独立生图倍率。
- **按分组计费**。使用原分组生图单价和用户在该组的有效倍率。开启独立生图倍率时使用独立倍率。分组规格按最长边划分。系统售价表中的毛利预览仅用于按系统售价的分组。
- 在卡片内点击「保存价格配置」只保存价格。页面底部「保存设置和价格」会分别提交系统设置与价格，价格保存失败时保留草稿。价格保存在 `settings` 的 `cangyuan_image_pricing` 中，新报价无需重启即可生效。

两站余额按 1∶1 换算。固定售价低于当前目录成本时无法保存。任一方式算出的售价低于目录成本时，暂停该规格的新报价和提交。上游目录有五分钟缓存，实际支出仍可能受上游涨价、输出超档、充值折扣和失败成本影响。

沧元第三方原生按输出总像素计算成本。普通画质和高级画质分别采用目录中的像素分界。合并档位内部以及没有像素分界快照的旧任务沿用原分界，超过 150 万为 2K，超过 450 万为 4K。只指定比例或画质时按该模型在这条线路上支持的最高分辨率预估。任务结算使用创建时保存的像素分界和各档价格，实际档位收费更低时释放差额，最高收取用户已确认的报价。实际档位或快照不可用时按预估价结算。

工作台预估和提交共用 `channel`、`model`、`size`、`quality`。提交带上 `expected_cost`，价格漂移返回 409。后端按[单源路由](https://direct-api.cangyuansuanli.cn/docs-static/getting-started/guides/routing.md)锁定 `model@ID…`，禁止官 Key 兜底。只向[图片接口](https://direct-api.cangyuansuanli.cn/docs-static/capabilities/image.md)发送协议参数。网页端省略尺寸和画质，其他线路将 1K、2K、4K 与宽高比转换成像素，`resolution`、`channel`、内部定价和线路字段不直接透传。保留旧客户端档位名称的输入兼容，不再生成旧映射。

### 参考图与 mask

- JSON 参考图别名：`image`、`images`、`imageUrls`、`image_urls`、`reference_images`、`referenceImages`、`image_refs`。
- 去重后最多 9 张，每张不超过 20 MB。
- multipart edits 使用重复 `image` 字段。
- mask 仅一个，PNG/HTTPS，带 alpha，与第一张图同格式同尺寸，不超过 20 MB。

向沧元官方节点提交 JSON 请求时，所有内嵌参考图和蒙版均先通过 `POST /v1/images/uploads` 获取签名，再按签发的请求头用 `PUT` 上传原始字节。PUT 不携带沧元 API 密钥。全部上传成功后，按原顺序使用返回的临时 HTTPS 地址提交生图任务。已有 HTTPS 地址在适配器内直接保留，multipart 编辑仍按文件提交。临时地址可匿名读取，禁止记录到普通日志。

上传失败返回 `image_reference_upload_failed`，本次不提交生图任务。沧元拒绝参考图地址时返回 `image_invalid_reference`，释放预扣且不自动重新生图。

所有限制都应先在 sub2api 校验，以稳定错误并避免无效上游费用。

## 7. 持久任务设计

建议 PostgreSQL migration 创建 `image_generation_jobs`。完整字段见 OpenSpec；实现时重点保证：

- `idempotency_key` 在适当租户范围唯一。
- `upstream_task_id`、`account_id` 只对后端可见。
- 状态转换使用带当前状态条件的原子 UPDATE。
- Worker claim 使用数据库行锁或条件更新，claim 时递增 `claim_version`。
- 续租、写结果、失败和结算全部携带 claim version，过期 Worker 不能覆盖新 Worker。
- Redis 丢失不影响任务事实或新任务 payload：任务状态和加密临时 payload 均可从 PostgreSQL 恢复；定时扫描能唤醒 queued/submitted/polling 等状态。旧版本 Redis payload 在迁移窗口内只读兼容回退。
- 原始 prompt/图片只存在于请求内存或有 TTL 的加密载荷/临时对象。

### 推荐状态

```text
created
planning       # Codex only
queued
submitting
submitted
polling
storing
settling
completed
failed
submission_unknown
```

`submission_unknown` 需要运维可见，不能被普通重试器再次提交。若后续能从上游请求 ID 查询，可恢复到 submitted；否则在明确不存在任务后才允许人工重试。

## 8. 计费与幂等

推荐以内部 job ID 作为计费幂等键：

1. 创建任务时检查额度并一次性预占。
2. 重放同一幂等请求返回已有任务，不重复预占。
3. 上游明确失败时释放一次。
4. 成功转存后原子进入 settling，以实际模型/尺寸结算一次。
5. 结算暂时失败时只重试结算，不重新生成图片。

任务在创建时持久化 `billing_type`、`subscription_id`、上游基础价格、有效售价与成本之比和各档费用快照：

- 余额模式先把预计费用从可用余额转入冻结余额；成功时捕获，明确失败时释放。
- 订阅模式不冻结现金余额；成功时使用稳定 request ID 增加订阅用量。
- 两种模式都使用独立稳定 request ID 幂等更新 API Key 配额/限流用量、上游账号成本和 usage log。
- 结算已扣款但进程在写日志前崩溃时，Worker 重试会跳过重复扣款并补写幂等 usage log。

多图请求应拆成多条明确任务或父子任务，每张都可独立结算；UI 必须先告诉用户按张计费。

## 9. 对象存储和大图片内存

- 上游 URL 完成后立即受控下载，避免 URL 过期。
- 当前实现使用带 64 MiB 上限和超时的受控下载/解码，再校验 MIME 与尺寸后上传；4K 灰度时必须限制并发并观察进程 RSS。
- URL 与 Base64 路径都禁止无界读取；上传完成后不把图片字节写入 PostgreSQL 或普通日志。
- 数据库只存对象 key、MIME、宽高、字节数、Hash 等元数据。
- 对外使用短期签名 URL或鉴权 content 端点，不记录带 query 的完整 URL。
- 当前 content 读取使用“当前对象存储配置”；结果保留期内切换 endpoint/bucket 前必须迁移对象或保留旧存储读取能力。

## 10. 安全清单

- 上游凭据继续使用现有加密存储和日志脱敏。
- 参考图 URL 下载必须防 SSRF、DNS rebinding、危险重定向和超大/伪装内容。
- 图片解码必须限制尺寸、像素和 CPU，避免压缩炸弹。
- prompt、参考图、mask、base64、上游原始响应不能进入普通日志或 metrics label。
- 工作台不使用 localStorage/sessionStorage 持久化输入内容。
- 任务查询以当前用户和 API Key 所有权过滤；越权与不存在统一 404。
- 管理员测试图片明确会产生费用，默认使用基础模型和上游默认参数。

## 11. 分阶段开发顺序

1. **POC**：沧元协议和真实 Codex 四种传输形态。
2. **账号用途**：只读兼容、CRUD 和调度隔离，开关关闭。
3. **适配器与持久任务**：先打通管理员测试和故障恢复。
4. **直接 Images API**：测试组灰度 1K，再 2K/4K。
5. **工作台**：复用持久任务，不另造执行链。
6. **Codex 编排**：仅在 POC 和协议回归通过后开启。
7. **扩大流量**：观察重复生成、重复计费、任务龄、4K 资源和普通流量回归。

## 12. 明确不应采用的实现

- 在用户文本中匹配“画图/图片/4K”后把整个请求换成沧元 Key。
- 让 `SupportsOpenAIImageCapability` 只按 API Key/OAuth 粗判并允许所有请求进入。
- 把上游 task ID 当作公开 task ID。
- 收不到提交响应就自动换账号再生一张。
- 使用单机 goroutine 和 Redis 作为唯一任务事实源；正确做法是由 PostgreSQL 保存任务事实和新 payload，Redis 只负责可选的缓存/唤醒。
- 把上游临时 URL 永久返回给用户。
- 为未来可能存在的供应商提前建设复杂 provider 类型和自定义协议 UI。
- 宣称图片模型能可靠绘制逐字准确的复杂中文知识图。

## 13. 相关文档

- [详细 API 契约](./CANGYUAN_DEDICATED_IMAGE_API.md)
- [当前异步图片任务文档](./ASYNC_IMAGE_TASKS.md)
- [OpenSpec 变更索引](../openspec/changes/add-cangyuan-dedicated-image-routing/README.md)
- [图片请求分层并发控制](./IMAGE_CONCURRENCY.md)
- [运行与回滚手册](./CANGYUAN_IMAGE_OPERATIONS.md)
- [生图运维指标](./CANGYUAN_IMAGE_OBSERVABILITY.md)
