# Renter Kiro Proxy

![Build and Push Docker Image](https://github.com/zu-ke/renter-kiro-proxy/actions/workflows/docker.yml/badge.svg)

多 Kiro 账号聚合代理，兼容 Anthropic / OpenAI / Gemini 协议，Go 后端 + React 管理面板，Docker Compose 部署（内置 PostgreSQL 持久化）。

## 快速开始

### 方式一：使用预构建镜像（推荐）

```bash
cp .env.example .env        # 填入 PROXY_API_KEY 和 POSTGRES_PASSWORD
docker compose pull
docker compose up -d
```

首次启动会同时拉起 PostgreSQL，自动建表，并把已有 `data/*.json` 导入数据库。

镜像：`zukedog/renter-kiro-proxy:latest`（linux/amd64）。每次推送到 `main` 由 GitHub Actions 自动构建发布，也提供 `sha-<commit>` 与版本标签。

### 方式二：从源码构建

```bash
cp .env.example .env        # 填入 PROXY_API_KEY
docker compose up -d --build
```

访问 `http://<你的IP>:8181`，用 `PROXY_API_KEY` 登录管理面板。

客户端接入：

```bash
export ANTHROPIC_BASE_URL=http://<你的IP>:8181
export ANTHROPIC_AUTH_TOKEN=<PROXY_API_KEY>
```

## 能力

| 能力 | 状态 |
|------|------|
| 文本对话（流式 / 非流式） | ✅ |
| system prompt | ✅ |
| 多轮历史 | ✅ |
| 工具调用（tools / tool_use / tool_result） | ✅ 含流式与结果回传 |
| 思考内容（thinking） | ✅ `thinking.type` / `output_config.effort`，流式 `thinking_delta` + `signature_delta` |
| OpenAI `reasoning_content` / Gemini `thought` | ✅ 思考内容按各自协议输出 |
| OpenAI `/v1/chat/completions` 兼容 | ✅ 流式/非流式/工具调用 |
| Gemini `generateContent` 兼容 | ✅ 流式/非流式/工具调用 |
| 模型目录实时拉取（ListAvailableModels） | ✅ 23+ 模型 |
| 模型列表格式 | ✅ OpenAI/Anthropic 超集 + Gemini `/v1beta/models` |
| 下游模型白名单 | ✅ 面板开关控制 |
| 使用日志 | ✅ 每次调用的账号、token、耗时、请求/响应体、重试明细，支持搜索筛选 |
| `/v1/messages/count_tokens` | ✅ 粗略估算 |
| Anthropic 官方错误信封 | ✅ `{"type":"error","error":{...}}` |
| 图片输入 | ✅ Anthropic 协议支持 base64 PNG/JPEG/GIF/WebP（最多 10 张）；OpenAI/Gemini 暂不支持 |
| token 用量统计 | 返回 0（未做统计） |

## API

| 端点 | 说明 |
|------|------|
| `POST /v1/messages` | Anthropic Messages（流式/非流式/工具调用） |
| `POST /v1/messages/count_tokens` | 输入 token 估算 |
| `GET /v1/models` | 模型列表（OpenAI + Anthropic 字段超集，白名单过滤后） |
| `POST /v1/chat/completions` | OpenAI Chat Completions 兼容（流式/非流式/工具调用） |
| `GET /v1beta/models` | Gemini 模型列表 |
| `POST /v1beta/models/{model}:generateContent` | Gemini 生成 |
| `POST /v1beta/models/{model}:streamGenerateContent?alt=sse` | Gemini 流式生成 |
| `POST /v1beta/models/{model}:countTokens` | Gemini token 估算 |
| `GET /api/keys` | 下游 API 密钥列表 |
| `POST /api/keys` | 创建下游密钥 `{"name":"…","key":"可选自定义值"}` |
| `DELETE /api/keys/:id` | 删除下游密钥（立即失效） |
| `GET /api/logs` | 使用日志查询（`q` / `model` / `account` / `protocol` / `stream` / `status` / `codes` / `errors` / `limit` / `offset`） |
| `GET /api/logs/stats` | 近 60 秒 RPM/TPM、成功率、缓存命中率 |
| `GET /api/logs/:id` | 单条日志详情（完整请求/响应体） |
| `DELETE /api/logs` | 清空日志 |
| `GET /api/stats` | 全局统计（含 totalRetries） |
| `GET /api/accounts` | 账号列表（脱敏，含额度/失败/重试） |
| `POST /api/accounts` | 导入账号（对象或数组） |
| `DELETE /api/accounts/:id` | 删除账号 |
| `POST /api/accounts/:id/test` | 测试账号 |
| `GET /api/accounts/:id/refresh` | 刷新令牌 |
| `POST /api/accounts/:id/enable` / `disable` | 手动启停 |
| `GET /api/models` | 模型目录 + 白名单状态（含 rate_multiplier/rate_unit/input_types） |
| `PUT /api/models` | 保存白名单 `{"enabled":[...]}` 或 `{"allow_all":true}` |
| `POST /api/models/refresh` | 强制重新拉取目录 |
| `GET /api/settings` | 调度设置（重试次数/冷却分钟/自动禁用阈值） |
| `PUT /api/settings` | 保存调度设置 |
| `GET /api/events` | 最近运行事件（诊断用，最多 300 条） |
| `POST /api/accounts/:id/quota` | 实时刷新账号额度（GetUsageLimits） |
| `POST /api/accounts/:id/diagnose` | 分步诊断：令牌/代理/目录/额度/对话请求 |
| `PUT /api/accounts/:id/proxy` | 设置账号代理 `{"proxy_url":"http://…\|socks5://…\|"}` |
| `GET /health` | 健康检查（免鉴权） |

## 协议兼容与客户端接入

三种协议共用同一个 `PROXY_API_KEY` 和账号池，模型 ID 统一使用 `claude-sonnet-4-6` 这类写法。

OpenAI SDK：

```python
from openai import OpenAI

client = OpenAI(base_url="http://<你的IP>:8181/v1", api_key="<PROXY_API_KEY>")
resp = client.chat.completions.create(
    model="claude-sonnet-4-6",
    messages=[{"role": "user", "content": "hello"}],
)
```

Gemini 风格（`x-goog-api-key` 或 Bearer 均可）：

```bash
curl http://<你的IP>:8181/v1beta/models/claude-sonnet-4-6:generateContent \
  -H "x-goog-api-key: <PROXY_API_KEY>" -H "Content-Type: application/json" \
  -d '{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}'
```

流式用 `:streamGenerateContent?alt=sse`。模型列表：`GET /v1beta/models`。

说明：上游 Kiro 只有 Claude 系列模型，OpenAI/Gemini 支持是协议适配层；Anthropic `/v1/messages` 支持 base64 图片输入（PNG/JPEG/GIF/WebP，单请求最多 10 张，字段映射为 `userInputMessage.images[]`），OpenAI/Gemini 的图片输入暂不支持，会返回明确的 400；embeddings、音频/视频生成暂不支持。

## 思考内容（Thinking）

- 请求支持 `thinking: {"type":"adaptive"|"enabled"|"disabled"}` 与 `output_config.effort`（low / medium / high / xhigh / max）
- effort 按模型档位校验：Opus 5.5、Sonnet 5.5、Opus 5、Opus 4.8/4.7 支持 xhigh；Sonnet 4.6 等 4 档模型会把 xhigh 降为 max；未知模型不发送该字段，避免上游 400
- 响应按 Anthropic 规范返回 `thinking` 内容块（含 `signature`），流式为 `thinking_delta` + `signature_delta`；上游的 `redacted_thinking` 也会透传
- OpenAI 兼容层输出 `reasoning_content`；Gemini 兼容层输出 `thought: true` 的 part
- 工具调用场景是否产生思考由上游模型决定，代理按实际事件透传，不伪造思考内容

## 结构化输出（JSON Schema）

网关层支持三种协议的结构化输出，不依赖 Kiro 上游原生能力：

| 协议 | 请求字段 |
|------|----------|
| Anthropic | `output_format`（也兼容 `output_config.format`） |
| OpenAI | `response_format: {"type":"json_schema",...}` 或 `{"type":"json_object"}` |
| Gemini | `generationConfig.responseMimeType` + `responseSchema` |

工作方式：

1. 请求侧把原始 JSON Schema 作为稳定指令追加到 system 末尾，不合成工具、不强制 `tool_choice`，避免和 thinking、业务 tools 冲突
2. 响应侧收集完整上游输出，去掉 Markdown 代码块和前后说明，提取第一个完整 JSON 值
3. 用**原始 schema** 本地校验（不是 Kiro 清洗后的 schema，长度、正则、数值范围等约束都会保留）
4. 非流式校验通过后按原协议写回；流式先缓冲，校验通过后再补发标准 SSE
5. thinking 块和签名保留；如果模型选择 tool_call，工具调用原样透传，只有文本分支做 schema 校验

错误语义：

- schema 本身非法：请求阶段返回 400，不会发往上游
- 模型输出无法解析或不符合 schema：返回 422（流式因为尚未发送响应头，同样返回 422）
- 使用日志会标记 `structured`、`structured_valid`、`structured_error`

取舍：严格模式要等完整输出才能校验，因此流式请求的首字会被推迟到生成结束。这是“保证 schema 正确”和“首字实时”之间无法同时满足的部分。

示例（OpenAI）：

```bash
curl http://<IP>:8181/v1/chat/completions   -H "x-api-key: <面板创建的密钥>"   -H "Content-Type: application/json"   -d '{
    "model": "claude-sonnet-4-6",
    "messages": [{"role": "user", "content": "介绍一下巴黎"}],
    "response_format": {
      "type": "json_schema",
      "json_schema": {
        "name": "place",
        "schema": {
          "type": "object",
          "properties": {"city": {"type": "string"}, "population": {"type": "integer"}},
          "required": ["city", "population"],
          "additionalProperties": false
        }
      }
    }
  }'
```

## 使用日志与缓存

**使用日志**（面板「使用日志」页）：

- 记录每次 `/v1/messages`、`/v1/chat/completions`、`/v1beta/models/*:generateContent` 调用
- 字段：时间、协议、模型、账号 ID/邮箱、流式与否、HTTP 状态、输入/输出 token、首字耗时、正文耗时、总耗时、输出速度、credits、请求体、响应体、错误、每次账号尝试（状态码、是否重试、耗时、错误）
- 重试分类：`retry_codes` 为触发重试的状态码，`no_retry_codes` 为不重试的状态码（400/404/422）
- 搜索：`q` 同时匹配模型、账号、错误和请求/响应体；`errors` 支持逗号分隔的多个关键字模糊匹配
- 日志持久化：配置 PostgreSQL 时写入 `kiro_usage_logs` 表（批量异步，重启/换容器不丢）；未配置时追加写入 `LOG_FILE`（JSONL，超过 `LOG_MAX_MB` 轮转一份 `.1`）
- 内存中保留最近 `LOG_LIMIT` 条用于面板查询（默认 2000），请求/响应体默认各截断到 16 KB（`LOG_BODY_LIMIT`）

**Token 统计说明**：Kiro 上游通常只返回 `stopReason` 和 credits，不返回 tokenUsage。此时输入/输出 token 为本地估算（ASCII 约 4 字符/token，非 ASCII 约 1 字符/token），响应中 `tokens_estimated` 会标记为 `true`；如果上游返回真实 token，则优先使用真实值。

**缓存读写统计**：Kiro 不返回 cache token 字段，网关按请求前缀复用情况自行估算，并在三种协议的 response usage 中输出，New API 可直接显示「缓存读取 / 缓存写入」：

| 协议 | 缓存读取 | 缓存写入 | 未缓存输入 |
|------|----------|----------|------------|
| Anthropic `/v1/messages` | `usage.cache_read_input_tokens` | `usage.cache_creation_input_tokens` | `usage.input_tokens` |
| OpenAI `/v1/chat/completions` | `usage.prompt_tokens_details.cached_tokens` | `usage.prompt_tokens_details.cache_write_tokens` | `prompt_tokens - cached_tokens - cache_write_tokens` |
| Gemini `:generateContent` | `usageMetadata.cachedContentTokenCount` | —（Gemini 无对应字段） | `promptTokenCount` 中扣除缓存读取 |

- 估算规则：按 system、tools、历史消息的规范化内容块建立前缀；同一账号 + 模型 + 会话在 5 分钟 TTL 内命中相同前缀记为缓存读取，新增且达到 1024 token 的前缀记为缓存写入，最后一条用户消息不计入缓存
- 缓存键按内容块而不是原始 JSON 计算，因此同一段文本经 Anthropic / OpenAI / Gemini 协议转换后仍能正确命中
- 上游若未来开始返回 `cacheReadInputTokens` / `cacheWriteInputTokens`，会优先采用上游值（`cache_reported=true`），不会覆盖；否则使用网关估算（`cache_estimated=true`）
- 日志字段：`cache_read_tokens`、`cache_write_tokens`、`cache_reported`、`cache_estimated`；`/api/logs/stats` 的缓存命中率使用这些值
- 估算值是 token 级近似值，不改变 Kiro 实际计费；Kiro 的 credits 仍以 `meteringEvent` 为准

**缓存断点**：

- Anthropic 工具的 `cache_control` 会转换为 Kiro `cachePoint`；未显式标注时在工具列表末尾补一个缓存点
- system 结束位置、最后一条历史消息也会插入 `cachePoint`，总计最多 4 个断点
- 上游若返回 cache token 会写入日志和 `/api/logs/stats`；未返回时由网关估算并照常显示，不再显示为 `—`

## 密钥体系

| 密钥 | 用途 | 存储位置 |
|------|------|----------|
| `PROXY_API_KEY` | 登录管理面板、访问 `/api/*` 管理接口 | `.env` |
| 面板创建的 API 密钥 | 客户端调用 `/v1/*`（Anthropic / OpenAI / Gemini） | PostgreSQL `kiro_kv` 或 `data/apikeys.json` |

- 在面板「API 密钥」页新建或删除下游密钥；创建时可选填自定义值，便于迁移已有密钥
- 下游密钥只能访问 `/v1/*`，访问 `/api/*` 会返回 401，无法操作账号池
- 删除密钥后立即失效；`PROXY_API_KEY` 也可直接调用 `/v1/*`（兼容旧用法）
- 密钥以明文保存在服务端（PostgreSQL `kiro_kv` 表，或文件后端 `data/apikeys.json`），请与账号数据一并妥善备份

## 多账号调度

- 加权随机选择（按成功率动态调整权重）
- 单账号并发上限 20；全局重试次数可在面板调整（默认 3 次尝试）
- 失败分类：400/404/422 视为请求本身错误，不记账号失败、不换号重试
- 连续失败 3 次 → 冷却（默认 5 分钟，可配）；连续失败达到阈值（默认 6 次）→ 自动禁用（可设为 0 关闭），需手动启用
- 每账号可单独配置 HTTP/HTTPS/SOCKS5 代理
- 令牌过期前 5 分钟自动刷新（AWS SSO OIDC `oidc.{region}.amazonaws.com`）
- 账号、模型白名单、调度设置、API 密钥、运行事件、累计统计均持久化；重启后恢复账号状态（手动禁用、冷却截止时间、成功/失败/重试计数、最近错误）
- 配置 `DATABASE_URL` 时写入 PostgreSQL；否则写入 `data/*.json`（原子写入：临时文件 + fsync + rename）

## 额度与诊断

- Kiro 提供账号级额度（Credit），通过 `GetUsageLimits` 实时刷新；模型目录提供每个模型的消耗倍率（`rateMultiplier`，如 Opus 5.5 为 2×）与上下文/输出上限
- 面板「账号管理」展示额度进度条与重置日期；「诊断」页展示运行事件（请求失败、重试、冷却、禁用、额度刷新、代理变更、设置修改）
- 单账号诊断依次检查：令牌刷新 → 网络/代理连通 → 模型目录 → 额度查询 → 对话请求

## 防封号措施

- 每账号独立 HTTP 客户端，模拟 kiro-cli 2.10.0 的 User-Agent 与 SDK 请求头
- 请求仅带 0–15ms 微小抖动；连接池按账号复用（HTTP/2、每主机 64 个空闲连接），避免每次请求重建 TLS
- 上游协议对齐 kiro-cli：`runtime.{region}.kiro.dev`、`x-amz-json-1.0`、`X-Amz-Target: AmazonCodeWhispererStreamingService.GenerateAssistantResponse`
- 工具 Schema 按 Kiro 要求清洗（移除 additionalProperties、$ref、format 等不支持关键字）

## 持久化存储

系统支持两种后端，由 `DATABASE_URL` 自动选择：

| 后端 | 启用条件 | 存储内容 | 特点 |
|------|----------|----------|------|
| PostgreSQL（推荐） | 设置 `DATABASE_URL` | 账号/设置/密钥/模型白名单/事件/统计 → `kiro_kv`；使用日志 → `kiro_usage_logs` | 并发写入、事务安全、日志批量异步插入、按时间索引查询、可跨容器/跨主机复用 |
| 文件 | 未设置 `DATABASE_URL` | `data/accounts.json`、`settings.json`、`apikeys.json`、`models.json`、`events.json`、`stats.json`、`usage.jsonl` | 零依赖，适合单机小流量；全量 JSON 重写，写放大明显 |

- 启动时自动建表（`CREATE TABLE IF NOT EXISTS`），无需手动执行 SQL
- 首次从文件后端切换到 PostgreSQL 时，会自动把已有 JSON 文件导入数据库（已存在的 key 不覆盖）
- 账号运行状态每 5 秒脏检查刷盘，进程退出时强制 flush；使用日志批量插入（500 条/批或 400ms）
- 使用日志默认保留 `USAGE_RETENTION_DAYS=7` 天；请求/响应体默认只保留 `USAGE_BODY_RETENTION_HOURS=24` 小时，之后清空正文但保留调用元数据，避免高 RPM 下磁盘无限增长
- 备份：PostgreSQL 用 `pg_dump`；文件后端备份整个 `data/` 目录

`docker-compose.yml` 已内置 `postgres:17-alpine` 服务（数据在 `./pgdata`，不对外暴露端口）。生产环境请修改 `.env` 中的 `POSTGRES_PASSWORD`：

```bash
POSTGRES_PASSWORD=换成强密码
```

如果使用外部 PostgreSQL，删除 compose 里的 `postgres` 服务，并把 `DATABASE_URL` 指向外部实例即可。密码中若含 `@ : / ? #` 等字符，需要做 URL 编码。

## 环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `PROXY_API_KEY` | — | **必填**，管理面板/管理接口密钥；也可直接调用 `/v1/*` |
| `PORT` | `8080` | 监听端口 |
| `ACCOUNTS_FILE` | `/app/data/accounts.json` | 账号持久化文件 |
| `MODELS_FILE` | `/app/data/models.json` | 模型白名单文件 |
| `APIKEYS_FILE` | `/app/data/apikeys.json` | 下游 API 密钥文件 |
| `DATABASE_URL` | — | PostgreSQL DSN；设置后所有数据写入 PG，留空使用文件 |
| `DB_MAX_CONNS` | `20` | PostgreSQL 连接池上限 |
| `USAGE_RETENTION_DAYS` | `7` | PG 中使用日志保留天数 |
| `USAGE_BODY_RETENTION_HOURS` | `24` | 请求/响应体保留小时数（之后只留元数据） |
| `LOG_FILE` | `/app/data/usage.jsonl` | 文件后端的 JSONL 日志路径 |
| `LOG_MAX_MB` | `256` | JSONL 日志轮转阈值（MB） |
| `EVENTS_FILE` | `/app/data/events.json` | 文件后端的事件文件 |
| `STATS_FILE` | `/app/data/stats.json` | 文件后端的累计统计文件 |
| `LOG_LIMIT` | `2000` | 内存中保留的日志条数（用于面板查询） |
| `LOG_BODY_LIMIT` | `16384` | 每条日志保存的请求/响应体上限（字节） |
| `LOG_LEVEL` | `info` | debug/info/warn/error |
| `STATIC_DIR` | `/app/static` | 前端静态文件目录 |

## 目录结构

```
renter-kiro-proxy/
├── backend/
│   ├── main.go
│   ├── config/        # 配置
│   ├── pool/          # 账号池：加权调度、健康度、额度、持久化
│   ├── kiro/          # Kiro 协议：客户端、认证、转换、事件流、模型目录
│   ├── api/           # 路由、代理、管理接口、模型白名单
│   ├── middleware/    # API Key 认证
│   ├── storage/       # 文件/PostgreSQL 持久化、原子写入、日志批量写入
│   └── Dockerfile
├── frontend/          # React 管理面板（Apple HIG 风格）
├── data/              # 持久化数据（volume）
├── docker-compose.yml
└── .env.example
```

## 构建与发布

- 工作流：`.github/workflows/docker.yml`，推送到 `main` 或打 `v*` 标签时自动构建并推送镜像
- 镜像：`zukedog/renter-kiro-proxy`，标签 `latest`（main）、`sha-<commit>`、`vX.Y.Z`
- 仓库 Secrets：`DOCKERHUB_USERNAME`、`DOCKERHUB_TOKEN`（仅在 Actions 中使用）
- 当前构建平台：`linux/amd64`；如需 ARM 服务器，在 workflow 的 `platforms` 中追加 `linux/arm64`
