# frontend 模块文档

[← 根目录](../CLAUDE.md)

## 模块职责

Vue 3 + Vuetify 3 Web 管理界面：渠道配置、模型连通性测试、模型列表查询、拖拽排序、监控面板、主题切换。

## 启动命令

```bash
bun run dev       # 开发服务器
bun run build     # 生产构建
bun run preview   # 预览构建
```

## 核心组件

| 组件                       | 职责                                                                         |
| -------------------------- | ---------------------------------------------------------------------------- |
| `App.vue`                  | 根组件，认证、布局、主题、模型连通性测试入口                                 |
| `ChannelOrchestration.vue` | 渠道编排主界面                                                               |
| `AddChannelModal.vue`      | 快速添加渠道对话框                                                           |
| `EditChannelModal.vue`     | 渠道编辑对话框（模型映射、高级选项、模型过滤等，分区组件在 `edit-channel/`） |
| `CapabilityTestDialog.vue` | 渠道模型连通性测试结果对话框（代码标识沿用 capability）                      |

## API 服务

`src/services/api.ts` 封装后端交互，涵盖：

- 渠道 CRUD、排序、状态切换
- 单渠道模型列表查询
- 渠道模型连通性测试
- Dashboard / 指标 / 历史数据查询
- 认证相关请求头管理

## 主题配置

编辑 `src/plugins/vuetify.ts` 中的 `lightTheme` 和 `darkTheme`。

## Vuetify 组件系统

项目使用 **按需导入** 方案，手动注册使用的 Vuetify 组件和指令，显著减小打包体积（首屏 JS 减少约 60%）。

**配置文件**: `src/plugins/vuetify.ts`

**新增组件步骤**:

1. 从 `vuetify/components/V<Component>` 添加导入
2. 在 `createVuetify({ components: { ... } })` 中注册

```typescript
// 1. 导入
import { VBadge } from 'vuetify/components/VBadge'

// 2. 注册
export default createVuetify({
  components: {
    // ... 现有组件
    VBadge // 新增
  }
  // ...
})
```

**常见组件路径**:

- 布局: `VApp`, `VMain`, `VContainer`, `VRow`, `VCol` 等
- 表单: `VTextField`, `VSelect`, `VSwitch`, `VBtn` 等
- 反馈: `VAlert`, `VSnackbar`, `VDialog`, `VTooltip` 等

**注意**: 如果模板中使用了未注册的组件，运行时会报 `Unknown custom element` 错误。

## 图标系统

项目使用 **SVG 按需导入** 方案，从 `@mdi/js` 导入单个图标 path，而非完整字体文件，显著减小打包体积。

**配置文件**: `src/plugins/vuetify.ts`

模板里的 `mdi-xxx` 不会自动加载：每个新图标都要从 `@mdi/js` 导入（驼峰命名），并在 `iconMap` 中添加映射（kebab-case）。漏注册的图标会走 `src/plugins/vuetify.ts` 的未找到分支，显示占位文本。`bun run dev` / `bun run build` 会先运行 `scripts/check-icons.js`，缺导入或缺映射会直接报错；单独检查用 `bun run check:icons`。

```typescript
// 1. 导入
import { mdiNewIcon } from '@mdi/js'

// 2. 映射
const iconMap = {
  'new-icon': mdiNewIcon
}
```

**使用方式**: 模板中使用 `mdi-xxx` 格式

```vue
<v-icon>mdi-new-icon</v-icon>
```

**图标查找**: https://pictogrammers.com/library/mdi/

## 依赖与安全检查

前端以 Bun 为主包管理器，`bun.lock` 是依赖锁文件的权威来源。不要为了运行 `npm audit` 重新生成 `package-lock.json`，否则会引入重复锁文件并可能产生误报。

```bash
bun install                                      # 安装依赖并触发 Socket 安全扫描器
bun audit --registry=https://registry.npmjs.org # 使用 npm 官方 registry 执行漏洞审计
```

说明：如果本地 registry 指向 `npmmirror`，直接运行 `bun audit` 可能因镜像源不支持 audit 接口而返回 404；审计时显式指定 npm 官方 registry。

`pnpm install` 可作为兼容性验证，但新增或升级依赖优先使用 `bun add` / `bun update`。

## 构建产物

生产构建输出到 `dist/`，会被嵌入到 Go 后端二进制文件中（`embed.FS`）。
