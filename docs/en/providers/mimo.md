# Xiaomi MiMo Setup

## Get API Key

MiMo offers two access methods with different credentials:

### Token Plan (Recommended)

1. Visit the [Xiaomi MiMo Platform](https://platform.xiaomimimo.com/)
2. Choose and subscribe to a plan on the [Plan Management](https://platform.xiaomimimo.com/console/plan-manage) page
3. Get your credentials from the [Plan Management](https://platform.xiaomimimo.com/console/plan-manage) page:
   - **API Key**: format `tp-xxxxx`
   - **Base URL**: depends on the cluster and protocol you choose (see below)

### Pay-as-you-go Balance

1. Visit the [Xiaomi MiMo Platform](https://platform.xiaomimimo.com/)
2. Top up on the [Balance](https://platform.xiaomimimo.com/console/balance) page
3. Create an API Key on the [API Keys](https://platform.xiaomimimo.com/console/api-keys) page

## Add Channel in CCX

Pick the Base URL that matches your access method.

### Token Plan

Base URLs are grouped by cluster and protocol. The [Plan Management](https://platform.xiaomimimo.com/console/plan-manage) page is authoritative.

#### OpenAI-compatible

| Cluster   | Base URL                                   |
| --------- | ------------------------------------------ |
| China     | `https://token-plan-cn.xiaomimimo.com/v1`  |
| Singapore | `https://token-plan-sgp.xiaomimimo.com/v1` |
| Europe    | `https://token-plan-ams.xiaomimimo.com/v1` |

#### Anthropic-compatible

| Cluster   | Base URL                                          |
| --------- | ------------------------------------------------- |
| China     | `https://token-plan-cn.xiaomimimo.com/anthropic`  |
| Singapore | `https://token-plan-sgp.xiaomimimo.com/anthropic` |
| Europe    | `https://token-plan-ams.xiaomimimo.com/anthropic` |

::: tip
For Claude Code CLI, use the Anthropic-compatible endpoint with service type `claude`.
:::

### Pay-as-you-go Balance

| Field        | Value                                                                                        |
| ------------ | -------------------------------------------------------------------------------------------- |
| Service Type | `openai`                                                                                     |
| Base URL     | `https://api.xiaomimimo.com/v1`                                                              |
| API Keys     | The key you created on the [API Keys](https://platform.xiaomimimo.com/console/api-keys) page |

### Steps (Token Plan, OpenAI protocol, China cluster)

1. Go to CCX admin console, select **Chat** endpoint
2. Click "Add Channel"
3. Fill in:
   - **Name**: `MiMo`
   - **Service Type**: `OpenAI Chat`
   - **Base URL**: `https://token-plan-cn.xiaomimimo.com/v1`
   - **API Keys**: your `tp-xxxxx` plan key
4. Save

### Supported Models (Optional)

```
mimo-v2.6-pro
mimo-v2.6-flash
mimo-v2.6-pro-ultraspeed
```

### Model Mapping (Optional)

```json
{
  "mimo-pro": "mimo-v2.6-pro",
  "mimo-flash": "mimo-v2.6-flash"
}
```

## Available Models

| Model                      | Description                                                                        |
| -------------------------- | ---------------------------------------------------------------------------------- |
| `mimo-v2.6-pro`            | Flagship reasoning model, trillion parameters, omnimodal, 1M context / 128K output |
| `mimo-v2.6-flash`          | Efficient omnimodal reasoning model for high-frequency, large-scale workloads      |
| `mimo-v2.6-pro-ultraspeed` | High-speed edition of V2.6-Pro; custom service, contact Xiaomi to enable           |

::: warning
`mimo-v2.5-pro` and `mimo-v2.5` were retired on 2026-10-21 10:00 (UTC+8) and their model names no longer work. Channels still using them must switch to the V2.6 series. See the [official model list](https://mimo.mi.com/docs/zh-CN/quick-start/summary/model).
:::

## Notes

- MiMo is a reasoning model and returns its thinking via the `reasoning_content` field

### Vision

All V2.6 models (`mimo-v2.6-pro`, `mimo-v2.6-flash`, `mimo-v2.6-pro-ultraspeed`) support omnimodal input. Image requests work directly; no "No-vision models" or "Vision fallback model" configuration is needed.

If a channel migrated from V2.5 still keeps the `mimo-v2.5-pro` vision restriction or the `mimo-v2.5` vision fallback, clear them when editing the channel.

### Reasoning Content Passback

MiMo requires the `reasoning_content` produced during thinking to be sent back to the API; otherwise it returns HTTP 400.

**Required:** enable "Passback Reasoning Content" (`PassbackReasoningContent`) when editing the channel.

Once enabled, CCX handles:

- **Request side:** injects placeholders into assistant messages that lack a `thinking` block, satisfying MiMo's passback requirement
- **Response side:** converts upstream `reasoning_content` into Claude-native `thinking` content blocks so downstream clients parse it normally

::: warning
Without this switch, reasoning requests that include conversation history will fail with HTTP 400.
:::

### Recommended Model Mapping

The one-click template maps Claude model names across two tiers:

| Request Model | Redirect To       | Reasoning Effort |
| ------------- | ----------------- | ---------------- |
| `fable`       | `mimo-v2.6-pro`   | `max`            |
| `opus`        | `mimo-v2.6-pro`   | `high`           |
| `sonnet`      | `mimo-v2.6-flash` | `high`           |
| `haiku`       | `mimo-v2.6-flash` | `medium`         |
