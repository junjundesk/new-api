# 代码地图 CODE_MAP.md — new-api

> 核对日期：2026-11-29。已提交基线为 `1d8a2450c`；在此基础上的未提交功能单列在 §6。本文用来从接口或功能找到实现，路由、配置和计费行为以源码及其测试为准。
>
> 基线规模：根 Go 模块 **915** 个 `.go` 文件，独立 `relaykit/` 模块 **98** 个 `.go` 文件，`web/src/` 下 **1,356** 个 `.ts` / `.tsx` 文件。口径为 `git ls-tree -r --name-only 1d8a2450c`，含测试和已跟踪的生成源码，不含工作树新增文件。这是文件计数，不是运行时热点统计。

## 1. 进程与路由入口

new-api 把多个上游 AI 提供方接到同一网关，控制台管理用户、渠道、用量和账单。两类流量共用 Go 进程，但入口和凭据不同：

```text
浏览器   → React 控制台 → /api 面板路由 → controller → service / model
模型应用 → /v1、/v1beta 推理路由 → Key 鉴权与分发 → controller.Relay → relay 处理器 → 渠道适配器 → 上游
```

[main.go](main.go) 的 `InitResources` 初始化主库、选项、日志库和缓存；`main` 装配后台任务与 Gin，再调用 [router.SetRouter](router/main.go) 注册路由。

| 要找的请求 | 路由注册 | 去向 |
|---|---|---|
| `/api/status`、`/api/user/*`、`/api/token/*`、`/api/option/*` 等 | [router/api-router.go](router/api-router.go) | 状态、面板账号、令牌、设置等 API；`/api/assistant` 也在此注册，聊天 SSE 单独挂载，不经过普通 `/api` 的 gzip 组。 |
| `/api/channel/*`、`/api/authz/catalog` | [router/channel-router.go](router/channel-router.go)、[router/authz-router.go](router/authz-router.go) | 由 `SetApiRouter` 挂载。渠道管理区分读取、操作、敏感写入和 root 专属操作。 |
| `/v1/chat/completions`、`/v1/responses`、`/v1/messages`、`/v1beta/models/*path`、`/v1/realtime` | [router/relay-router.go](router/relay-router.go) | 模型推理进入 `controller.Relay`；模型列表/详情进入 [controller/model.go](controller/model.go)，不走推理计费。Playground 的 `/pg/chat/completions` 使用面板用户鉴权。 |
| `/v1/videos`、`/kling/v1/*`、`/suno/*`、`/mj/*` | [router/video-router.go](router/video-router.go)、[router/relay-router.go](router/relay-router.go) | 视频、音乐等异步任务提交/查询；Midjourney 有独立处理链。 |
| `/dashboard/billing/*`、`/v1/dashboard/billing/*` | [router/dashboard.go](router/dashboard.go) | 兼容客户端的额度/用量 API，不是 React 看板页面。 |
| 控制台页面和静态资源 | [router/web-router.go](router/web-router.go) | 服务 Go 内嵌的 `web/dist`。页面路由回退到 `index.html`，未匹配的 `/v1`、`/api`、`/assets` 前缀路径除外。非主节点可通过 `FRONTEND_BASE_URL` 转到外部前端。 |

接口清单另见 [docs/openapi/](docs/openapi/)；判断某条路由是否实际挂载、用了哪组中间件，读上表的注册文件。

## 2. 后端模块边界

| 模块 | 负责什么 |
|---|---|
| [middleware/](middleware/) | 身份与权限、限流、请求体管理、渠道分发。面板 [auth.go](middleware/auth.go) 区分登录会话和个人访问令牌（PAT）；模型中转用 API Key，不要把两条鉴权链混用。 |
| [controller/](controller/) | HTTP 输入与响应、面板操作，以及中转的校验、预扣和重试编排。 |
| [service/](service/) | 渠道选择、用量估算、计费会话、任务轮询等业务逻辑；[authz/](service/authz/) 管理细粒度权限，[assistant/](service/assistant/) 编排内置助手。OAuth 提供方在 [oauth/](oauth/)，Passkey 服务在 [service/passkey/](service/passkey/)。 |
| [model/](model/) | GORM 模型、事务、查询和缓存。连接与迁移入口是 [model/main.go](model/main.go)：主库支持 SQLite、MySQL、PostgreSQL；未单配日志库时 `LOG_DB` 复用 `DB`，可用 `LOG_SQL_DSN` 或 `LOG_SQLITE_PATH` 分离，ClickHouse 仅用于日志库。 |
| [relay/](relay/) | 按请求格式执行中转。[relay/common/](relay/common/) 持有 `RelayInfo` 等请求状态，[relay/helper/](relay/helper/) 做请求校验、定价、模型映射和流处理，[relay/channel/](relay/channel/) 与上游通信。 |
| [relaykit/](relaykit/README.md) | 独立 Go 模块：`dto` / `types` 建模，`relayconvert` 转换 OpenAI Chat、Responses、Claude、Gemini 的请求、响应与流事件，`reasonmap` 映射结束原因。不做鉴权、渠道选择、网络发送或扣费。根 [go.mod](go.mod) 引用本地模块，依赖不能反向。 |
| [dto/](dto/)、[types/](types/)、[constant/](constant/) | 根模块的任务 DTO、`PriceData` 等宿主类型、渠道/API 类型与上下文键。找通用模型协议 DTO 应去 [relaykit/dto/](relaykit/dto/)，而不是根 `dto/`。 |
| [setting/](setting/)、[model/option.go](model/option.go) | 运行期配置和持久化选项；按模型、倍率、表达式计费、运营、助手等领域组织。 |
| [common/](common/)、[logger/](logger/)、[i18n/](i18n/) | JSON、配额换算、Redis、请求体等共享设施；请求日志与后端翻译。后端语言资源在 [i18n/locales/](i18n/locales/)（`en.yaml`、`zh-CN.yaml`）。 |
| [pkg/](pkg/) | `billingexpr` 为表达式计费引擎，`cachex` 封装缓存，`ionet` 为 io.net 部署客户端，`perf_metrics` 聚合中转性能指标。 |

## 3. 跟一笔中转请求

以普通 API Key 的 `POST /v1/chat/completions` 为例。该路由在基线使用 `TokenAuth`；工作树为支持渠道外接改用 `ModelRelayAuth`（见 §6）。

1. **鉴权、限流、选首个渠道**：路由中间件校验 Key 后，[middleware.Distribute](middleware/distributor.go) 读取模型，应用 [Key 级映射](middleware/token_model_mapping.go)，按分组、分组链或亲和规则选择渠道并写入上下文。选择逻辑在 [service/channel_select.go](service/channel_select.go)。**分发不负责预扣费。**
2. **校验、估价、预扣**：[controller.Relay](controller/relay.go) 调用 [GetAndValidateRequest](relay/helper/valid_request.go)，构建 `RelayInfo`，估算 token，通过 [ModelPriceHelper](relay/helper/price.go) 得到预扣额。需预扣的请求调用 [PreConsumeBilling](service/billing.go)，会话记录在 `RelayInfo.Billing`；免费请求可跳过预扣。
3. **发送与重试**：`runRelayAttempt` 在发送前按实际选中的渠道/分组调整预留，再进入格式处理器。Chat 的 [TextHelper](relay/compatible_handler.go) 调用适配器转换或透传请求、发送上游并读取响应。失败时区分同渠道的模型候选、备用 API 地址、渠道重试和 [Key 级跨模型兜底](controller/relay_fallback.go)；已经产生输出的请求不应重发。流式首字与非流式耗时的分段采样见 [relay/common/stream_timing.go](relay/common/stream_timing.go)。
4. **结算与日志**：文本路径的 [PostTextConsumeQuota](service/text_quota.go) 按实际 usage 算费，调用 `SettleBilling` 结算差额，再通过 [model/log.go](model/log.go) 写消费日志。最终失败时控制器退回已预扣额度；面向客户端的状态码/消息改写在 [service/error.go](service/error.go)，规则在 [setting/operation_setting/error_mapping.go](setting/operation_setting/error_mapping.go)。

**视频 / Suno 等异步任务不是这条同步链。** `controller.RelayTask` → [relay.RelayTaskSubmit](relay/relay_task.go) → 任务适配器估价、提交；提交成功后结算并保存 [model.Task](model/task.go) 及计费上下文。[系统任务注册](controller/system_task_handlers.go) 将轮询交给 [service/task_polling.go](service/task_polling.go)，终态补扣或退款见 [service/task_billing.go](service/task_billing.go)。`main.go` 注入轮询适配器工厂，避免 `service` 反向依赖 `relay` 主包。Midjourney 请求另看 [relay/mjproxy_handler.go](relay/mjproxy_handler.go)。

## 4. 从渠道类型找到适配器

| 查什么 | 从这里追 |
|---|---|
| 同步请求最终发给谁 | [constant/channel.go](constant/channel.go) 的渠道类型 → [ChannelType2APIType](common/api_type.go) → [GetAdaptor](relay/relay_adaptor.go) → [channel.Adaptor](relay/channel/adapter.go) 实现。目录名和实例不是一一对应：OpenRouter、Xinference 实际复用 `openai`。 |
| 修改特定上游 | 在 [relay/channel/](relay/channel/) 找实现，如 `openai`、`claude`、`gemini`、`aws`（Bedrock）、`vertex`、`codex`、`advancedcustom`、`sub2api`、`newapi`。新增渠道时同时核对 [relay_info.go](relay/common/relay_info.go) 的 `streamSupportedChannels` 是否应支持 `StreamOptions`。 |
| 异步平台 | 同一工厂文件的 `GetTaskAdaptor` 按任务平台/渠道类型返回 `channel.TaskAdaptor`。[relay/channel/task/](relay/channel/task/) 下有 ali、doubao、gemini、hailuo、jimeng、kling、sora、suno、vertex、vidu；`taskcommon` 是共享代码，不是上游平台。 |

## 5. 控制台与跨层功能索引

[web/src/main.tsx](web/src/main.tsx) 装配 React 19、TanStack Router 和 Query。**从页面 URL 找实现**：先看 [web/src/routes/](web/src/routes/) 的文件路由（登录后布局在 `_authenticated/`），再跟到 [web/src/features/](web/src/features/) 的页面、`api.ts` 和组件。[routeTree.gen.ts](web/src/routeTree.gen.ts) 是生成物，不是路由编辑入口。

| 要改的功能 | 后端定位 | 控制台 / 说明 |
|---|---|---|
| 登录、设备会话、用户管理 | [controller/user.go](controller/user.go)、[service/auth_session.go](service/auth_session.go)、[model/user_session.go](model/user_session.go) | [auth](web/src/features/auth/)、[profile](web/src/features/profile/)、[users](web/src/features/users/)；JWT、Refresh Cookie 和撤销语义见 [鉴权文档](docs/authentication.md)。 |
| 渠道配置、导入导出、多地址选路 | [controller/channel_config.go](controller/channel_config.go) 处理配置导入导出；[service/base_url_router.go](service/base_url_router.go) 选址，[base_url_probe.go](service/base_url_probe.go) 探测。 | [channels](web/src/features/channels/)；完整渠道 JSON 导出含上游凭据，权限以渠道路由为准。 |
| API Key、分组链与模型兜底 | [controller/token.go](controller/token.go) 管理 Key；[controller/user_channel_chain.go](controller/user_channel_chain.go)、[service/channel_chain_select.go](service/channel_chain_select.go)、[relay/helper/fallback.go](relay/helper/fallback.go) 处理路由规则。 | [keys](web/src/features/keys/)；[按模型分组链](docs/model-group-chains.md) 只在允许的组之间重试同一模型，不等于跨模型兜底。 |
| 模型目录、价格和阶梯计费 | [controller/model_meta.go](controller/model_meta.go)、[controller/pricing.go](controller/pricing.go)；表达式由 [billing_setting](setting/billing_setting/) 保存，[service/tiered_settle.go](service/tiered_settle.go) 用快照结算。 | [models](web/src/features/models/) 管理目录，[pricing](web/src/features/pricing/) 展示价格，[阶梯价编辑器](web/src/features/system-settings/models/tiered-pricing-editor.tsx) 在系统设置中。改表达式前读 [expr.md](pkg/billingexpr/expr.md)。 |
| 钱包、订阅、卡密与赠金 | [service/billing_session.go](service/billing_session.go) 处理资金来源与预留；[controller/redemption.go](controller/redemption.go)、[model/wallet_card_tier.go](model/wallet_card_tier.go) 处理分类兑换与档位。 | [wallet](web/src/features/wallet/)、[subscriptions](web/src/features/subscriptions/)、[redemption-codes](web/src/features/redemption-codes/)、[bonus](web/src/features/bonus/)；[卡网模式](docs/wallet-card-store.md) 的外部购卡页本身不入账。 |
| 活动权益、邀请返利 | [service/activity.go](service/activity.go)、[middleware/activity-rate-limit.go](middleware/activity-rate-limit.go) 处理活动权益及 RPM/并发限制；[model/referral.go](model/referral.go)、[service/referral_settle_task.go](service/referral_settle_task.go) 处理返利。 | [activity](web/src/features/activity/) / [activity-codes](web/src/features/activity-codes/) 区分用户与管理端；邀请关系和返利在 [referral](web/src/features/referral/)。 |
| 用量日志、旧日志迁移、收益日报 | [controller/log.go](controller/log.go) 查询用量；[service/log_migration.go](service/log_migration.go) 将主库旧日志分批迁到独立日志库；[model/revenue_report.go](model/revenue_report.go) 汇总消耗、退款和入账。 | [usage-logs](web/src/features/usage-logs/)、[日志迁移设置](web/src/features/system-settings/maintenance/log-database-migration.tsx)、[revenue](web/src/features/revenue/)；[日报成本倍率](docs/revenue-report.md) 用于估算收益，不改变用户账单。 |
| 在线调试（Playground） | [controller/playground.go](controller/playground.go) 从面板会话构建临时令牌上下文，再调用 `Relay`，复用推理与计费链。 | [playground](web/src/features/playground/) 调用 `/pg/chat/completions`，与助手的 `/api/assistant/chat` 不同。 |
| 内置 AI 助手 | [controller/assistant.go](controller/assistant.go) 提供 SSE 和确认接口；[service/assistant/](service/assistant/) 处理 Chat/Responses、操作目录、写操作确认和 root 只读数据库工具。 | [assistant](web/src/features/assistant/)；用户/管理员双配置、直连或绑定渠道、上下文与日用量限制见 [assistant_setting](setting/assistant_setting/)。 |
| 看板、性能与系统运维 | [controller/usedata.go](controller/usedata.go) 查统计，[pkg/perf_metrics/](pkg/perf_metrics/) 聚合模型指标，[service/system_task.go](service/system_task.go) 调度后台作业。 | [dashboard](web/src/features/dashboard/)、[performance](web/src/features/performance/)、[system-info](web/src/features/system-info/)、[system-settings](web/src/features/system-settings/)。 |

共享 UI 在 [web/src/components/](web/src/components/)（`ui`、`layout`、`data-table`），HTTP 客户端在 [web/src/lib/http-client.ts](web/src/lib/http-client.ts)，客户端状态在 [stores/](web/src/stores/) 和 [context/](web/src/context/)。[i18n/config.ts](web/src/i18n/config.ts) 实际加载英文 `en.json` 和简体中文 `zh.json` 两份资源。前端构建用 Bun + Rsbuild，测试用 Vitest，命令见 [web/package.json](web/package.json)；桌面壳是单独的 Electron 应用，入口在 [electron/main.js](electron/main.js)，打包见 [electron/README.md](electron/README.md)。

## 6. 当前工作树新增（尚未进入上述基线）

尚未跟踪的文件列为工作树路径，合并后再移入上面的功能索引。

| 功能 | 从入口追到实现 | 边界 |
|---|---|---|
| 渠道外接与来源隔离 | 管理页 `/channel-access` 在 `web/src/features/channel-access/`；`/api/channel/external-keys` 对应 `controller/external_channel_key.go`、`service/external_channel_key.go` 和 `model/external_channel_key.go`。模型请求从 [middleware/auth.go](middleware/auth.go) 的 `ModelRelayAuth` 进入 `middleware/external_channel.go` 校验绑定渠道。 | Key 只调用绑定渠道的模型，不跨渠道重试、不开放异步任务；按签发管理员账户计费。[用量日志](model/log.go) 以 `external_key_id` 区分来源，管理端可看 `/usage-logs/external`。说明：`docs/channel-external-access.md`；回归测试：`router/external_channel_key_test.go`。 |
| 余额单位与模型单价展示拆分 | [general_setting.go](setting/operation_setting/general_setting.go) 分别配置两种单位；`model/model_price_currency.go` 迁移旧配置；[controller/misc.go](controller/misc.go) 通过状态接口下发，前端在 [currency.ts](web/src/lib/currency.ts) 分别格式化。 | 模型报价使用 USD、CNY 或自定义货币，不随余额切到 token 单位；这项设置不改变充值或实际扣费。迁移测试：`model/model_price_currency_test.go`。 |

## 7. 修改时要守住的边界

- **计费**：先限制请求中的 token 上限、图片数量、任务时长等乘数；额外倍率走 `PriceData.AddOtherRatio`。配额换算统一用 [common/quota_math.go](common/quota_math.go)，上限 `MaxQuota = 2^53 - 1`；结算发生饱和时在消费/任务日志的 `other.admin_info.quota_saturation` 留痕。不要只查实扣而漏掉预扣和退款。
- **持久化与序列化**：主库 SQL 必须兼容三种方言；日志查询按日志库方言处理。标准行锁用 [model.lockForUpdate](model/locking.go)。根模块业务 JSON 编解码走 [common/json.go](common/json.go)。
- **构建**：Go 工具链以根 [go.mod](go.mod) 和 [relaykit/go.mod](relaykit/go.mod) 为准。主程序内嵌前端，干净检出先在 `web/` 执行 `bun install`、`bun run build` 生成 `web/dist`。涉及 `relaykit` 或其公共 API 时须独立验证：`cd relaykit && GOWORK=off go build ./...`。
- **维护地图**：路由、协议边界或功能归属变化时，从注册点重走相应链路；用 `git diff --name-status 1d8a2450c..HEAD` 和 `git status --short` 区分已提交与在途改动。完整开发约定见 [AGENTS.md](AGENTS.md) 和 [web/AGENTS.md](web/AGENTS.md)。
