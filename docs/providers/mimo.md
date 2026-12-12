# 小米 MiMo 配置指南

## 获取 API Key

MiMo 提供两种访问方式，凭证获取路径不同：

### 订阅套餐（推荐）

1. 访问 [小米 MiMo 平台](https://platform.xiaomimimo.com/)
2. 在 [套餐管理](https://platform.xiaomimimo.com/console/plan-manage) 页面选择并订阅套餐
3. 前往 [订阅管理](https://platform.xiaomimimo.com/console/plan-manage) 页面获取凭证：
   - **API Key**：格式为 `tp-xxxxx`
   - **Base URL**：根据你选择的集群和协议类型（见下方）

### 账号余额

1. 访问 [小米 MiMo 平台](https://platform.xiaomimimo.com/)
2. 在 [余额页面](https://platform.xiaomimimo.com/console/balance) 充值
3. 在 [API Keys](https://platform.xiaomimimo.com/console/api-keys) 页面创建 API Key

## 在 CCX 中添加渠道

根据你的访问方式选择对应的 Base URL。

### 订阅套餐

Base URL 按集群和协议分类，以 [订阅管理](https://platform.xiaomimimo.com/console/plan-manage) 页面展示为准：

#### OpenAI 兼容协议

| 集群   | Base URL                                   |
| ------ | ------------------------------------------ |
| 中国   | `https://token-plan-cn.xiaomimimo.com/v1`  |
| 新加坡 | `https://token-plan-sgp.xiaomimimo.com/v1` |
| 欧洲   | `https://token-plan-ams.xiaomimimo.com/v1` |

#### Anthropic 兼容协议

| 集群   | Base URL                                          |
| ------ | ------------------------------------------------- |
| 中国   | `https://token-plan-cn.xiaomimimo.com/anthropic`  |
| 新加坡 | `https://token-plan-sgp.xiaomimimo.com/anthropic` |
| 欧洲   | `https://token-plan-ams.xiaomimimo.com/anthropic` |

::: tip
使用 Claude Code CLI 时，可选择 Anthropic 兼容协议端点，服务类型选 `claude`。
:::

### 账号余额

| 字段     | 值                                                                               |
| -------- | -------------------------------------------------------------------------------- |
| 服务类型 | `openai`                                                                         |
| Base URL | `https://api.xiaomimimo.com/v1`                                                  |
| API Keys | 你在 [API Keys](https://platform.xiaomimimo.com/console/api-keys) 页面创建的 Key |

### 配置步骤（以订阅套餐 OpenAI 协议中国集群为例）

1. 进入 CCX 管理界面，选择 **Chat** 入口
2. 点击「添加渠道」
3. 填写以下信息：
   - **名称**：`MiMo`
   - **服务类型**：选择 `OpenAI Chat`
   - **Base URL**：`https://token-plan-cn.xiaomimimo.com/v1`
   - **API Keys**：粘贴你的 `tp-xxxxx` 订阅 Key
4. 点击保存

### 模型白名单（可选）

```
mimo-v2.6-pro
mimo-v2.6-flash
mimo-v2.6-pro-ultraspeed
```

### 模型映射（可选）

```json
{
  "mimo-pro": "mimo-v2.6-pro",
  "mimo-flash": "mimo-v2.6-flash"
}
```

## 可用模型

| 模型                       | 说明                                                      |
| -------------------------- | --------------------------------------------------------- |
| `mimo-v2.6-pro`            | 旗舰推理模型，万亿参数，全模态理解，1M 上下文 / 128K 输出 |
| `mimo-v2.6-flash`          | 高效推理模型，全模态理解，适合高频调用与规模化任务        |
| `mimo-v2.6-pro-ultraspeed` | V2.6-Pro 高速版，定制服务，需联系官方开通                 |

::: warning
`mimo-v2.5-pro`、`mimo-v2.5` 已于 2026-10-21 10:00（UTC+8）正式下线，原模型名称失效。仍在使用旧模型名的渠道需改为 V2.6 系列，详见[官方模型列表](https://mimo.mi.com/docs/zh-CN/quick-start/summary/model)。
:::

## 注意事项

- MiMo 是推理模型，支持 `reasoning_content` 字段返回思考过程

### 视觉支持

MiMo V2.6 全系（`mimo-v2.6-pro`、`mimo-v2.6-flash`、`mimo-v2.6-pro-ultraspeed`）均支持全模态理解，图片请求可直接处理，无需配置「不支持视觉的模型」或「视觉回退模型」。

从 V2.5 迁移的渠道如果仍保留 `mimo-v2.5-pro` 的视觉限制或 `mimo-v2.5` 视觉回退，请在编辑渠道时一并清除。

### 回传思考内容

MiMo 作为推理模型，思考过程中产生的 `reasoning_content` 需要回传给 API，否则会返回 HTTP 400 错误。

**必须启用：** 编辑渠道时打开「回传思考内容」开关（`PassbackReasoningContent`）。

启用后 CCX 会自动处理：

- **请求方向：** 为缺少 `thinking` 块的 assistant 消息注入占位符，满足 MiMo 的回传要求
- **响应方向：** 将上游返回的 `reasoning_content` 转换为 Claude 原生的 `thinking` 内容块，下游客户端可正常解析

::: warning
不开启此开关会导致包含历史对话的推理请求失败（HTTP 400）。
:::

### 推荐的模型映射

一键模板按强弱两层映射 Claude 模型名：

| 请求模型 | 重定向到          | 推理档位 |
| -------- | ----------------- | -------- |
| `fable`  | `mimo-v2.6-pro`   | `max`    |
| `opus`   | `mimo-v2.6-pro`   | `high`   |
| `sonnet` | `mimo-v2.6-flash` | `high`   |
| `haiku`  | `mimo-v2.6-flash` | `medium` |
