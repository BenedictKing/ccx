# Web、Desktop 与客户端接入

> 状态：现行规格
> 代码基线：`53b79829`

## 1. 目标与范围

Web 与 Desktop 共享 CCX 管理 API，提供渠道、站点、观测和运行配置入口；Desktop 额外管理本地后端进程、环境文件和 Claude/Codex/OpenCode 配置。

- Web 是嵌入 Go 二进制的 SPA，Desktop 复用同一后端契约但不隐式复制一套调度规则。
- Desktop 的 Agent 写入必须可预览、可诊断、可恢复，并区分 CCX 代理密钥、上游 Key 和客户端已有凭证。
- 客户端通过六类公开协议接入，Base URL、路由前缀、认证头和本地 HTTPS 以实际运行实例为准。
- 页面契约覆盖正常、加载、空态、错误、未保存、冲突、离线和窄屏状态，不以成功 toast 代替服务端读回。

非目标：不在用户未确认时改写 Agent 文件，不自动重启客户端，不保证第三方客户端后续版本配置 schema 永远兼容，不把 Desktop 变成第二套独立网关。

## 2. 导航与页面契约

Web 与 Desktop 刷新同一协议的渠道列表时，通过 `channelUid` 识别渠道，双方均无 UID 时，通过名称、服务类型和测速地址列表唯一匹配，插入或重排后也只为匹配的渠道保留未满 5 分钟的本地延迟。

渠道管理视图（dashboard 与渠道列表接口）只在管理鉴权通过后返回渠道的完整 Key，用于编辑弹窗展示与 Key 列表基线合并；观测、日志、请求记录、Key 运维记录和账号接口不得返回完整 Key（分别见观测与账号规格）。改为 Key ID 引用属于后续加固，不在当前契约内。

### Web

- 认证会话更换时关闭模型连通性测试弹窗，清除源渠道与任务。复制、测试和重试只使用打开弹窗时的会话。手动刷新遇到 401 时提示重新认证；同一登录尝试的并发 401 只记一次失败，旧会话的返回不能覆盖新登录。
- 编辑期间绑定或解绑站点账号，按同一渠道 UID 更新已经保存的绑定信息，保留其他未提交的表单字段。

- `/` 重定向 `/channels/messages`；六协议使用 `/channels/{messages|responses|chat|images|vectors|gemini}`，站点接入为 `/site-onboarding`。
- 桌面顶栏平铺协议和站点入口，窄屏使用菜单；认证后提供运行诊断、语言和明暗主题控制。
- `/conversations` 仅保留到 `/channels/messages` 的兼容跳转，不再展示驾驶舱。
- 协议页顺序为全局统计/模型去向、渠道概况、普通或子代理编排；渠道编辑、日志、模型连通性测试、Key 运维和诊断使用对应对话框/侧栏。
- 渠道列表区分加载中、加载失败、空和已就绪四种状态。首次加载失败显示错误信息与“重试”，不显示空态引导，重试成功后显示列表；已有列表或空态时后台刷新失败保留当前内容并提示刷新失败，只更新系统状态，不退回加载态或错误页（与子代理面板一致）。
- 编排列表的 Key 区必须让人看出每把 Key 当前能否被调度。Dashboard `metrics[i]` 携带渠道级 `cooldownUntil` 与按 `channels[i].apiKeys` 顺序对齐的 `keyStates`（每项可含 `cooldownUntil`、非 closed 时的 `circuitState`/`nextRetryAt`；关闭自动熔断的渠道不返回熔断状态）。界面规则：
  - 主徽标显示“可调度数 / 总数”，总数包含现用、手动暂停与已拉黑 Key（按 Key 去重，重叠记录不重复计数）。可调度数从现用且未暂停的 Key 中去掉远端状态异常（`remoteStatus`）、单 Key 熔断 open、Key 或 quota group 冷却中的部分；渠道级冷却期间可调度数为 0。可调度数小于总数时显示 `可调度/总数` 并着警告色，为 0 时着错误色；全部可用时只显示总数。
  - 临时受限、手动暂停与拉黑都已反映在主徽标的分数中，不另显示计数徽标。例如 2 把 Key 中 1 把熔断或暂停时显示 `1/2`；4 把 Key 全部拉黑时显示 `0/4`。主徽标提示合并显示临时受限数量、逐把原因与截止时间，以及拉黑原因和预计恢复时间（`recoverAt`，无则“定时恢复”）。手动暂停计入主徽标分母、不计入可调度数，主徽标内不另显示暂停图标或数量，暂停数量只在提示中列出。
  - half-open 探测中、仅部分模型被限制（Key×模型、quota group×模型）的 Key 仍计入可调度数，只在主徽标提示中列出。
  - 提示只在悬停或聚焦时挂载，避免大量渠道常驻浮层。
  - Web 与 Desktop 编排使用同一套判定：主徽标、暂停、受限、拉黑的计数规则和逐把原因文案由两端共用的模块提供。Desktop 渠道卡片的主徽标沿用原位置并保留 `keys` 后缀。没有运行态数据（旧网关或尚未取到指标）、没有拉黑且没有暂停 Key 时只显示 Key 数量；标题徽标区空间不足时允许换行，不得覆盖后续指标与操作列。
- Web 与 Desktop 编排的缓存写入偏高提醒并入缓存率标签：在百分比后显示橙色感叹号，不另占一个标签；缓存率标签自身的颜色仍只由命中率决定。原因说明在悬停提示中给出，图标带“缓存写偏高”的无障碍名称。触发条件为 15 分钟窗口内请求数不少于 5、缓存写入不少于 100,000 tokens，且缓存写入 /（未命中输入 + 缓存读取）不低于 20%。
- Web 渠道编辑弹窗的 Key 列表可逐把设置 RPM 与最大并发。这是 Key 的全局限速（见调度规格），所有协议、所有渠道读取同一份：弹窗按渠道视图的 `keyRateLimits` 显示全局当前值，已设置的值以标签显示在该 Key 行；该 Key 也用于其他渠道时，编辑区列出共用的协议与渠道名。修改随渠道保存，通过 `keyRateLimits` 只提交与打开时不同的 Key 与字段，避免旧草稿覆盖别处刚做的修改；清空或填入非正整数即清除该字段。新建渠道时不显示该入口，保存后再设置。本次编辑新加入、且已在其他渠道设置过限速的 Key，打开时不显示其全局值，保存后重新打开才可见。Key 级窗口只能通过配置文件或管理 API（`keyRateLimits[].windowSeconds`）设置，响应头调速只能改配置文件；Desktop 暂不提供该入口，但运行时同样遵守全局限速。
- 未认证只显示认证入口；管理请求 401 不清空现有草稿。切换协议应取消或忽略旧请求，避免旧响应覆盖新页面。
- 编排写操作绑定点击时的协议和渠道。切换协议后，已启动的恢复、启用及促销仍按顺序写入原渠道；快速添加在创建协议读回渠道索引，按提交时的偏好置顶并促销 300 秒，或仅置底。
- 编排与 Key 管理的按下标写操作（状态、促销、恢复、排序、Key 增删/暂停/恢复/拉黑恢复/模型限制恢复、渠道更新）都携带渠道身份：`:id` 接口带查询参数 `expectedChannelUid`，排序带与 `order` 逐项对应的 `channelUids`。身份取点击时渠道对象的 `channelUid`；渠道没有 UID（旧网关）时省略参数，沿用按下标写入。服务端返回 409 且 `code=CHANNEL_IDENTITY_CONFLICT` 时，界面提示“渠道列表已变化，已刷新，请重试”（`toast.channelListChanged`）并刷新渠道列表，不显示通用失败，也不伪装成功；编辑弹窗保留草稿与表单内容。渠道编辑保存遇到该冲突时，刷新后按打开时的渠道 UID 在新列表中重新定位下标并更新弹窗持有的下标，表单与 Key 基线保持打开时的快照（Key 基线不随刷新更新，避免把别处的改动当成本次改动），再次保存写入同一 UID；只有刷新成功且 UID 已不在列表中时才关闭编辑弹窗并提示“渠道已被删除”（`toast.channelDeleted`）。其他 4xx/5xx 仍走原有通用失败提示。
- 其他管理页面对 409 按错误码给出明确提示与对应动作：`SUBAGENT_ROUTING_CONFLICT`（子代理路由保存的版本冲突）重新读取配置并提示“配置已在别处修改，已重新加载，请确认后重试”；模型连通性测试的取消与单模型重测返回 409（任务未在运行、任务仍在运行、模型不可重测，后端不带错误码，按状态码与操作识别）时给出对应提示并刷新任务状态。未知错误码的 409 走通用失败提示，不刷新列表，也不伪装成功。
- 渠道状态徽标区分熔断与探测中：指标 `circuitState=open` 显示“熔断”，`half_open` 显示“探测中”（`status.probing`），颜色与熔断、正常区分；`closed` 或没有指标时按渠道人工状态显示。
- 新增与编辑渠道共享同一个保存在途标志：提交期间保存按钮 loading 并禁用，重复点击和 Cmd/Ctrl+Enter 重复触发直接忽略，不发出第二个创建/更新请求；成功关闭弹窗后复位，失败后复位并保留草稿，可再次提交。
- 切换协议后丢弃旧页面的异步返回，包括指标、调度统计、加载状态和操作提示。切回同一协议也不能重新接受上一次访问的返回。
- Web 渠道编辑、删除确认和能力复制绑定打开时的源渠道；离开页面（含普通与子代理子页切换）即关闭并使旧操作失效。渠道编辑弹窗有未保存改动时，关闭弹窗或切换路由前先确认“放弃未保存的更改”（`toast.discardChannelDraft`）：确认后才关闭并离开，取消则留在弹窗；没有改动或已保存时直接关闭与离开。未保存检查只覆盖渠道编辑弹窗，以提交内容与打开时是否一致判断；新增渠道弹窗和其他页面不做未保存检查。保存须核对源渠道，复制使用打开时的连接配置快照；删除须在确认前后核对点击时的渠道 UID，并通过 DELETE 查询参数 `expectedChannelUid` 传递该 UID。
- Desktop 删除渠道时使用当前行的渠道 UID，并通过 DELETE 查询参数 `expectedChannelUid` 传递；索引位置与该 UID 不匹配时服务端返回冲突，不得删除替换到该位置的渠道。
- Desktop 其余按下标写操作的渠道身份按点击时的下标从当前渲染的渠道列表取得（与界面所见一致）；渠道编辑保存使用打开编辑时的渠道 UID 与 Key 列表基线，不在保存时按下标重新查找，编辑期间列表刷新不会改变保存目标。409 `CHANNEL_IDENTITY_CONFLICT` 时刷新列表并在操作错误区提示 `toast.channelListChanged`，编辑弹窗保留表单并显示该提示；编辑保存的冲突在刷新后按打开时的 UID 重新定位下标并更新弹窗持有的下标，表单与 Key 基线保持打开时的快照，只有刷新成功且 UID 已不在列表中时，才关闭弹窗并在操作错误区提示 `toast.channelDeleted`；刷新失败时显示实际错误，保持当前弹窗和草稿，不用旧列表重新定位。编辑弹窗保存在途时重复触发直接忽略。
- Desktop 控制台的渠道列表同样区分加载中、加载失败、空和已就绪：首次加载失败显示错误与“重试”，不显示空态；已有列表时后台轮询失败保留列表，只在列表上方提示刷新失败。Desktop 没有前端路由，编辑弹窗只在关闭（取消、Esc）前确认未保存改动，规则与 Web 相同。
- 单渠道和批量延迟只更新发起请求时的页面。切换协议可立即测试新页面，退出登录会丢弃在途请求的回写和已排队的刷新。删除渠道的确认弹窗跨协议失效。
- Web 测速等待本页首次 dashboard 成功载入后再发出请求。单项和批量响应返回实际被测渠道的 `channelUid`，两端都按发起时的渠道身份核对。UID 相符且唯一时可随重排或改名保留结果。接入旧网关时仅在原索引回写，批量结果还需核对原名称；此类延迟不随重排保留。成功显示毫秒数，业务失败显示本地化的探测失败标记，两种结果均在 5 分钟后失效。
- 显式注销、当前登录会话收到 401 或重新登录时清空渠道缓存并隔离刷新队列；新会话可立即刷新，旧响应（含 401）及未发出的恢复、启用、促销和快速添加后续请求随原会话失效，同一会话切换协议仍可完成原渠道的操作。
- 快速添加创建成功后，若无法唯一识别新渠道或完成排序、促销，提示渠道已创建及放置未完成，结束创建表单。用户可在编排列表继续操作。
- Web 的 TypeScript `target`/`lib` 与 Vite `build.target` 统一为 ES2022。Web 使用的排序逻辑保留复制后 `sort()`，确认对话框保留 `new Promise()`，避免引入 `toSorted()`、`Promise.withResolvers()` 或对应的 polyfill。Vite 8 的 CSS 目标映射包含 Safari/iOS 16.4；实际运行仍取决于浏览器 API（如 `AbortSignal.timeout()`）及依赖，iOS 15 未经验证。

### Desktop

- 新增、编辑、删除完成后的刷新读取写入后的目标协议状态。后台刷新不切换可见协议。快速添加按新列表执行排序和促销，创建成功但放置失败时单独提示。

侧边栏包含状态、Agent、渠道、站点/订阅、控制台和环境页；Tab 使用 `v-show` 保留内部状态和滚动位置。状态页提供服务状态、端口、运行时长、日志、Web 地址和数据目录；控制台只在可见且后端运行时轮询。

- Desktop 渠道卡片的状态显示与 Web 徽标同口径：指标 `circuitState=open` 显示“熔断”，`half_open` 显示“探测中”（`status.probing`），颜色与熔断、正常区分。
- 六协议单渠道与批量测速分别调用 `GET /api/{type}/ping/{index}` 和 `GET /api/{type}/ping`。Messages、Responses 的批量结果为数组，Chat、Gemini、Images、Vectors 返回 `{ channels }`；两端共用批量结果转换，各自负责请求与鉴权。Desktop 普通编排工具栏提供批量测速，渠道卡片提供单项测速和结果；区分未测、测速中、延迟和探测失败。未加载渠道或服务离线时不可测速；重复操作不重发，网络及鉴权失败在当前页面提示，窄屏仍可触发核心操作。
- 测速以本次协议页访问和请求发出时的渠道为准。首次 dashboard 成功前的调用等待读取渠道，同页共用正在进行的读取；已有 dashboard 时轮询不阻塞测速。结果采用与 Web 一致的 UID 校验和旧网关兼容规则。成功保留毫秒数（含 0），业务失败记录 `null` 和测速时间，未测试保持 `undefined`。切页（含离开再返回）使旧结果失效，新页可立即开始批量测速，旧请求结束不会清除新页的加载状态。
- 首次设置引导生成/保存代理密钥，完成后才能按向导进入服务与 Agent 配置。
- 渠道和站点操作使用管理密钥；打开 Web UI 或创建预设渠道需要服务时，先按 Desktop 管理器启动并报告真实错误。
- 环境页编辑的是 Desktop 数据目录下实际生效的 `.env`，不是源码 `backend-go/.env`；保存后提示重启。
- 关闭主窗口按当前托盘行为保活，退出/Shutdown 才执行管理器停止；自启动、语言和更新入口按分发版本显示。
- 托盘菜单、tooltip 和托盘操作的错误提示跟随桌面语言偏好：中文显示中文，其他语言显示英文；用户切换语言后，在下一次托盘状态轮询（约 3 秒）内刷新。
- Web 和非 Store Desktop 只提示 GitHub 正式版。先比较主、次、补丁版本号，数字相同时正式版高于预发布版（例如 `v2.11.0-rc2` 可升级到 `v2.11.0`），忽略 `+` 后的构建信息。较高版本的 RC 不提示回退。
- 更新方式按分发渠道区分：macOS 的 GitHub 安装包使用应用内更新，下载 `.zip` 资产并按 `checksums-*.txt` 校验 SHA256 后替换；Windows、Linux 的 GitHub 安装包检测到新版本时只打开 GitHub 发布页，由用户手动下载安装，不在应用内下载或执行安装器；Store/MSIX 由 Store 更新。Windows 安装器与 Linux AppImage 的应用内更新是后续功能，未立项前不得声称支持。

## 3. Desktop 服务与 Agent 配置

### 本地服务生命周期

- Start/Stop/Restart 调用 Desktop backend Manager 并带上下文超时；Restart 先停后启，任何阶段失败原样返回，不显示假运行状态。
- 状态来自 Manager 与实际后端，而非按钮乐观更新：Start 进行中，或进程已创建但 `/health` 尚未通过时，返回 `starting=true`、`running=false`；只有健康检查通过才返回 `running=true`、`starting=false`。托盘、侧栏和 Agent Apply 的“服务已启动”判断都以该结果为准。日志可从本地缓冲读取，Web URL 使用实际协议和端口。
- Stop 返回前必须清理 Manager 的进程引用，包括优雅停止超时后强杀、调用方取消两条路径；Restart 随后的 Start 不得把已退出的旧进程当作仍在运行而直接返回成功。
- 配置端口被其他进程占用时，Manager 回退到后续可用端口并写入日志，回退本身不算启动失败；全部候选端口不可用时返回列出冲突端口的错误。服务运行或启动中时，Agent 的 Apply、状态读取和预览一律使用实际监听端口（与 `Status.port`、Web URL 一致），仅服务未运行时才回退到 `.env` 的 `PORT`。
- 环境页保存 `.env` 使用同目录临时文件加 rename 的原子写入，并保留原文件权限；写入失败不留下被截断的配置文件。
- Desktop 读取 `.env` 的入口共用同一个解析函数（`desktop/internal/envfile`）：管理凭证（`ADMIN_ACCESS_KEY` / `PROXY_ACCESS_KEY`）、进程管理器读取的 `PORT`、`ENV`、TLS 相关键、`BIND_HOST`、`PROXY_ACCESS_KEY`，以及 Agent 配置使用的 `PROXY_ACCESS_KEY`、`ENABLE_HTTPS`；环境页表单按同一口径取值。同名键重复时与后端进程加载 `.env`（godotenv，`Load` 按顺序写入，后出现的覆盖先出现的）一致，取最后一项。取值为字面值：不做变量展开；`export` 前缀、键值两侧空格、成对引号与未加引号值后的空白加 `#` 注释按 dotenv 习惯处理；无法解析的行跳过，不使整个文件失效。Desktop 启动后端时把 `PORT`、`PROXY_ACCESS_KEY` 等注入子进程环境，后端的 `Load` 不覆盖已存在的环境变量，这些键因此以 Desktop 读取到的值为准。
- Desktop 调本机自签名 HTTPS 管理 API 时可使用专用本机 TLS 客户端配置，该例外不得扩散到远端上游。

### Agent 配置闭环

支持 `claude`、`codex`、`opencode`。状态包含 configured、当前/目标 BaseURL、端口匹配、需更新、配置路径、备份状态，以及 Codex config.toml/auth.json 一致性诊断。备份状态指 `hasState`（是否存在可还原的备份，即 `agent-config-state` 下对应平台的状态文件）与 `backupAt`（备份文件最后写入时间，RFC3339；没有备份时为空）。Agent 卡片显示是否有可还原备份及备份时间，“还原”按钮仅在 `hasState` 为真且不在加载中时可用。

1. 读取现有配置和用户选择的 provider/mode；CCX 模式使用实际端口与代理访问密钥，第三方模式使用该上游 Key。
2. 生成 JSON/TOML 文件级 diff，敏感字段脱敏；Codex 的 provider block、BaseURL、API Key 和 auth_mode 变化必须可见。
3. 用户确认后 Apply，保存原始值到 `agent-config-state`；Restore 预览并恢复该状态，不覆盖无关配置块。Codex 的原始值包含 `auth.json` 的 `auth_mode`，并区分“原本没有该字段”和“原本是空串”：Apply 改写 `auth_mode=apikey` 时记录原值，Restore 按原值恢复，原本没有则删除该字段，Restore 预览与实际写入一致。插件模式不改动已存在的 `auth.json`，其认证方式保持不变。旧版状态文件没有这项记录时，Restore 不改动当前 `auth_mode`（通常已是 `apikey`）并写日志，用户如需回到 ChatGPT 登录须在 Codex 中重新登录。
4. 应用后重新读取状态并提示重启对应客户端；端口变化标记 needsUpdate，不能仍显示当前配置匹配。
5. Codex 会话迁移是独立显式操作，分别报告文件迁移/跳过/失败及 SQLite 更新，不与普通 Apply 隐式捆绑。

- Claude CCX 配置写入 BaseURL、代理凭证和必要模型/onboarding 字段；Codex quick/plugin 使用 Responses 协议；OpenCode 使用 Chat 入口。
- Provider 预设创建渠道可复用本地保存的上游 Key，保存资产按 provider/plan/usage 区分；管理 API 不返回这些明文给其他页面。

## 4. 客户端接入运行逻辑

| 客户端             | CCX 接入契约                                                                                                       |
| ------------------ | ------------------------------------------------------------------------------------------------------------------ |
| Claude Code        | Base URL 指向实际 CCX 地址，使用 `/v1/messages`；客户端 Key 是 `PROXY_ACCESS_KEY`，模型经 Messages 渠道映射。      |
| Codex CLI/App      | 使用 Responses provider 和 `/v1/responses`；WebSocket/compact/续聊由对应渠道能力决定，不把 Chat 地址当 Responses。 |
| OpenCode           | 使用 OpenAI 兼容 `/v1/chat/completions`；模型和 provider 配置与 Chat 渠道一致。                                    |
| 其他 OpenAI 客户端 | 按能力选择 Chat、Images 或 Embeddings；生成/编辑/变体是不同 Images 路径。                                          |
| Gemini 客户端      | 使用 `/v1beta/models/{model}:action` 和当前支持的代理鉴权头，模型可经 Gemini 渠道映射。                            |

- 路由前缀插在协议路径前，例如 `/{routePrefix}/v1/responses`；客户端配置必须保留完整前缀。
- 本机服务不可达时先检查实际监听、BIND_HOST、端口、HTTP/HTTPS 和证书，再检查 Key；Windows/WSL/Docker 的 localhost 可能需要宿主机地址。
- 模型显示、上下文用量或 token 价格是客户端与网关两侧信息，CCX 的渠道能力只影响选路，不会自动改写客户端本地预算。
- 客户端切换模型或发送探测请求时，网关按专门探针规则处理，不能因空响应误判整个渠道不可用。
- 上游 401/403 与 CCX 401 必须分开排查：前者是渠道 Key，后者是代理/管理访问密钥。

## 5. 状态、异常与兼容边界

- Web/Desktop 对同一配置保存必须处理 401、409、400、网络失败和响应乱序；保存失败保留草稿，过期响应不得覆盖新协议或新编辑。
- 渠道列表的加载失败与空列表分别呈现：首次加载失败显示错误与重试，不显示空态引导；后台刷新失败保留已加载的列表或空态。
- Web 协议页的 dashboard 读取途中页面访问发生变化（首次路由就绪、切换协议、离开再返回）时，旧结果作废并立即为当前页面补读一次，不等下一轮轮询；注销后不补读。
- 页面后台轮询不得覆盖 dirty 表单；全局统计收起、Tab 不可见或服务停止时停止对应刷新。
- 本地二进制缺失、端口占用、启动超时和进程退出应显示 Manager 错误与日志入口，不能仅无限 loading。
- Agent 配置 JSON/TOML 损坏、路径不可写或备份失败时停止写入并报告文件；部分多文件写入不得伪装全部恢复成功。
- Codex 配置与 auth_mode 不一致时显示 diagnosticCode/message，不通过反复 Apply 掩盖第三方工具或手工修改造成的冲突。
- 自签名证书只用于本机明确场景；Store 与 GitHub 更新渠道不同，不能向 Store 用户展示 GitHub 自动替换流程。
- 桌面和 Web 的协议字段、状态文案、i18n、图标注册同步；长名称、200% 缩放、窄屏和键盘路径不能阻断保存、排序或关闭对话框。
- 真实客户端、原生 Wails 和签名安装包验收分别记录；浏览器组件测试不证明文件写入、托盘、更新和客户端重启已验证。

## 6. 验收标准

| 场景                        | 必须结果                                                                                                                                           |
| --------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| Web 导航与认证              | 六协议、站点、诊断可用；旧 conversations 跳转；401 不清草稿，窄屏菜单可操作。                                                                      |
| 配置并发与轮询              | 慢保存、失败、过期响应和后台刷新不覆盖 dirty 草稿或新协议；新增重复提交只发一次请求；渠道身份 409 显示“已刷新，请重试”并刷新列表。                 |
| 渠道列表加载状态            | 首次加载失败显示错误与重试且不显示空态；重试成功显示列表；后台刷新失败不清空已加载的列表。读取途中路由就绪或离开再返回时立即补读，不等下一轮轮询。 |
| 编辑未保存与保存冲突        | 编辑弹窗有未保存改动时关闭或切换路由需确认，无改动直接离开；保存遇 409 后弹窗按 UID 重新定位并保留表单，可再次保存；渠道已被删除时关闭弹窗并提示。 |
| Key 级限速编辑              | 编辑弹窗逐把设置 RPM/最大并发后保存，读回一致；同一 Key 在其他协议的渠道编辑中显示相同值并标出共用渠道；清空后删除对应字段；未改动的 Key 不提交。  |
| 其他 409                    | 子代理路由冲突重新加载并提示；模型连通性测试 409 按操作提示并刷新状态；未知 409 走通用失败。                                                       |
| 熔断探测中                  | `half_open` 渠道显示“探测中”，与“熔断”“正常”区分。                                                                                                 |
| Agent 备份状态              | 有备份时显示备份时间且“还原”可用；无备份时“还原”禁用。                                                                                             |
| Desktop `.env` 重复键       | 同名键重复时各读取入口与后端进程取值一致（最后一项）。                                                                                             |
| Desktop 服务生命周期        | 启动/停止/重启状态真实，端口和日志正确，错误不无限 loading；健康检查通过前显示启动中，端口回退后 Agent 指向实际端口。                              |
| Agent preview/apply/restore | diff 脱敏且包含 auth_mode/provider 变化，状态读回准确，原配置可恢复；Codex 还原恢复原 auth_mode，旧版状态不误改。                                  |
| Codex 一致性与迁移          | config/auth 冲突可见，文件和 SQLite 结果分别报告，不隐式迁移。                                                                                     |
| 客户端端到端                | Claude/Codex/OpenCode 分别到达 Messages/Responses/Chat，密钥、模型和 BaseURL 正确。                                                                |
| 更新与分发                  | GitHub/Store 入口不混用；RC 能发现同号正式版，预发布版不作为更新目标；哈希校验失败停止，签名安装包另行验收。                                       |
| 可访问性                    | 长名称、空态、窄屏、200% 缩放和键盘可完成核心流程。                                                                                                |

组件测试之外，至少在隔离数据目录完成一次真实管理闭环和本地假客户端请求；涉及用户 Agent 文件的验收只使用临时 HOME/配置副本。

## 7. 实现与测试索引

- Web 的 401 反馈、模型连通性测试会话边界及绑定草稿回归见 `web-session.test.ts`、`useChannelDialogIdentity.test.ts` 和 `CapabilityTestDialog.test.ts`。渠道写接口身份参数与 409 提示、编辑的 Key 基线与默认能力提交、新增防重复提交的回归见 `useChannelDialogIdentity.test.ts`、`ChannelOrchestration.test.ts`、`useDisabledApiKeys.test.ts` 和 `channelPayload.test.ts`；前端 API 层实现在 `services/api.ts` 的 `withChannelIdentity` 与 `isChannelIdentityConflict`，保存在途标志在 `useAppController.ts` 的 `isSavingChannel`。Desktop 对应实现在 `utils/channel-type-api.ts` 的 `withChannelIdentity`/`reorderBody`、`composables/useConsoleChannels.ts` 的 `withConflictRefresh`、`composables/useAdminApi.ts` 的 `isChannelIdentityConflict`，回归见 `useConsoleChannels.test.ts`（写接口身份、编辑用打开时 UID、409 刷新）、`useChannelEditDialog.test.ts`（防重复提交、编辑基线）、`ChannelManager.test.ts`（促销区分暂停与熔断）和 `channel-payload.test.ts`。上述用例均为组件/单元测试；隔离 Web 实例的渠道编辑验收另见下文。六协议测速 UID 见 `backend-go/internal/handlers/channel_ping_uid_test.go`；客户端在途重排见 `ChannelOrchestration.test.ts` 和 Desktop `useConsoleChannels.test.ts`。后者也覆盖写后读取与快添放置失败。极小倍率的两端格式化共用 `shared/group-multiplier.ts`。

- Web 导航与控制器：`frontend/src/App.vue`、`router/index.ts`、`composables/useAppController.ts`。
- 渠道弹窗的路由失效、删除 UID 与复制快照回归见 `frontend/src/composables/useChannelDialogIdentity.test.ts`。
- Web 页面：`ChannelsView.vue`、`SiteOnboardingView.vue`及组件测试。
- Web 与 Desktop 编排 Key 状态：后端 `scheduler/key_runtime_state.go`（`KeyRuntimeStates`、`ChannelCooldownUntil`）经 `handlers/channel_metrics_handler.go` 的 `GetChannelDashboard` 下发；可调度判定与提示文案选择在两端共用的 `shared/channel-key-status.ts`（`channelKeySchedulability`、`keyIssueMessage`、`disabledKeyRecoverMessage`），Web 经 `frontend/src/utils/channelApiKeys.ts`、Desktop 经 `desktop/frontend/src/utils/channelKeyStatus.ts` 重导出；展示分别为 `frontend/src/components/channel-orchestration/ChannelKeyStatus.vue` 与 `desktop/frontend/src/components/console/ChannelKeyStatus.vue`。回归为 `frontend/src/utils/channelApiKeys.test.ts`、两端各自的 `ChannelKeyStatus.test.ts` 与 `scheduler/key_runtime_state_test.go`。Desktop 另用真实 `ChannelCard` 临时页在 1180/960 宽度下目测了拉黑计数、标题徽标换行和拉黑提示，未在 Wails 壳中验证；Web 在本地合并候选的真实浏览器中验证了可调度与拉黑计数、周期用量上限提示及预计恢复时间，刷新失败仍保留原有计数。
- Web 渠道列表四态：`frontend/src/stores/channel.ts` 的 `currentLoadState`/`currentLoadError` 与 `frontend/src/views/ChannelsView.vue`；首次失败、重试成功、后台刷新失败与读取途中路由就绪后的补读回归见 `frontend/src/views/ChannelsView.test.ts`。
- Web Key 全局限速编辑：`frontend/src/components/edit-channel/ApiKeyManagementSection.vue`（行标签、共用渠道、编辑区），草稿与差异在 `frontend/src/utils/channelApiKeys.ts` 的 `setKeyRateLimit`/`keyRateLimitUpdates`，提交在 `channelPayload.ts` 的 `buildChannelPayload`（以 `useEditChannelModal.ts` 打开时的 `baselineKeyRateLimits` 为基线）；回归见 `ApiKeyManagementSection.test.ts`、`channelApiKeys.test.ts`、`channelPayload.test.ts` 与 `useEditChannelDraft.test.ts`（未保存检测与只提交改动项）。
- Web 编辑未保存与冲突重定位：未保存确认在 `frontend/src/composables/useEditChannelModal.ts` 的 `hasUnsavedChanges`/`handleCancel` 和路由守卫，回归见 `useEditChannelDraft.test.ts`；编辑 409 重定位与删除提示在 `useAppController.ts` 的 `saveChannel`，回归见 `useChannelDialogIdentity.test.ts`。
- Web 浏览器验收（新构建的网关、隔离数据目录）：观察首次读取失败与恢复后的空列表；有渠道时刷新失败仍保留列表；取消放弃保留草稿；并发插入渠道导致旧下标返回 409 后，保留草稿并重试写入原 UID，新渠道保持不变。
- Web 其他 409：子代理冲突识别在 `SubagentRoutingPanel.vue`，模型连通性测试取消与重测映射在 `useCapabilityTestManager.ts`；回归见 `SubagentRoutingPanel.test.ts` 与 `useChannelDialogIdentity.test.ts`。
- 缓存写入偏高提醒：Web 为 `ChannelOrchestration.vue` 的 `shouldShowCacheWriteWarning`，Desktop 为 `ChannelCard.vue` 的 `cacheWriteWarning`；回归见 `ChannelOrchestration.test.ts` 与 `ChannelCard.test.ts`。
- Web 熔断探测中徽标：`ChannelStatusBadge.vue`，回归见 `ChannelStatusBadge.test.ts`。
- Web 趋势时区：`frontend/src/services/api.ts` 的 `browserTimeZone`/`historyQuery`，六协议全局统计、渠道与 Key 历史请求回归见 `api-history-timezone.test.ts`。趋势时区尚未在真实浏览器中验证。
- Web 编排并发：`frontend/src/components/ChannelOrchestration.vue`、`frontend/src/stores/channel.ts`；切换协议的回归用例见 `frontend/src/components/ChannelOrchestration.test.ts`。
- Web 运行基线：`frontend/tsconfig.json`、`frontend/vite.config.ts`。
- Desktop 页面：`desktop/frontend/src/App.vue`、`components/layout/Sidebar.vue`。
- Desktop 测速：`ChannelManager.vue`、`ChannelCard.vue`、`useConsoleChannels.ts`、`utils/channel-type-api.ts`、`shared/channel-ping.ts`。六协议传输和延迟响应回归见 `desktop/frontend/src/composables/useConsoleChannels.test.ts`。浏览器 600 px 隔离预览验证了单卡成功与探测失败状态，原生 Wails 验收另计。
- Desktop 控制台的加载状态、冲突重定位与刷新失败回归见 `ConsoleTab.test.ts`、`useConsoleChannels.test.ts` 和 `useChannelEditDialog.test.ts`；模型连通性测试与子代理 409 各有对应的组件或单元回归。原生 Wails 窗口尚未验收。
- Desktop 服务桥：`desktop/app.go`、`internal/backend/` 的 Manager 实现。
- Desktop 托盘文案：`desktop/tray_text.go`（`trayTextFor`）与 `app.go` 的 `currentUILocale`，回归见 `tray_text_test.go`；原生托盘的实际显示尚未在真机验收。
- 更新检查：`frontend/src/services/version.ts`、`desktop/release_check.go`，回归见 `version.test.ts`、`release_check_test.go`。
- Agent 配置：`configservice/service.go`、`preview.go`、`claude.go`、`codex.go`、`opencode.go`及测试。备份时间和还原按钮状态见 `backup_state_test.go`、`AgentCard.test.ts`，类型同步至 Wails 生成绑定。
- Provider 预设：`desktop/internal/channelpreset/`和 `desktop/app.go` 的创建流程。
- 客户端接入详细步骤：[`guide/clients/`](../guide/clients/)与 [`guide/desktop/`](../guide/desktop/)，行为冲突以本规格和代码为准。
