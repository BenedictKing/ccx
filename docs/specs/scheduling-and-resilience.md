# 调度、故障转移与运行保护

> 状态：现行规格
> 代码基线：`53b79829`

## 1. 目标与范围

调度器在六类独立渠道池中，按用户显式意图、模型硬约束、运行健康和持久顺序选择上游，并在一次请求的预算内完成 URL、Key、渠道或显式模型序列的故障转移。

- 硬约束优先于偏好：鉴权、路由前缀、模型支持、上下文/输出、视觉、Embedding、子代理参与和显式渠道限制不得被优先级或亲和绕过。
- 普通调度是确定性规则，不根据提示词内容自动评判质量、成本或任务难度。
- 运行保护包括指标熔断、half-open 探测、主动限速、响应头冷却、负载软跳过和定时 Key 恢复。
- 本文定义跨协议共用规则；协议提交边界见[协议规格](protocol-gateway.md)，子代理独立池见[会话规格](sessions-and-subagents.md)。

非目标：不承诺所有失败都可重试，不在响应已经提交后拼接另一上游，不通过关闭熔断绕过鉴权、余额、人工暂停或限速。

## 2. 渠道状态与配置契约

| 配置                     | 现行语义                                                                                                                                                           |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `status`                 | `active` 参与普通调度；`suspended` 暂停；`disabled` 为备用池，不参与普通请求。共享的鉴权、Key 和运行保护状态不因界面展示而消失。                                   |
| `priority`               | 数字越小越优先；未显式设置时按当前索引/归一化结果排序。拖拽排序持久修改顺序，不等于 Promotion。                                                                    |
| `promotionUntil`         | 有效期内的普通渠道临时优先，可绕过自动健康检查尝试一次；受 Key、运行 cooldown 和硬约束限制。                                                                       |
| `X-Channel`              | 按渠道名称显式指定；仍需通过模型、前缀、上下文、子代理参与、本次失败及运行可用性（active、有 Key、无运行 cooldown、熔断非 open）检查，不自动换到别的渠道。         |
| `modelFallbackPolicies`  | 用户显式配置请求模型、顺序、最大尝试和重试窗口；不是按内容智能选模。                                                                                               |
| `circuitBreakerDisabled` | 仅关闭该渠道自动熔断过滤，不关闭鉴权/余额拉黑、人工状态、模型约束或限速 cooldown。                                                                                 |
| 限速字段                 | RPM 和最大并发为 0 表示不限；窗口 JSON 名保留 `rateLimitWindowMinutes`，当前值按秒解释；可显式启用响应头冷却。Key 级限速不在渠道内保存，见根配置 `keyRateLimits`。 |
| 流式超时                 | 渠道值 0 继承全局，-1 禁用，正数覆盖；全局默认首内容 90 秒、活动空闲 90 秒、工具调用空闲 300 秒。                                                                  |

- 未配置环境或调校台时，全局熔断默认滑动窗口 20、失败率阈值 70%、连续可重试失败阈值 5；调校台保存的 `circuitBreaker` 优先于同名环境兜底。
- 非流式请求和响应头超时支持全局及渠道覆盖；流式请求由响应头和流式健康字段控制，不能套用非流式总超时。
- 管理界面的状态、排序、Promotion、Resume 和调校台必须展示保存后真实配置；保存失败不得假装运行状态已改变。
- Fuzzy 开关、全局熔断参数和 Agent 模型回退策略在写盘成功后生效。编码或写盘失败时保留旧配置、渠道 UID 和上次成功写入的摘要，可重试同一更新。Fuzzy 与熔断设置成功后在锁外异步通知配置变更回调，失败时不通知。模型回退策略沿用按 Agent 和协议替换、由请求读取的方式，不额外触发回调。
- 六协议部分排序从 1 起只改所列渠道的优先级，暂停清除目标促销、禁用保留其期限，正时长促销替换同协议原促销、非正时长只清除目标，以上操作均在保存成功后发布配置并记录成功日志，失败可用相同参数重试。

## 3. 候选过滤与选择顺序

每次选择使用同一请求的配置快照，顺序如下：

1. **状态与模型**：过滤普通禁用、未激活策略和不支持有效请求模型的渠道，按 priority 或子代理序列排序。
2. **路由前缀**：有前缀只保留精确匹配渠道；无前缀排除所有配置前缀的渠道。
3. **上下文与能力**：校验输入窗口、显式输出、视觉和协议特定候选过滤；Vectors 再执行 Embedding 兼容过滤。
4. **显式渠道**：`X-Channel` 在硬约束后的集合内精确命中，不享有绕过权；暂停、无 Key、运行 cooldown 或熔断 open 的渠道直接拒绝并说明原因。
5. **Promotion**：普通请求优先尝试促销渠道；子代理独立策略禁用普通 Promotion。
6. **Trace/成功来源亲和**：主、子角色使用不同亲和键；普通亲和会让位给数字更小且健康的候选，加密续轮以来源兼容为先。
7. **普通 priority**：跳过本次已失败、非 active、无 Key、open/不健康、运行 cooldown 和负载软跳过的渠道，选择第一个合格项。
8. **压力与降级**：低水位候选不可用时允许高水位渠道兜底；健康候选均不可用时按当前降级规则选择失败率较低的候选并记录原因。

- 限流水位达到 50% 进入软跳过；降到 30% 以下并持续 5 分钟后恢复。文本请求可在普通文本池压力达到当前阈值时保留视觉渠道，避免占满图片能力。
- 不提供按当前配置模拟选择的诊断入口；调度原因与跳过轨迹只从真实请求观测读取（渠道日志详情的调度原因，及复制日志导出的调度轨迹字段），不能用当前配置重放冒充历史。
- 模型 fallback 策略按用户顺序逐目标执行；显式 `X-Channel` 或加密来源保护会禁用普通模型候选链，防止重试改发其他模型。加密来源保护对主对话与子代理同样生效：Responses 请求体带 `encrypted_content` 或 `previous_response_id` 时，只以原请求模型在渠道、地址、Key 之间 failover，不进入该模型配置的回退目标（密文只能由原上游解密，换模型必然失败）。不带这两类续轮字段的普通请求仍按候选链执行。

## 4. 重试、熔断与限速运行逻辑

### 请求预算与故障转移

- 同一请求内，已成功拉黑或已对当前模型禁用的 Key 在切换 BaseURL 后继续排除。仅针对单个地址的失败仍允许在同渠道的下一个地址重试。
- 上游 HTTP 错误的 `error.code` 为 `token_route_session_unavailable` 且 `error.message` 明确写明「不支持该模型」时，即使状态码为 429，也按 `model_not_found` 处理：仅在当前渠道限制该 Key 与映射后的实际模型，默认 1 小时后恢复，并继续故障转移。仅提示绑定来源临时不可用或普通限流时，沿用现有冷却与重试策略，不添加模型限制。
- 确定性的 Key×模型错误记为失败，但不据此标记整 Key 临时失败、累计熔断失败或降低地址优先级。上游明确提供的限速响应头仍按限速规则处理。

- 显式模型 fallback 策略的非法/缺省预算归一为最多 6 次上游尝试、90 秒；允许配置上限为 30 次、300 秒。预算被该请求的所有目标和尝试共享，子代理池退回普通池时沿用剩余次数和原截止时间。每次实际出站前消费一次。
- 转换到 Chat 的流式请求因上游不接受 `stream_options` 而去掉该参数重发，属于同一次上游尝试的参数降级，不另计预算、尝试次数或 Key 失败；触发条件见[协议网关规格](protocol-gateway.md)第 3 节。
- 未配置显式模型策略时沿用各协议渠道、URL、Key 循环，不虚构统一的 6 次/90 秒默认。
- 已消费预算但请求构造未进入上游时不计为上游尝试；观测、预算和日志对“尝试”的定义必须分别保持一致。
- 短空响应允许当前实现的快速重试窗口；其他可重试错误按分类换 Key、URL 或渠道。客户端取消、确定性的请求错误及已提交响应不进入无界重试。

### 熔断与探测

- 指标按协议隔离，并按 BaseURL、Key、serviceType 身份记录；失败率达到窗口阈值或连续可重试失败达到阈值可进入 open。
- open 到期后进入 half-open，只有获得探针资格的请求可验证；成功达到恢复目标后 closed，失败重新 open 并退避。
- 渠道聚合状态由各 URL/Key 状态形成；`circuitBreakerDisabled` 只把自动渠道熔断视为 closed，其他硬限制继续执行。
- 熔断状态在 SQLite 可用时持久化，启动恢复；指标持久化失败可降级内存模式并暴露诊断。

### 主动限速与冷却

- 同渠道热重载沿 UID 保留许可和等待队列；不同 UID 接替原索引时独立计数。Key 全局计数按 Key 指纹保留，不随渠道增删、重排或改名重置。并发许可按入队先后授予仍在等待的请求，取消或超时的等待者不占用名额。

- Key 级限速（RPM、窗口、最大并发、响应头调速开关）全局只存一份：根配置 `keyRateLimits` 以 Key 指纹（`utils.APIKeyID`，SHA-256 十六进制）为键，只保存指纹、掩码和取值，不保存明文。所有协议、所有渠道读取同一份并共用同一套计数（RPM 窗口、在途并发与冷却），同一把 Key 不会因渠道不同而得到不同上限。字段为 `rpm`、`windowSeconds`（0=60 秒）、`maxConcurrent`、`autoFromHeaders`（缺省沿用发起请求的渠道开关）。
- 渠道 `rateLimitRpm` 与窗口是该渠道内每把 Key 的默认 RPM，按"渠道×Key"单独计数，只在该 Key 没有全局 RPM 时生效；Key 有全局 RPM 时由全局设置接管。渠道最大并发约束整个渠道的合计。一次常规 HTTP 尝试依次取得渠道并发、Key 全局限速、渠道默认 RPM 三类许可，任一失败即释放已取得的许可并换 Key 或渠道。
- 写入 Key 全局限速只走渠道更新请求的 `keyRateLimits` 列表：每项以完整 `key` 定位，`rpm`/`windowSeconds`/`maxConcurrent` 缺省不变，数值 0 清除，负数拒绝；`autoFromHeaders` 只能通过配置文件设置。Key 必须在本次更新后属于该渠道（现用或禁用列表），否则整次更新失败。条目所有字段都清空时删除。渠道 `apiKeyConfigs` 不再保存限速字段：旧配置与旧客户端写入的 `apiKeyConfigs[].rateLimit*`（含禁用 Key 的配置快照）在保存时并入全局并从渠道中清除，多处取值按最严格合并（RPM 与并发取最小正值，窗口取最大值，响应头调速任一开启即开启）。不再被任何渠道的现用列表、禁用列表或 `apiKeyConfigs` 引用的 Key 条目在保存时删除（历史 Key 的元数据仍在时保留其限速，以便恢复）。保存前的变更检测先做同样的整理，旧客户端等价重放不会重复写盘。
- 渠道视图返回 `keyRateLimits`，列出本渠道中已有全局限速或与其他渠道共用的 Key：完整 `key`（与该视图已返回的 Key 列表同等鉴权）、全局取值和 `sharedWith`（共用该 Key 的其他渠道的协议、UID 与名称）。
- 渠道和 Key 的并发许可随请求释放，同一许可重复释放只生效一次。热更新上限保留全部在途计数，包括不限并发时取得的许可。扩容或改为 0（不限）时唤醒可放行的等待者，缩容后须等在途数低于新上限才放行。等待仍可取消或超时，调整并发上限保留 RPM 窗口记录和冷却截止时间。
- 新对话优先选择低于 50% 水位的可用 Key；都超过水位时仍可以使用有剩余容量的 Key。已有对话优先复用最后成功的 Key，只有 Key 已满、冷却、熔断、禁用或模型不兼容才尝试其他 Key。没有可立即发送的 Key 时使用有界排队；排队超时后继续 failover。
- `rateLimitAutoFromHeaders=true`（或 Key 全局 `autoFromHeaders=true`）时解析 `Retry-After`、Anthropic 和 OpenAI reset/remaining 头。429 和剩余额度耗尽只冷却实际使用的 Key 或显式共享的 quota group：未分组 Key 的冷却记在该 Key 的全局计数上，所有协议、所有渠道一同避开；quota group 冷却仍只在本渠道内共享。共享上游配额的多个 Key 仍各自计算主动 RPM。5xx 退避保留渠道作用域。
- 冷却只延长不缩短，最多到当前时间后 1 小时；热更新配置保留已有 cooldown 和运行令牌。

## 5. 状态、异常与恢复边界

- 定时恢复 Key 与相应的自动激活共用一次配置提交，保存失败可在下一次扫描重试，成功后才更新运行指标。人工暂停渠道会保存暂停意图，即使最后一个 Key 被动移除或被拉黑，定时恢复也只恢复 Key，不重新启用渠道。已有 Key 的暂停渠道继续暂停，Key 自身的人工暂停标记也予以保留。未记录暂停意图的旧配置保持兼容：扫描和提交时均为 `suspended` 且无 Key 时，恢复首个 Key 可自动激活渠道。

- 手动暂停/恢复、自动拉黑、Key×模型限制和 quota group×模型限制是不同状态，不得用一个布尔值互相覆盖。
- 自动定时恢复在 UTC 每日 00:00:01、08:00:01、16:00:01 扫描六类渠道；`disabled` 渠道跳过，Key×模型到期限制独立清理。
- 整 Key 只恢复允许自动恢复的原因，并尊重显式 `recoverAt`；无该时间时，禁用不足 1 小时不恢复。满足条件且渠道因无 Key 而 suspended 时可重新激活。
- 周期用量上限：错误正文命中“使用上限/用量上限”或英文 `usage limit` 且带达到/超出/耗尽语义（不含速率、频率、并发等短时限流措辞）时按 `usage_limit` 拉黑整 Key，与余额同受 `autoBlacklistBalance` 约束。正文中“重置/reset”附近的 `YYYY-MM-DD HH:MM[:SS]` 解析为 `recoverAt`：带时区按原时区，不带时区按 UTC+8（已知上游智谱以北京时间输出）；早于当前或超过 32 天视为无效。没有有效重置时间时不写 `recoverAt`，沿用三槽位+最小 1 小时规则。
- 带上游 `recoverAt` 的 `usage_limit` Key 由恢复循环每分钟检查，到点即恢复，不等待 UTC 槽位；该精确恢复只处理整 Key，不清理 Key×模型限制，不推进槽位检查点，恢复后同样只把 open 的 Key 转 half-open。共享 quota group 的同组其他 Key 不连带拉黑，期内由组冷却避让，冷却到期后各自命中再各自拉黑。
- 定时恢复提交成功后，只把熔断状态为 `open` 的 Key 转为 half-open 等待探针验证；`closed` 或没有熔断记录的 Key 保持原状，不强制进入只放行单个探针的 half-open。已在 half-open 的 Key 不重置其探测进度。
- `scheduled_recovery_state.json` 保存最近成功检查的 UTC 时间。首次启动只建立检查点。启动、槽位定时器和分钟兜底均按实际处理时刻检查，只补跑上次检查后最近的槽位。延迟送达的 tick 或系统时钟回拨不能回退检查点，也不能重跑已成功的槽位。恢复执行失败保留原检查点，下次唤醒时重试。
- 手动 Resume 只恢复其职责范围内的渠道和运行状态，不应复活人工删除、明确排除的站点分组或仍处永久限制的对象。渠道级 Resume（`POST /api/{type}/channels/:id/resume`）重置熔断指标并清除该渠道及其现用 Key、quota group 的运行限流冷却（Key 全局限流器因跨协议/跨渠道共享，相关 Key 的全局冷却也一并清除），并恢复余额、配额等允许自动恢复的原因及 `authentication_error` 被拉黑的 Key；其中 `authentication_error` 仅由用户显式点击渠道恢复时解除，不参与定时恢复。人工暂停的 Key、权限错误和 `remote_token_deleted` 不在此恢复，需在 Key 管理中逐个处理。
- 人工暂停与熔断是两类状态：渠道 `status=suspended` 表示人工暂停（或没有可用 Key 时被自动暂停），熔断只看 dashboard 指标的 `circuitState=open`。Web 与 Desktop 编排的 Promotion 仅在渠道仍为 active 且熔断 open 时先调用一次渠道 Resume（不改写 `status`）再设置促销；渠道为 `suspended` 时不调用 Resume、不改状态、不设促销，提示“渠道已暂停，请先启用再设置促销”。`setChannelPromotion` 本身只写 `promotionUntil`，不恢复 Key、不改状态。
- 所有候选不可用必须返回可诊断原因；degraded 兜底不是绕过 `failedChannels`、硬模型约束或显式指定渠道的理由。
- 配置重载不丢失现有限速 cooldown；后台恢复、指标写入或观测失败不得直接中断正常代理，但必须留下日志和诊断。
- 回滚配置时同时考虑渠道状态、禁用 Key、策略和持久指标；仅替换二进制不代表运行状态已回滚。

## 6. 验收标准

| 场景                           | 必须结果                                                                                                                                                                                                                                                  |
| ------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 前缀、模型、上下文和 X-Channel | 硬约束依次生效，显式渠道不能绕过，错误说明具体不合格原因。                                                                                                                                                                                                |
| priority、Promotion、亲和      | 数字小者先选；Promotion 只影响普通池；普通亲和可被更优健康渠道覆盖。                                                                                                                                                                                      |
| 手动 Resume 与 Promotion       | Resume 重置熔断、清除渠道/Key/quota group 的运行限流冷却，并恢复可自动恢复原因及 `authentication_error` 的拉黑 Key（认证错误只响应手动操作）；人工暂停的 Key、权限错误和 `remote_token_deleted` 不随渠道恢复。人工暂停的渠道点促销不恢复 Key、不改状态并给出提示，熔断 open 的渠道先 Resume 再促销。 |
| 显式模型 fallback              | 主模型穷尽后才到备用；所有尝试共享次数/时间，第三把超限 Key 不发送。                                                                                                                                                                                      |
| 加密续轮与显式模型 fallback    | Responses 请求带 `encrypted_content` 或 `previous_response_id` 时不进入回退目标，只以原模型在渠道/Key 间 failover（主对话与子代理一致）；无续轮字段的请求候选链照常。                                                                                     |
| 同渠换 Key/URL 与跨渠道        | 每次正文按当前尝试独立构造，渠道身份、尝试数和失败原因记录准确。                                                                                                                                                                                          |
| 绑定来源不支持模型             | 429 后同组其他 Key 能接手；后续请求跳过受限组合，原 Key 仍能请求其他模型。                                                                                                                                                                                |
| 熔断与关闭开关                 | open→half-open→closed/open 正确；关闭自动熔断后鉴权/余额/限速仍拦截。                                                                                                                                                                                     |
| 限流水位与响应头               | 50%/30%+5 分钟状态正确，冷却不缩短且最长 1 小时，取消排队及时退出。                                                                                                                                                                                       |
| Key 全局限速                   | 同一把 Key 在不同协议的渠道中共用 RPM、并发与冷却计数，任一渠道读到的取值相同；更新只改提交的字段，非本渠道 Key 被拒绝；旧配置迁移取最严格值且渠道配置不再含限速字段；无引用的条目被清理。                                                                |
| 提交后断流和取消               | 不拼流、不继续重试，终态不被误记成功。                                                                                                                                                                                                                    |
| 定时恢复                       | 三个 UTC 槽位、错过补跑、recoverAt、最小 1 小时和失败检查点行为正确；恢复后仅 `open` 的 Key 转 half-open，`closed` Key 不变。                                                                                                                             |
| 周期用量上限                   | 智谱 1308 与 Kimi 周限额按 `usage_limit` 拉黑，速率/频率限流不拉黑；正文重置时间成为 `recoverAt`，到点后一分钟内恢复；无重置时间走槽位。                                                                                                                  |

调度测试至少同时覆盖四文本 HTTP、Responses WS、Images 和 Vectors 的共用边界，使用可控时钟及本地假上游验证真实发送次数。

## 7. 实现与测试索引

- 定时恢复的原子写入和旧时间戳兼容见 `config/scheduled_key_recovery.go` 及对应测试。配置重载按 UID 保留并发计数见 `backend-go/rate_limit_config_test.go`，等待顺序、超时和取消见 `ratelimit/limiter_test.go`。Messages 多地址的凭证和模型限制回归见 `handlers/messages/handler_response_matrix_test.go`。

- 候选过滤与选择：`backend-go/internal/scheduler/select.go`及 `channel_scheduler_test.go`。
- 绑定来源不支持模型：`common/failover.go` 的 `keyModelRestrictionReason` 识别错误，`common/upstream_failover.go` 调用 `config.DisableKeyModel`。回归见 `common/failover_blacklist_test.go` 和 `responses/handler_response_matrix_test.go`，使用本地假上游，未请求真实站点。
- 周期用量上限：识别见 `common/failover_usage_limit.go` 的 `isUsageLimitMessage`（`ShouldBlacklistKey` 与流内 `DetectStreamBlacklistError` 共用），重置时间解析复用 `utils/quota_reset.go` 的 `ExtractQuotaRecoverAt`（不带时区按 UTC+8），回归见 `failover_usage_limit_test.go`、`utils/quota_reset_test.go` 及 `upstream_failover_test.go` 的智谱 1308 假上游；拉黑写入见 `config.BlacklistKeyUntil`（`usage_limit_recovery_test.go`）；精确恢复见 `config/scheduled_key_recovery.go` 的 `RestoreDueUsageLimitKeys`、`scheduler/recovery.go` 的 `RunDueUsageLimitRecoveries`，循环接入见 `backend-go/recovery_checkpoint.go`。
- 定时恢复：`scheduler/recovery.go`、`channel_scheduler_recovery_test.go`。网关循环、检查点和延迟 tick 回归见 `backend-go/recovery_checkpoint.go`、`backend-go/recovery_state_test.go`。恢复后仅 open 的 Key 转 half-open 见 `transitions/recovery.go`、`transitions/recovery_test.go` 及 `metrics` 的 `MoveKeyToHalfOpenIfOpen`。
- 请求预算与故障转移：`common/retry_budget.go`、`multi_channel_failover.go`、`upstream_failover.go`及对应集成测试。加密续轮关闭模型候选链见 `common/multi_channel_failover.go` 的 `HandleMultiChannelFailoverWithSelectionFilter`（`preserveTraceAffinity` 成立即不采用回退策略，判定入口 `common/responses_affinity.go`）；回归 `common/model_fallback_test.go` 的 `TestResponsesEncryptedContinuationDisablesModelFallbackChain`（主对话带 `encrypted_content` / `previous_response_id` 只尝试原模型，无续轮字段时候选链照常）。仅用本地假渠道验证，未在真实 Codex 客户端复测。
- 熔断：`metrics/channel_metrics_circuit.go`、`channel_metrics_circuit_breaker_test.go`。
- 渠道级手动 Resume：`config/channel_resume.go` 的 `ResumeChannelKeys`（余额/配额自动恢复原因及手动 `authentication_error`；不恢复 permission/remote deleted/人工暂停），由 `handlers/channel_metrics_handler.go` 的 `ResumeChannel` 调用；`scheduler/key_runtime_state.go` 的 `ResetChannelRateLimitState` 同步清除渠道、quota group 及相关凭证的运行冷却，底层清理见 `ratelimit/limiter.go`/`manager.go`。Promotion 只写促销期见 `config/channel_orchestration.go` 的 `setChannelPromotion`，不恢复 Key 的回归见 `config_channel_orchestration_test.go`。Resume 冷却清理回归见 `scheduler/key_runtime_state_test.go` 和 `handlers/channel_metrics_handler_test.go`；Web 编排区分人工暂停与熔断的回归见 `frontend/src/components/ChannelOrchestration.test.ts`，Desktop 见 `desktop/frontend/src/components/console/ChannelManager.test.ts`。
- Key 全局限速：存储、整理、更新与视图见 `config/key_rate_limits.go`，回归见 `config/key_rate_limits_test.go`（最严格合并、写时复制、引用清理、跨协议读写同值、旧配置加载迁移），黑名单快照与等价重放见 `config_blacklist_test.go`、`config_channel_update_test.go`。限速器作用域见 `keypool/keyconfig.go` 的 `CredentialScope` / `ChannelDefaultLimits`，热重载同步见 `backend-go/main.go` 的 `applyChannelRateLimits` / `currentRateLimitConfig` 及 `rate_limit_config_test.go`（含跨协议共用并发）；调度避让见 `scheduler/select.go` 的 `CredentialRateLimitLoad` 及 `key_runtime_state_test.go`。
- 主动限速：`ratelimit/limiter.go`、`hints.go`、`keypool/keyconfig.go`及包内测试。Messages 假上游覆盖按 Key 独立计数、共享配额组、已有与新对话分流。原生 Responses WebSocket 和上游 compact 的独立传输路径不在此规则内。智谱 429/1308 的出站次数、共享配额组和 5xx 渠道退避见 `upstream_failover_test.go` 的本地假上游测试；未再次请求真实上游。
- 调度轨迹：`scheduler/selection_trace.go` 生成摘要，经 `handlers/common/channel_log_helper.go` 写入渠道日志 `selectionTraceSummary`，Web `ChannelLogsDialog.vue` 不展示，仅随复制日志导出。
