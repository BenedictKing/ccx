# 渠道配置与模型能力

> 状态：现行规格
> 代码基线：`53b79829`

## 1. 目标与范围

渠道是某一协议入口下的上游连接及调度单元。本文定义渠道配置、模型映射、能力元数据、瞬态渠道发现和模型连通性测试的现行契约。

- 六类渠道分别保存在 `upstream`、`chatUpstream`、`responsesUpstream`、`geminiUpstream`、`imagesUpstream`、`vectorsUpstream`；管理路径统一为 `/api/{type}/channels/*`。
- `channelUid` 是历史观测和子代理策略使用的稳定身份；数组 `index` 只用于当前管理操作，重排、改名和换 Key 不得改变 UID。
- `groupMultiplier` 是整个渠道的费用倍率，适用于所有当前及历史 Key。留空按 1，填写 0 表示免费；接受任意有限非负值。不按倍率筛选 Key。Web 和桌面渠道编辑在“基础信息”中紧随名称展示唯一的倍率字段和已绑定的站点分组，并提示不同分组或倍率拆分为独立渠道（Web 的“按其他分组创建渠道”入口同在此处）；不再设独立的分组区块。禁用某个模型不提供单独设置：一个渠道即一个分组，直接在“支持的模型”中添加 `!` 排除规则，请求这些模型时跳过本渠道并故障转移到其他渠道。界面不再新建 `disabledGroupModels` 分组或单 Key 限制，已有记录作为旧版限制在 Key 管理区展示并可恢复（后端接口保留以兼容）。站点重新接入会按分组模型刷新白名单，但保留渠道上已有的 `!` 排除规则。Key 管理区不承载分组或倍率。站点托管的倍率由绑定与对账维护。渠道列表在名称旁以 `Nx`（如 `0.04x`）标签显示已显式设置的倍率（含 0），悬停说明倍率和站点分组；未设置时不显示，用户无需在渠道名称中填写倍率。
- `rechargeRate` 是渠道的充值汇率，表示每 1 美元计费额度实际花多少人民币（¥/$）。必须是有限正数；留空时按默认 6.8 折算，填 null 即清除。它只用于把费用折算成人民币，不参与调度，也不改变 USD 估算。Web 和桌面端在“基础信息”的倍率字段旁编辑。渠道绑定的站点账号有公示充值价格时，界面显示“站点公示 ¥X/$（仅供参考）”并提供“采用”按钮，参考值不会自动写入渠道。
- `sitePricing` 是站点对账写入的只读模型价格快照，键为站点模型名（精确匹配），值为不含分组倍率的 USD/1M 单价 `{input, output, cacheRead, cacheWrite}`。渠道编辑界面不展示该字段的写入入口，管理 API 的渠道更新也不接受它，普通渠道保存不得清空它；快照随站点归属失效：解绑、切换站点账号或分组时清除，复制到其他分组的渠道从空快照开始，等新归属下次对账填充（见[账号规格](accounts-and-keys.md)）。
- 升级旧配置时，仅当旧渠道各当前及停用 Key 的有效倍率一致才迁移到渠道（未设置的 Key 按 1）；显式渠道倍率优先。旧值不一致时按 1，保留迁移前配置备份并记录渠道名称，供用户按需拆分。旧 Key 倍率和渠道倍率上限不再写出。
- `serviceType` 描述上游协议，`channelKind` 描述 CCX 对外入口，两者可以不同；不得仅凭模型名称猜测协议。
- 渠道发现使用表单草稿和临时配置，不直接保存渠道；连通性测试使用已保存渠道，结果不构成对所有上游能力的永久保证。

非目标：不自动对未知上游启用智能评分，不为 Images/Vectors 提供文本渠道的模型连通性测试，不用模型注册表代替真实请求验收。

## 2. 配置与界面契约

- Web 和 Desktop 的测速结果按服务端实际测速的渠道 UID 归属。响应和发起时的渠道身份不一致时丢弃该结果；旧响应缺少身份时不能把不确定的延迟跨渠道保留。倍率标签和提示应能区分任何有效正倍率与零。
- 站点重新接入按路由规则的分隔符拆分既有模型配置，保留每条有效的排除规则，正向规则使用站点本次给出的模型。

Web/Desktop 的渠道列表按协议分组；新增、复制和编辑使用同一配置语义。核心字段如下：

| 字段组     | 契约                                                                                                                     |
| ---------- | ------------------------------------------------------------------------------------------------------------------------ |
| 身份与连接 | `channelUid` 稳定；`name` 可改；`baseUrl`/`baseUrls` 支持单地址与故障转移地址；`apiKeys` 支持多 Key 轮换。               |
| 协议与认证 | `serviceType` 必须与上游匹配；`authHeader` 支持自动、Bearer、`x-api-key`；上游认证与 CCX 管理/代理密钥分离。             |
| 网络       | `proxyUrl` 支持当前 HTTP/HTTPS/SOCKS5 客户端；`insecureSkipVerify` 仅显式开启；`customHeaders` 最后应用到上游请求。      |
| 模型       | `supportedModels` 过滤客户端请求模型；`modelMapping` 改写出站模型；`reasoningMapping` 控制推理档位；能力按实际模型解析。 |
| 调度与保护 | `priority`、`status`、`promotionUntil`、限速、超时、熔断开关和 Key 配置见调度规格。                                      |
| 兼容选项   | Claude/Gemini/Responses/Chat/Images 各自开关默认关闭，只有明确需要时启用；不得由 UI 静默全量开启。                       |

- 表单中的 Base URL、Key、模型和兼容开关先形成草稿，点击保存后才进入 `config.json`；发现配置的“应用推荐”也只修改草稿。
- 新增或复制渠道生成新 UID；普通列表拖拽修改顺序，不改变 UID。删除渠道同时清理其子代理引用，历史观测仍保留调用时名称。
- 六协议仅在保存成功后将新增渠道置于列表首位，并将其新 UID 追加到已启用的对应文本协议子代理策略末尾；写盘失败时原列表与策略保持原状，恢复写入后可重试同一新增请求。
- 六协议的 `DELETE /api/{type}/channels/:id` 接受可选查询参数 `expectedChannelUid`。提供时，服务端在同一配置写锁内核对索引处的 UID 并删除。若该位置已不存在或 UID 与确认时的值不符（包括传入空值或无法解码的 UID），返回 409，不按 UID 追删其他位置，也不写配置或清理子代理引用、日志、指标与失败 Key 缓存。省略参数时沿用按索引删除的行为，各协议保留原有成功响应、无效 ID 和索引越界响应。
- 其余按 `:id` 下标定位的渠道写接口同样接受可选查询参数 `expectedChannelUid`：渠道更新（`PUT`）、状态、促销、恢复（`resume`）、Key 新增/删除/置顶/置底/暂停/恢复/拉黑恢复/模型限制恢复/分组模型禁用与恢复、模型映射更新。排序接口在请求体中接受与 `order` 逐项对应的 `channelUids`。提供身份而索引越界、或该位置 UID 不符时返回 409 `CHANNEL_IDENTITY_CONFLICT` 且不写配置；省略时沿用按索引写入。只读接口、模型连通性测试、兼容诊断和新增渠道不需要身份。
- 渠道更新按“未提交的字段保持原值”合并。Web/Desktop 编辑表单只提交相对打开时草稿的改动；新建渠道仍写入表单默认值。旧表单不能覆盖其他操作者的未编辑字段，也不能通过提交过期 Key 附加配置改变后端维护的站点归属、远端身份或状态。
- 渠道更新提交 `apiKeys` 时按三方合并保证不会复活后台已拉黑的 Key：提交值相对可选基线 `baseApiKeys` 新增的 Key 进入可用列表，基线中有而提交值没有的 Key 从可用列表移除，其余 Key 沿用当前状态——当前已在 `disabledApiKeys` 的 Key 即使出现在提交值中也不放回可用列表。请求未带 `baseApiKeys` 时以当前可用列表为基线，旧调用保持整表提交的原有行为。
- Web/Desktop 必须共享后端字段校验和 API 类型；前端预览模型时复用精确优先、最长包含、同长度字典序的规则，不另造匹配语义。
- 管理接口返回渠道视图时不得暴露完整上游 Key；真实 Key 只在新增/编辑所需的最小范围内处理。
- 六协议按 `apiKeys` 中首次出现的顺序排列活跃 Key 的 `apiKeyConfigs`，缺少附加配置的活跃 Key 补一个仅含 Key 的条目。其余配置追加在活跃项之后，保留各 Key 在配置列表中首次出现的相对顺序。仅提交 `apiKeys` 时沿用渠道已有的配置列表，显式提交 `apiKeyConfigs` 时使用提交的列表。
- 配置条目的 `key`、`name`、`quotaGroup` 去除首尾空白，忽略空白配置 Key。同一 Key 的后续条目在原位置覆盖整条配置，以最后一条为准。
- Vectors 的 `serviceType` 固定为 OpenAI 兼容；没有默认模型候选，模型可拉取或手工输入。Embedding 配置键匹配映射后的实际模型。
- 一键模型重定向按四层角色对位：`fable`/`astra` 使用最强模型的最高档（`max`），`opus`/`sol` 使用最强模型的次高档（支持时为 `xhigh`，否则为 `high`），`sonnet`/`terra`/`codex-auto-review` 使用 Flash/轻量模型的 `high`，`haiku`/`luna` 使用 Flash/轻量模型的 `medium`。轻量模型不支持 `medium` 时，支持 `low` 则使用 `low`，仅支持 `high`/`max` 则使用 `high`；没有分层模型或可靠档位元数据的上游保留单模型或未设置档位，不虚构模型 ID 或推理覆盖。应用模板只更新当前表单草稿，不改写已保存渠道。
- 单条模型映射更新在同一次保存中提交目标模型和推理档位；清空推理档位会移除该项覆盖。写盘失败后继续使用原映射，并可用原请求重试。
- MiniMax 一键模板遵循官方[模型搭配指南](https://platform.minimax.cn/docs/m-plan/model-pairing-guide)的“M4 想和审、M3.1 Flash 查和做”分工：`fable`/`astra` 使用 `MiniMax-M4/max`，`opus`/`sol` 使用 `MiniMax-M4/xhigh`，`sonnet`/`terra`/`codex-auto-review` 使用 `MiniMax-M3.1-Flash/high`，`haiku`/`luna` 使用 `MiniMax-M3.1-Flash/medium`。OpenAI 兼容入口使用 `reasoning_effort`；两个目标模型均支持视觉，模板不得设置 `noVision`、`noVisionModels` 或视觉回退。Web/Desktop 的 Messages、Claude 上游和 Responses 一键按钮均包含 MiniMax。
- GLM 使用 `glm-5.4` 承载 Fable/Opus 角色，`glm-5.3-flash` 承载 Sonnet/Haiku 角色；档位为 `fable=max`、`opus=high`、`sonnet=max`、`haiku=high`，Responses 对应 `astra=max`、`sol=high`、`terra`/`codex-auto-review=max`、`luna=high`（Flash 档位高于四层角色默认值，属于显式例外）。MiMo 使用 `mimo-v2.6-pro` 与较轻量的 `mimo-v2.6-flash` 分层（V2.5 已于 2026-10-21 下线）；V2.6 全系支持全模态理解，MiMo 的 Messages、Responses、Chat 模板均不得设置 `noVision`、`noVisionModels` 或视觉回退。GLM 的 Messages、Responses、Chat 模板均不得设置 `noVision`。MiMo 在 `serviceType=responses` 且 Base URL 为 `xiaomimimo.com` 时，出站仍按既有规则将 `max`/`xhigh` 规范化为 `high`，配置档位与最终出站档位需在观测中区分。
- Kimi Messages 一键模板为 `fable=k3.1-pro/max`、`opus=k3.1-pro/high`、`sonnet=kimi-for-coding/max`、`haiku=kimi-for-coding/high`。其中 Sonnet 使用 `kimi-for-coding` 的 `max` 是上述四层角色规则的显式例外；Kimi Responses 不套用该分层，仍按现有 `kimi-k3.1-pro` 映射与档位。
- DeepSeek 当前只有 `deepseek-flash` 一个模板模型，Kimi Responses 也复用现有 `kimi-k3.1-pro`，不为了形式上的强弱分层引入未验证模型。DashScope 的 Messages 与 Responses 套用 MiniMax 的四层分工，模型 ID 使用平台命名 `MiniMax/MiniMax-M4` 与 `MiniMax/MiniMax-M3.1-Flash`：`fable`/`astra` 为 `M4/max`，`opus`/`sol` 为 `M4/xhigh`，`sonnet`/`terra`/`codex-auto-review` 为 `M3.1-Flash/high`，`haiku`/`luna` 为 `M3.1-Flash/medium`；两者均支持视觉，不设置视觉回退。ModelScope 的 Messages 与 Responses 套用 DeepSeek 单模型模板：全部角色映射 `deepseek-ai/DeepSeek-V4.1-Flash-1017`（注册表按 DeepSeek V4.1 Flash 识别，支持视觉，不设置视觉回退），`fable`/`astra` 为 `max`，其余角色为 `high`。SenseNova 等未配置推理档位的上游只调整角色模型映射，继续让客户端推理参数按原有逻辑处理。

## 3. 模型解析与能力判定

### 映射与白名单

- `modelMapping` 精确匹配优先；否则按源字符串 UTF-8 字节长度降序执行包含匹配，同长度按字典序升序。单次映射不递归，未命中保持原名。
- `claude-auto-review` 是 Messages 渠道的专用源名，代表 Claude Code 自动模式的安全检查（`security_monitor/exact`，识别规则见[会话与子代理规格](sessions-and-subagents.md)）。客户端不发送这个名字；网关识别到安全检查后，用它在 `modelMapping` 和 `reasoningMapping` 中的精确条目覆盖请求模型在本渠道的映射：
  - 两项各自独立：只配置了其中一项时，另一项沿用请求模型（通常是 `claude-sonnet-5`）原有规则；渠道没有该条目时，行为与未引入本功能前一致。
  - 覆盖只作用于本次请求的渠道副本，不写回配置，不影响同名模型的普通请求；上下文与输出能力校验、协议转换、费用和日志均按覆盖后的实际模型处理，请求路由记录的映射来源显示为 `claude-auto-review`。
  - 选渠仍按客户端请求模型判断 `supportedModels`；存在普通模型候选链时，候选链决定渠道，选中渠道的 `claude-auto-review` 决定实际模型。
  - Web 与 Desktop 的 Messages 源模型候选包含该名称；内置模板与渠道发现不自动生成它。
- 命中但目标与原名相同记为 `matched_unchanged`，不得误报为改名；观测同时保留请求模型、本轮有效模型、映射模型和最终出站模型。
- `supportedModels` 为空表示全部允许；支持精确、`prefix*`、`*suffix`、`*contains*` 和 `!` 排除规则。排除优先；只有排除规则时其余模型允许。
- 白名单匹配客户端/有效请求模型，能力和 Embedding 元数据主要匹配映射后的实际模型。UI 展示必须区分这两层。

### 能力来源与路由

实际模型能力按以下顺序解析：渠道 `modelCapabilities` → 全局 `upstreamModelCapabilities` → 内置注册表 → 渠道 `defaultCapability` → unknown。渠道/全局先匹配实际模型，也保留对原始模型的兼容匹配；内置注册表支持当前的大小写折叠解析。

- 上下文路由启用时，按请求内容、输出预算及下游 Agent profile 计算最低窗口；估算值和 Agent 最低要求取较大者。
- 显式输出上限超过实际模型 `maxOutputTokens` 时不过滤渠道：该渠道保留为低优先级候选，排在能满足输出上限的候选之后；实际发往该渠道前，按实际模型上限下调请求中的最大输出字段并写入请求日志（`[{type}-Clamp]`）。这样避免客户端默认的大输出上限（如 64000）在只有小上限模型可用时直接变成“无可用渠道”。`compaction_trigger` 可跳过原始窗口校验，输出上限同样按下调处理。
- 未知模型默认只承载不超过 `unknownSafeWindowTokens` 的请求；`allowUnknownContext=true` 才允许大上下文落到未知渠道。
- 图片请求按 `noVision`、`noVisionModels` 和 `visionFallbackModel` 处理；能力过滤只决定候选资格，不改变用户配置的普通顺序。
- 候选中存在 `embeddingCapabilities` 时启用严格 Embedding 过滤：`embeddingSpaceId`（缺省取实际模型名）、有效维度及 `normalized` 语义必须兼容。全部旧配置无元数据时保持原 fallback。

所有解析都使用请求级配置副本；不得把角色模型、映射结果或视觉回退写回持久配置。

GLM-5.4 的内置能力先验覆盖 `glm-5.4`、日期后缀及 `[1m]` 长上下文形式：上下文窗口为 1048576 tokens，支持视觉输入和 `low`/`high`/`max` 推理档位。最大输出暂沿用 GLM-5.3 的 131072 tokens，待官方模型页确认。标准 API 定价取智谱开放平台人民币单价（每百万 tokens）：输入 8、输出 28、缓存命中 2；官方只公布单一 1M 档位，不设阶梯。缓存写入单价未公布，留空后按通用比例估算；缓存存储为限时免费，不写成单价。该条目描述 Coding Plan 能力，不代表已完成标准 API 或真实上游验收。

Kimi 按 API 按量计费与 Kimi Code 会员两种产品分别登记。API 模型取开放平台人民币单价（每百万 tokens）：K3.1 Pro 输入 13 / 输出 68 / 缓存命中 1.30，K3.1 Pro Highspeed 为 26 / 136 / 1.30，K3 为 20 / 100 / 2.00；三者显式记录缓存写入价，5 分钟档等于各自输入价，1 小时档为输入价的 2 倍。K2.7 Code 输入 6.50 / 输出 27 / 缓存命中 1.30，K2.7 Code Highspeed 为 13 / 54 / 2.60，K2.6 为 6.50 / 27 / 1.10；高速版必须使用独立条目，不得继承基础版单价。K2 页面未公布缓存写入价，留空后按通用比例估算。Kimi Code 会员模型另按以下映射记录估算单价，仅用于费用估算，不代表会员实际按 token 扣费：`k3` 对应 `kimi-k3`，`k3.1-pro` 与 `k3.1-pro-highspeed` 对应同名 API 模型，`kimi-for-coding` 对应 `kimi-k2.7-code`，`kimi-for-coding-highspeed` 对应 `kimi-k2.7-code-highspeed`；`-highspeed` 的输入价与输出价为基础版的 2 倍，缓存命中和缓存写入以定价页的高速版为准（K3.1 Pro Highspeed 的缓存命中价不翻倍）。`k3-256k` 在定价页没有独立价格行，沿用注册表中 `kimi-k3-256k` 的既有 USD 来源，不做汇率换算或推断；定价页未列出的其他条目同样沿用各自已有来源。

K3.2 Flash 同样按两条产品线分别登记，推理档位与输出上限不得混用：开放平台 API 条目 `kimi-k3.2-flash`（含 `kimi/` 前缀及日期后缀形态）按官方快速开始与模型参数参考登记为 `low`/`medium`/`high`/`xhigh`/`max` 五档（默认 `max`，思考始终开启、`thinking` 字段不支持），`max_completion_tokens` 默认 131072、最大 1048576，因此 `maxOutputTokens` 记为 1048576、`defaultOutputTokens` 与 `recommendedOutputTokens` 记为 131072；定价取开放平台人民币单价（每百万 tokens）输入 2 / 缓存命中 0.04 / 输出 8，5 分钟与 1 小时缓存写入分别为 2 与 4。Kimi Code 会员条目 `k3.2-flash` 按 Kimi Code 模型配置页登记为 `low`/`high`/`max` 三档（默认 `high`，不支持关闭思考），上游自行将 `medium` 归入 `high`、`xhigh` 归入 `max`，会员页未公布输出上限故不设置输出上限，定价沿用与开放平台相同的估算单价。请求侧 `normalizeModelReasoningEffort` 仅对档位恰为 `low`/`high`/`max` 的 moonshot/zai 模型收敛 `medium`/`xhigh`，因此 `k3.2-flash` 在 `reasoning_effort` 样式下仍把 `medium`/`xhigh` 收敛为 `high`/`max`、`none`/`off` 归为 `low`，而 `kimi-k3.2-flash` 原样透传五档。Agent profile 中 `kimi-k3.2-flash*` 同步五档与最大输出 1048576，`k3.2-flash*` 保持三档。开放平台 `kimi-k3.2-flash` 截至 2026-12-25 尚未公开上线（仅销售采购），两者均未做真实上游验收。

MiniMax M4 与 M3.1 Flash 的内置能力先验分别覆盖 `minimax-m4` 与 `minimax-m3.1-flash`（含已退役的 `-preview` 旧 ID）及日期后缀，匹配不区分大小写。两者的上下文窗口按官方口径记为 1000000 tokens（输入与输出合计）：M4 最大输出 262144，M3.1 Flash 最大输出 524288，官方推荐值均为 131072。两者思考始终开启、不可关闭（仅接受 `adaptive`），推理档位为 `low`/`medium`/`high`/`xhigh`/`max`，省略时默认 `max`，因此 `thinkingMode` 记为 `adaptive_always_on`；均支持图片与视频输入、工具调用和自动前缀缓存，不支持 `cache_control` 标记与 Priority 服务档。定价取国际站美元单价（每百万 tokens）：M4 输入 0.80 / 输出 3.10 / 缓存读取 0.05，M3.1 Flash 输入 0.15 / 输出 0.60 / 缓存读取 0.015。M4 发布时权重尚未开放；OpenRouter 标注的 M4 最大输出为 524288，与官方 API 参考的 262144 不一致，注册表以官方文档为准。两者仅提供能力先验，未完成真实上游验收。

GPT-6.3 Astra 的内置能力先验覆盖 `gpt-6.3-astra` 及带 `[-/]` 前缀、`@` 后缀的形式，匹配不区分大小写：上下文窗口 1050000 tokens（官方最大输入 922000），最大输出 128000，推理档位为 `low`/`medium`/`high`/`xhigh`/`max`，不支持 `none`；支持 Fast 模式，不支持 Ultrafast 模式与 Pro 模式。除视觉、工具调用、结构化输出与联网搜索外登记 `audioInput`；视频理解依赖 Responses API 的视频理解工具，不登记为原生输入。定价取 OpenAI 官方美元单价（每百万 tokens）：输入不超过 272K 时输入 8 / 缓存命中 0.40 / 输出 40，超过 272K 后整笔请求按 16 / 0.80 / 60 计费，按两档 `pricing.tiers` 记录；缓存写入价沿用 GPT-6 家族条目的约定不单独登记，费用估算按输入价的通用倍率推导。Agent profile 默认窗口 272000、上限 1050000，与 GPT-6.2 Astra 一致；该模型在共享优先级、Chat/Responses 默认探测顺序和 Codex 源模型候选中均排在 GPT-6.2 之前。无版本号的短别名默认指向同系列最新版本，注册新版本时一并迁移，无需单独确认：`astra` 别名模式随本次发布从 GPT-6 Astra 条目移入本条目，字面量 `astra` 及带 `[-/]` 前缀、`@` 后缀的形式按 GPT-6.3 Astra 的能力与定价解析；`gpt-6-astra` 与 `gpt-6` 仍由 GPT-6 Astra 条目承载。该条目仅提供能力先验，未完成真实上游验收。

DeepSeek V4.1 Flash 的内置能力先验覆盖 `deepseek-v4.1-flash` 及日期后缀（`-1214`、`-2026-12-14`、4～8 位连续数字）和带 `[-/]` 前缀、`@` 后缀的形式，匹配不区分大小写；`deepseek-flash` 是当前官方 API 模型名，归入同一条目。官方于 2026-12-14 将 `deepseek-flash` 升级为 `DeepSeek-V4.1-Flash-1214`，调用方式与价格不变：上下文窗口 1000000 tokens，最大输出 384000。思考模式默认开启且可关闭，`thinkingMode` 记为 `thinking`；推理档位按官方思考模式指南登记为 `low`/`high`/`max`（此前登记为 `high`/`max`，现按官方指南校准），默认 `high`；官方指南对 DeepSeek 模型统一适用（`minimal`/`medium`/`xhigh`/`ultra` 由上游映射到相邻档位），因此 `deepseek-v4-flash`、`deepseek-v4-flash-vision`、`deepseek-v4-pro` 及其兼容别名同样登记为 `low`/`high`/`max`。能力登记视觉、JSON 输出、工具调用、对话前缀续写、FIM 补全、上下文缓存与联网搜索，其中对话前缀续写与 FIM 补全为 Beta 能力，FIM 补全仅非思考模式可用。定价取官方人民币闲时单价（每百万 tokens）：输入 1 / 缓存命中 0.02 / 输出 4，北京时间工作日高峰时段（9:00-12:00、14:00-18:00，不含法定节假日）翻倍；`DeepSeek-V4.1-Flash-1214` 及其他日期快照沿用同一价格，不设阶梯。旧模型名 `deepseek-v4-flash`、`deepseek-v4-flash-vision-exp` 仍可调用，请求由 `DeepSeek-V4.1-Flash-1214` 提供服务并按 Flash 价格计费。Agent profile 新增 `deepseek-v4.1-flash*` 与字面量 `deepseek-flash`：窗口 1000000、最大输出 384000，前者推理档位为 `low`/`high`/`max`。共享优先级沿用既有 DeepSeek 分组，日期快照与不带后缀的 `deepseek-v4.1-flash` 同组并按自然降序排列，未新增优先级模式。ModelScope 一键模板仍固定映射 `deepseek-ai/DeepSeek-V4.1-Flash-1017`，未随本次升级迁移。该条目仅提供能力先验，未完成真实上游验收。

Gemini Helium 的内置能力先验覆盖官方模型 ID `gemini-helium` 及带 `[-/]` 前缀、`@` 后缀的形式，匹配不区分大小写。官方模型 ID 不带代际号；`gemini-4-helium` 是官方文档与 LiteLLM 登记的别名写法，归入同一条目，`-eap`、`-latest` 等变体不匹配。官方于 2026-12-18 正式发布，定位为接替 Gemini 4 Hydrogen 的通用模型：上下文窗口 1048576 tokens（输入、思考与输出共享），最大输出按 long decode 口径记为 1048576，默认同步输出上限为 65536。思考默认开启（`high`）并通过 `thinking_level` 调节，`thinkingMode` 与同族 Gemini 4 条目一致记为 `adaptive`；推理档位按官方思考指南登记为 `minimal`/`low`/`medium`/`high`/`xhigh`，其中 `minimal` 是 Helium 相对 Hydrogen 新增的近关闭档位。能力登记与 Hydrogen 一致：文档、视觉、音频与视频输入、工具调用、联网搜索、代码执行、结构化输出与上下文缓存；官方注明仅支持隐式缓存，不支持显式缓存。定价取官方美元单价（每百万 tokens）：输入 1.50 / 缓存命中 0.075 / 输出 7.50（含思考 tokens），不设阶梯；隐式缓存无写入价，不登记缓存写入单价。共享优先级排在 Gemini 4 Argon 之后、Gemini 4 Hydrogen 之前；Gemini 协议默认探测候选新增 `gemini-helium` 并置于首位，其余候选顺序不变。Gemini 模型沿用既有约定不单独登记 Agent profile。该条目仅提供能力先验，未完成真实上游验收。

Gemini 4 Neon 的内置能力先验覆盖官方模型 ID `gemini-4-neon` 及带 `[-/]` 前缀、`@` 后缀的形式，匹配不区分大小写；`-cyber-permissive` 等变体不匹配。官方于 2026-11-18 正式发布，仅付费档可用，定位为介于 Carbon 深度推理与 Hydrogen 快速执行之间的前沿推理模型：上下文窗口 1048576 tokens（输入、思考与输出共享），最大输出按 long decode 口径记为 1048576，默认同步输出上限为 65536。思考默认开启（`high`）并通过 `thinking_level` 调节，`thinkingMode` 记为 `adaptive`；推理档位按官方思考指南登记为 `low`/`medium`/`high`/`xhigh`，不支持 `minimal`。能力登记与 Hydrogen、Helium 一致。定价取官方美元单价（每百万 tokens）：输入 3 / 缓存命中 0.15 / 输出 15（含思考 tokens），不设阶梯，不登记缓存写入单价。共享优先级排在 Gemini 4 Carbon 之后、Gemini 4 Argon 之前，与官方模型页的排序一致；Gemini 协议默认探测候选在 Gemini 4 组末尾（`gemini-4-carbon` 之后）新增 `gemini-4-neon`，首选候选不变。该条目仅提供能力先验，未完成真实上游验收。

Gemini 4 Argon 自 2026-12-15 起被官方弃用，请求改由 Gemini 4 Carbon 承接并按 Carbon 价格计费，新项目无法调用。因此 `gemini-4-argon` 已从 Gemini 协议默认探测候选（后端常量与 Web/Desktop 占位列表）移除，避免对已弃用模型发起探测请求；注册表条目、能力先验、定价与共享优先级保持不变，已配置该模型名的渠道仍按原条目解析。Gemini 4 Hydrogen 的缓存命中单价按官方模型页与定价页更正为 0.075 美元/百万 tokens（仅隐式缓存），输入 1.50 / 输出 7.50 不变。

Gemini 协议默认探测候选按官方弃用页（2026-12-19 核对）同步剔除已下架模型：`gemini-3-pro-preview` 已于 2026-03-09 停服；`gemini-3.5-flash` 已从 AI Studio 下架，端点不再独立提供模型而是自动路由到 `gemini-3.6-flash`，探测结果与已在列表中的 `gemini-3.6-flash` 重复。两者从后端常量与 Web/Desktop 占位列表移除，注册表条目保持不变。`gemini-3.1-flash-lite` 已公布最早停服日期 2027-05-07，当前仍可调用，暂保留在候选中，到期后再移除。Gemini 兼容诊断与渠道发现的工具/视觉单模型探测在未指定模型时的默认值、发现流程的最终兜底候选，以及添加渠道的目标模型示例文案，同步从 `gemini-3.5-flash` 改为 `gemini-3.6-flash`。停服或下架模型的注册表条目（能力先验、定价、优先级）一律保留，以便历史渠道与日志继续解析计费；模型映射的源模型预设也保留旧模型名，便于把客户端仍在请求的旧名映射到新模型。

OpenAI 于 2026-12-23（太平洋时间 10:00 起，即北京时间 12-24 凌晨）在 ChatGPT 侧退役 GPT-5.6 Sol 与 GPT-5.6 Terra：`gpt-5.6-sol` 从「聊天」、「工作」与 Codex 移除，`gpt-5.6-terra` 从「工作」与 Codex 退场；`gpt-5.6-luna` 在「工作」与 Codex 继续提供，Daybreak Blue 用户与工作区保留对 Sol、Terra 的既有访问，启用 UAE 推理驻留的工作区暂留 Terra（2026-12-30 按 OpenAI 模型发布说明核对）。OpenAI API 不受这轮调整影响，发布说明未公布 API 侧的退役日期；但部分第三方 API 提供商的模型列表与 Codex 保持一致，已同期下架这两个模型（2026-12-30 维护者观察，未逐一核实）。因此 `gpt-5.6-sol` 从 Chat/Responses 协议默认探测候选（后端常量与 Web/Desktop 占位列表）移除，避免对已下架的上游发起探测请求；移除后 Sol 系列由已在候选中的 `gpt-6.2-sol` 覆盖，不再补入 `gpt-5.6-luna`，`codex-auto-review` 仍在候选末位；`gpt-5.6-terra` 不在默认探测候选中，无需调整。按上述约定，两者的注册表条目（Amazon Bedrock GPT-5.6 的能力先验与定价）、共享优先级模式、Agent profile 与 Codex 源模型候选均保持不变：OpenAI API 与 Bedrock 渠道仍可调用这两个模型名并按原条目解析，客户端仍在请求的旧名仍可通过源模型候选映射到新模型。

Claude Opus 5.6 与 Claude Sonnet 5.6 的内置能力先验分别覆盖 `claude-opus-5-6`、`claude-sonnet-5-6` 及点号写法（`claude-opus-5.6`）、日期形式后缀（`-YYYYMMDD`、`-YYYY-MM-DD`）和带 `[-/]` 前缀、`@` 后缀的形式，匹配不区分大小写；`-thinking` 等其他后缀不匹配。两者由官方于 2026-12-21 正式发布：上下文窗口 1000000 tokens，最大输出 128000；思考始终开启且不可关闭（仅接受 `adaptive`；Sonnet 5.6 的 `disabled` 与 `between_tools` 在任意档位均返回 400），因此 `thinkingMode` 记为 `adaptive_always_on`；推理档位为 `low`/`medium`/`high`/`xhigh`/`max`，官方默认 `medium`（Sonnet 5.5 的默认为 `high`）。能力登记与 5.5 系列一致：文档、推理、视觉、工具调用与联网搜索。定价取 Anthropic 官方美元单价（每百万 tokens）：Opus 5.6 输入 4 / 缓存命中 0.20 / 输出 20，Sonnet 5.6 输入 2 / 缓存命中 0.10 / 输出 10，不设阶梯；缓存写入价沿用 Claude 条目的约定不单独登记，费用估算按输入价的通用倍率推导（5 分钟 1.25 倍、1 小时 2 倍，与官方 5 / 8 及 2.50 / 4 一致）。Agent profile 窗口 1000000、最大输出 128000，推理档位同上。共享优先级中两条精确模式分别排在各自家族通用模式（`opus-5`、`sonnet-5`）之前，仍遵循 Fable > Mythos > Opus > Sonnet > Haiku 的家族顺序。无版本号的短别名默认指向同系列最新版本：`opus` 别名的窗口与输出上限不变，`sonnet` 别名的最大输出由 64000 更正为 128000；`haiku` 别名此前遗留 Haiku 4.5 的 200000 / 64000，一并按 Haiku 5.5 更正为窗口 1000000、最大输出 128000（该别名只存在于 Agent profile，上游能力表不含裸 `haiku` 模式）。Messages 协议默认探测候选（后端常量与 Web/Desktop 占位列表）同步加入两款新模型，各自排在同家族 5.5 之前：`claude-fable-5-2`、`claude-opus-5-6`、`claude-opus-5-5`、`claude-sonnet-5-6`、`claude-sonnet-5-5`、`claude-haiku-5-5`；5.5 候选保留，以兼容尚未上架 5.6 的中转渠道。该条目仅提供能力先验，未完成真实上游验收。

Claude Sonnet 5.5 对 `thinking.type=disabled` 返回 400；官方允许通过 `thinking.type=between_tools` 关闭前置思考，且 effort 不高于 `high`。因此注册表将其 `thinkingMode` 记为 `adaptive_between_tools`：常规探测与 effort 映射仍用 adaptive，显式 `off/none` 映射用 `between_tools` + `low`。此模式用于请求构造，不表示可完全关闭工具调用后的思考。

## 4. 渠道发现与连通性测试

### 瞬态渠道发现

`POST /api/channel-discovery` 仅支持 `messages`、`responses`、`chat`、`gemini`。请求至少包含合法 serviceType、一个 Base URL 和一个 Key，可选 `channelKind`、`targetClients`、代理、TLS、自定义头及当前映射。

运行顺序为：读取 `/models`（失败时使用内置探测候选并给 warning）→ 选择少量 strong/primary/fast 候选 → 实测协议 → 推荐目标渠道 → 生成映射和 reasoning 建议 → 兼容、工具、视觉及 thinking 探测 → 返回证据。

- 推荐只使用实测成功模型。Responses/Chat 的 Codex 源模型候选由共享列表维护，包含 `astra`、`sol`、`terra`、`luna`、`codex-auto-review` 等稳定别名及当前 GPT-5.6/GPT-6 精确模型 ID；Web 与 Desktop 使用同一列表。候选仅用于补全，允许手动输入其他源模型名；已配置模型从候选中隐藏以避免重复，提交相同源模型时更新现有映射。
- 发现结果不生成 `supportedModels` 白名单，避免把有限探测结果变成长期流量限制；应用时清除旧推荐白名单的当前行为必须保持。
- 结果区位于新增/编辑表单的模型重定向区域，展示推荐入口、模型数、成功协议、映射、reasoning、兼容项、能力证据和 warning。
- 编辑已保存渠道时仍使用当前草稿，不回读旧 channelId 配置。应用推荐不自动保存，也不注册调度器或改变熔断状态。
- Copilot 使用模型级端点路由做文本探测；未实际测试的工具、视觉、thinking 保持未知，不自动开启兼容改写。

### 模型连通性测试

- 管理端点为 `capability-snapshot`、`capability-test`、任务查询/取消和单模型重试；只适用于四类文本渠道。
- 可测目标协议、自定义模型、超时和 RPM；默认单模型超时 30 秒，默认 RPM 30、上限 60。未指定协议时覆盖四文本协议。
- Messages 探测按实际模型的 `thinkingMode` 决定思考参数：`adaptive`、`adaptive_only`、`adaptive_always_on`、`adaptive_between_tools` 默认发送 `thinking: {"type":"adaptive"}`，并在能力登记支持时通过 `output_config.effort` 指定档位；默认优先 `low`，未登记 `low` 时省略 effort、使用模型默认值。探测固定验证 adaptive 请求形状，不以 `enabled` + `thinking.effort` 代替；其余 `thinking` 模式沿用启用 thinking 的既有规则，未知和非 adaptive 模型保持原行为。显式 `reasoningEffort=off/none` 时，`adaptive_between_tools` 使用 `thinking: {"type":"between_tools"}` + `output_config.effort=low`；其他非 always-on adaptive 模式在登记支持 `low` 时用 `disabled` + `low`；`adaptive_always_on` 不发送不支持的 `disabled`，而保留 `adaptive`。原生 `messages`、`messages->messages` 与 Copilot 的 Messages 入口共用同一构造；Chat/Responses/Gemini 探测体不变。
- Claude 代理路径的渠道 `ReasoningMapping` 对 adaptive 模型使用 `thinking: {"type":"adaptive"}` + `output_config.effort`，保留 `output_config` 的其他字段；非 adaptive 模型维持原映射格式。渠道能力条目未声明 `thinkingMode`（含只填模型名的空条目）时，非 `off/none` 映射的思考模式依次按实际模型、请求模型从内置注册表继承，与没有该条目时一致，避免空条目使 adaptive 请求被改写成缺少 `budget_tokens` 的 `enabled`；该继承只影响思考参数形状，不改变条目的上下文、输出上限与定价解析，实际模型已在注册表登记时不再回退到请求模型。映射到 `off/none` 时，未声明模式的条目仍发送 `disabled`；`adaptive_between_tools` 用 `between_tools` + `low`，其他可关闭的 adaptive 模型用 `disabled` + `low`；`adaptive_always_on` 保留 `adaptive`，并在能力登记支持时把 effort 降到 `low`，避免将不可关闭误作高档位默认思考。兼容诊断的 thinking 与历史 thinking-block 探测也按模型能力生成 adaptive 请求；未知模型继续使用既有 enabled + budget_tokens 探测。
- 任务状态为 queued/running/completed/failed/cancelled；模型另有 idle/queued/running/success/failed/skipped，整体 outcome 区分 success/partial/failed/cancelled。
- 支持缓存命中、复用运行中任务、恢复已取消任务和复用上次成功结果；`force` 跳过缓存。测试记录实际映射模型、延迟、流式支持和真实错误。
- 原生协议测试也必须先按渠道 `ModelMapping` 将用户选择的模型解析为实际上游模型再发送请求；结果保留用户选择的模型名，并在发生映射时填写 `actualModel`。同一实际模型的不同源别名仍分别回报各自结果；在已结束的虚拟协议任务上单独测试尚未包含的源别名时，该别名同样写入 `actualModel` 与最终状态。
- 任务绑定创建时的渠道 UID；已有渠道接替原下标时不能查询、取消或重测旧任务。单模型重测原子地认领终态任务及执行上下文，同时发起的第二次重测返回 409；取消会停止实际执行的主任务或单模型重测，已取消的执行不能回写成功或被重复认领。
- Job 与快照是进程内状态，重启后不得宣称仍保留完整任务；测试日志标记 `capability_test`，不进入默认业务模型分布。

## 5. 状态、异常与兼容边界

- 渠道保存必须先完成协议、URL、Key、模型规则、能力、超时和限速校验；写盘失败不得发布半更新的内存配置。
- 六协议删除在同一写锁内准备候选配置。Messages、Responses、Chat、Gemini 同时移除已启用的子代理策略中对该渠道的引用。保存失败返回 500，已发布的渠道列表、UID、策略和失败 Key 冷却记录均保留，渠道日志与指标也保留。恢复写入后可使用原索引和同一 `expectedChannelUid` 重试。保存成功后发布候选配置，按各协议原有规则清理失败 Key、独占日志和指标。
- 六协议重复提交 Key 更新时，在通过渠道身份、快照及字段校验后，若归一化结果与已保存的配置等价，则跳过写盘和备份，并返回无需重置指标。
- `/models` 不可用时，发现可以降级到内置候选，但必须显示来源和 warning；协议全部失败时不得生成可应用的自动推荐。
- 上游 `/models` 响应按以下顺序识别：OpenAI 兼容 `data[].id`；Codex 模型目录 `models[].slug`（如智谱 `/api/v1/models`）；Gemini `models[].name`（去掉 `models/` 前缀）。六协议的管理端按 Key 拉取模型时统一返回 OpenAI 兼容 `{"object":"list","data":[...]}`。`/v1/models` 聚合与渠道发现也识别上述三种格式。
- 部分上游出错时仍返回 HTTP 2xx，把错误放在 body 中（如 `{"code":1000,"msg":"...","success":false}`）。若 2xx 响应无法识别为模型列表，管理端按失败处理并返回 502，错误信息依次取上游的 `msg`、`message`、`error.message` 或字符串 `error`，不得作为成功透传给前端。Messages 遇到这种情况会继续尝试下一个候选 URL。
- 鉴权或额度失败应停止不必要的大量探测；部分兼容测试超时保留其他结果并标记 inconclusive/未知。
- 无 Key 的连通性测试返回明确失败任务，不伪造兼容协议；取消只影响当前任务，运行中任务不得被重复执行。
- 模型注册表只提供能力先验和默认候选，真实可用性由请求验证；注册表源 JSON 变更后通过生成脚本同步 Go、Web、Desktop，不手改生成物。
- 旧 `stripCodexClientTools` 等字段仅按迁移兼容逻辑读取；新协议策略激活后不得再被旧写入静默覆盖。已退役的渠道级 `subagentModel` 加载时忽略并告警，写入时静默忽略。
- `rateLimitWindowMinutes` 是保留的 JSON 字段名，当前值按秒解释；`rateLimitBurst` 已废弃，不再作为现行突发配置契约。
- Images/Vectors 没有 capability-test/snapshot 路由；Embedding 兼容性必须通过元数据和真实向量调用验证，不能用文本测试推断。

## 6. 验收标准

| 场景                         | 必须结果                                                                                                                                                                                            |
| ---------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 精确、包含、同名和未命中映射 | 精确优先；最长包含及字典序稳定；单次不递归，结果与实际出站模型一致。                                                                                                                                |
| 白名单包含/排除              | 空列表放行，排除优先，分隔输入和通配符按校验规则执行。                                                                                                                                              |
| 能力覆盖与未知模型           | 渠道/全局/内置/default/unknown 顺序正确；上下文不足时无候选；输出上限超出的渠道排在最后并在发送前下调。                                                                                             |
| 渠道 UID 生命周期            | 新建/复制分配新 UID；改名、重排、换 Key 不变；删除后历史身份仍可读。                                                                                                                                |
| 删除写盘失败与重试           | 六协议写盘失败后仍可读取原渠道及其状态；恢复写入后用相同 UID 删除成功，重放返回 409，接替原索引的渠道及其状态保留。                                                                                 |
| 写接口渠道身份               | 更新、状态、促销、恢复、Key 增删/暂停/恢复、映射与排序携带身份；下标位置 UID 不符时返回 409 且不写配置。                                                                                            |
| 编辑保留默认能力             | 不改 `defaultCapability`/`allowUnknownContext` 直接保存，原值保留；新建仍写表单默认值。                                                                                                             |
| 编辑 Key 列表三方合并        | 打开后被自动拉黑的 Key 保存后仍留在禁用列表；用户新增的 Key 可用、删除的 Key 移除；不带基线的旧调用保持整表提交。                                                                                   |
| Key 配置重放                 | 含多个非活跃 Key 时，重复提交相同配置或仅重发活跃 Key 列表，配置文件和备份列表均保持不变。                                                                                                          |
| 发现不持久化                 | `/models` 失败可降级；推荐只用成功模型；不写配置、不生成白名单、不改变熔断。                                                                                                                        |
| 非标准 `/models` 响应        | Codex `models[].slug` 与 Gemini `models[].name` 转换为 `data[].id`；2xx 错误体返回 502 并携带上游错误文本，前端显示该文本而非脚本异常。                                                             |
| 表单应用推荐                 | 新建和编辑都使用当前草稿；应用后只更新草稿，保存失败不发布部分配置。                                                                                                                                |
| 连通性任务                   | 自定义/配置模型、取消、重试、缓存和复用状态正确；日志与默认业务统计隔离。                                                                                                                           |
| 连通性测试思考参数           | adaptive 系模型的默认 Messages 探测为 `thinking.type=adaptive` + 登记支持时的 effort；显式 `off/none` 按模型可关闭性处理；`thinking` 模式与其余模型行为不变。                                       |
| 安全检查专用重定向           | 单渠道、多渠道和候选链下，安全检查均使用 `claude-auto-review` 的模型与思考强度；同模型普通请求、会话命名和未配置的渠道不变；配置文件不被改写。 |
| Claude adaptive 代理请求     | 渠道 effort 映射落到 `output_config.effort`；`adaptive_between_tools` 的 off 映射用 `between_tools`，`adaptive_always_on` 的 off 映射保持 adaptive 并尽量降到 low；兼容诊断探测使用 adaptive 格式。渠道条目未声明 `thinkingMode` 时，非 off 映射与无条目时形状一致。 |
| Images/Vectors 边界          | 不出现文本渠道的模型连通性测试入口；Embedding 元数据非法时拒绝保存。                                                                                                                                |

Web/Desktop 还需验证长模型名、加载、空态、部分失败、无 Key、保存冲突和窄屏操作； mock 探测通过不等于真实上游验收，真实账号结果应单独记录。

## 7. 实现与测试索引

- 配置字段：`backend-go/internal/config/config.go`（`sitePricing` 仅经内部 `UpstreamUpdate.SitePricing` 写入；`rechargeRate` 校验与清除见 `key_group_multiplier.go` 的 `validateChannelRates`/`EffectiveRechargeRate`；两者回归见 `site_pricing_update_test.go`）；渠道倍率迁移与回归见 `key_group_multiplier.go`、`key_group_multiplier_test.go`。费用报表用本地 SQLite 验证，尚未使用托管站点真实账号验证。
- 删除身份校验见 `backend-go/internal/config/channel_uid.go` 和六协议的 `Remove*Upstream` 方法。候选渠道列表由 `config_utils.go` 的 `withClonedChannelLists` 隔离。写锁与旧 UID 保存回归见 `channel_uid_test.go`，六协议 HTTP 删除、写入失败和重试回归见 `internal/handlers/channel_delete_uid_test.go`。
- 其余写接口的身份校验共用 `channel_identity.go` 的 `checkChannelIdentity`/`checkChannelIdentities`，HTTP 层由 `channeladmin/identity.go` 的 `RejectChannelUIDConflict` 统一转成 409；回归见 `channeladmin/identity_test.go`、`config_channel_orchestration_test.go` 与 `config_channel_update_test.go`。编辑提交语义见 Web `frontend/src/utils/channelPayload.ts` 与 Desktop `desktop/frontend/src/utils/channel-payload.ts`（默认能力只提交改动、携带 `baseApiKeys`），回归见两端的 `channelPayload.test.ts`/`channel-payload.test.ts`；Desktop 此前编辑保存始终提交空默认能力，会清掉渠道默认能力，已一并修正；Key 列表三方合并由 `config_utils.go` 的 `applyAPIKeysUpdate` 实现，六协议回归见 `config_channel_update_test.go` 的 `TestChannelUpdateAPIKeysMergeKeepsDisabled`。仅做自动化验证，未在真实界面目测。
- 映射与白名单：`config_utils.go`及对应测试。
- 安全检查专用重定向：`config/auto_review_mapping.go`、`handlers/common/auto_review_mapping.go`；回归见 `config/auto_review_mapping_test.go` 与 `handlers/messages/auto_review_mapping_test.go`；源模型候选见 `shared/model-mapping.ts`。已用独立实例加真实本地模型核对单渠道、多渠道的非流式与流式出站请求；未用真实 Claude Code 自动模式验收，两端界面未目测。
- 输出上限：超限渠道降为低优先级候选见 `scheduler/select.go` 的 `appendCandidate(ch, outputOverflow)`；发送前下调见 `handlers/common/upstream_failover.go` 与 `clampMaxTokensInBody`，回归见 `body_clamp_test.go`。
- Key 配置排序由 `config.go` 的 `normalizeAPIKeyConfigs` 统一处理，六协议保存与重放回归见 `config_channel_update_test.go`。
- 能力与 Embedding：`model_registry.go`、`embedding_capability.go`。
- 渠道发现：`channel_discovery.go`、`channel_discovery_test.go`。
- `/models` 响应归一化：`internal/handlers/common/models_list.go` 及其测试，由六协议的 `GetChannelModels`、`messages/models.go` 的 `parseModelsResponseForKind` 和 `channel_discovery.go` 的 `parseDiscoveryModels` 复用；Web 兜底位于 `useTargetModelFetch.ts`。
- 连通性测试与 Claude 兼容性诊断：`capability_test_request.go` 的 `capabilityProbeThinkingFields` 按模型 `thinkingMode` 生成探测参数，回归见 `capability_probe_thinking_test.go`；兼容性诊断请求构造见 `compat_diagnose_handler.go` 与 `compat_diagnose_handler_test.go`。adaptive 思考格式仅做本地自动化验证（含 mock 上游），未对 Anthropic 真实上游验收；MiniMax M4 / M3.1 Flash 的 Anthropic 兼容端点是否接受 `output_config.effort` 同样未验证。
- Claude 代理请求的 thinking / output_config 映射见 `providers/claude.go`，入口回归见 `providers/request_context_test.go`；非 adaptive 模型与历史调用格式保持原行为；渠道条目未声明 `thinkingMode` 时的继承由 `resolveClaudeThinkingCapability` 处理。
- Web 表单与结果：`EditChannelModal.vue`、`CapabilityTestDialog.vue`及组件测试。
- 分组与倍率界面：Web `edit-channel/GroupMultiplierField.vue`、`channel-orchestration/ChannelGroupMultiplierChip.vue`、`utils/groupMultiplier.ts`，按分组建渠道见 `SiteAccountBindingSection.vue` 的 `copy` 模式及其测试；旧版限制列表见 Web `edit-channel/LegacyGroupModelRestrictions.vue`、Desktop `channel-edit/LegacyGroupModelRestrictions.vue`，重新接入保留排除规则见 `siteaccess/provision.go` 的 `withLocalExclusionRules` 及 `TestProvisionProtocol_ReprovisionKeepsLocalExclusionRules`；Desktop `channel-edit/GroupMultiplierField.vue`、`console/ChannelCard.vue`、`utils/group-multiplier.ts`。充值汇率输入与站点参考价同在两端的 `GroupMultiplierField.vue`，Web 回归见 `GroupMultiplierField.test.ts` 与 `channelPayload.test.ts`；两端均未在真实界面目测。Web 编辑弹窗已在本地开发服务器目测基础信息与支持的模型提示，Desktop 仅做类型检查与单元测试，未在桌面壳中目测。
- Desktop 对应实现：`desktop/frontend/src/components/`中的渠道编辑、发现和连通性组件。
- 一键模板源：`shared/channel-presets/claude-messages.json`、`shared/channel-presets/codex-responses.json`、`shared/channel-presets/openai-chat.json`；生成物由 `scripts/generate-channel-presets.mjs` 同步到 Web、Desktop 与 Desktop Go。
- 模板回归测试：`useEditChannelPresets.test.ts`、`useChannelEditPresets.test.ts`、`desktop/internal/channelpreset/preset_test.go`、`desktop/internal/channelpreset/tiered_roles_test.go`、`desktop/internal/channelpreset/glm_compat_test.go`；本次仅做本地生成与自动化检查，未执行各厂商真实上游请求验收。MiniMax 搭配依据为官方模型搭配指南与模型调用文档，M4/M3.1 Flash 的真实协议兼容性仍需账号实测；其他厂商的模型目录和推理参数兼容性也需在对应账号与套餐下分别验证。
