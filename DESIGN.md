---
name: Baton Design System
tokens_source: packages/ui/styles/tokens.css
primitives_source: packages/ui/index.ts
surfaces:
  canvas: var(--color-canvas)
  chrome: var(--color-chrome)
  surface: var(--color-surface)
  surface_subtle: var(--color-surface-subtle)
ink:
  primary: var(--color-ink)
  muted: var(--color-muted)
borders:
  divider: var(--color-divider)
  strong: var(--color-border-strong)
  control: var(--color-control-border)
status_pairs:
  info: [var(--color-info-surface), var(--color-info-ink)]
  success: [var(--color-success-surface), var(--color-success-ink)]
  warning: [var(--color-warning-surface), var(--color-warning-ink)]
  danger: [var(--color-danger-surface), var(--color-danger-ink)]
  accent: [var(--color-accent-surface), var(--color-accent-ink)]
type_scale:
  dense: 0.6875rem
  caption: 0.75rem
  control: 0.8125rem
  body: 0.875rem
  heading: 1.0625rem
  title: 1.375rem
radii:
  control: 0.4375rem
  panel: 0.625rem
shadows:
  card: var(--shadow-card)
  popover: var(--shadow-popover)
motion:
  ease_out_quart: var(--ease-out-quart)
  ease_out_expo: var(--ease-out-expo)
  ease_sheet: var(--ease-sheet)
  duration_micro: var(--duration-micro)
  duration_overlay: var(--duration-overlay)
  duration_sheet: var(--duration-sheet)
---

# 界面与设计规范

改界面、样式或 `packages/ui` 组件前先读这份文档。这里只写 lint 拦不住的视觉与交互契约；色值真源在 `packages/ui/styles/tokens.css`，通用原语在 `packages/ui/index.ts`。

## 视觉基调与反例

- **冷静、高密度的协作工作台**：界面重心让位于任务状态、运行上下文、代码差异与讨论内容。留白用于区分信息层级，不靠装饰填满版面。
- **明确不做**：
  - 不做大面积彩色渐变背景、霓虹发光描边、毛玻璃主画布或“AI 紫光/星芒”氛围点缀；智能体在线与运行态统一用克制的 `StatusDot` 和语义 `Badge` 表达。
  - 不做“卡片套卡片”（在带边框的 `bg-surface` 容器内再套一层带边框和阴影的子卡片）；内部区块优先用间距、`border-t border-divider` 或无描边的 `bg-surface-subtle` 划分。
  - 不做抢夺注意力的常驻循环动画；只有正在连接、正在执行或等待响应的真实进行态才使用脉冲提示。

## 语义表面与色彩层级

- **四层底色按深度递进**：
  - `bg-canvas`：工作区主画布底色与分组外围底布。
  - `bg-chrome`：侧边栏、抽屉等持久导航框架。
  - `bg-surface`：表格、列表面板、模态弹窗、下拉菜单与输入控件主表面。
  - `bg-surface-subtle`：次级信息块、代码与日志区域、键盘快捷键标签及列表行悬停态。
- **文本与分隔**：主文本用 `text-ink`，次要说明与元数据用 `text-muted`；常规分割线用 `border-divider`，控件描边与悬停强调边框用 `border-control-border` / `border-border-strong`。
- **主动作与语义状态**：
  - 页面同一主视区内通常只保留一个 `Button variant="primary"`（`bg-action text-on-action`），其余并列操作用 `secondary` 或 `ghost`，不可逆破坏操作用 `danger`。
  - 状态背景与前景成对使用 `*-surface` 与 `*-ink`（`info`、`success`、`warning`、`danger`、`accent`）；单点指示与趋势图使用 `online`、`error`、`chart`。
- **明暗双主题零补丁切换**：`tokens.css` 同时定义了亮色、`:root[data-theme="dark"]` 与系统深色变量。业务代码直接使用语义 token，不写 Tailwind 裸色板类名（如 `bg-zinc-*`、`text-sky-*`，由 `baton/no-raw-tailwind-palette` 检查拦截），也不在常规组件上叠加 `dark:bg-*` / `dark:text-*` 覆盖。仅二维码底板、HTML 预览沙箱白底、彩色协作光标反白字与色板微描边等物理颜色场景允许使用 `white` / `black`。

## 排版、圆角与阴影

- **六档语义字号**：
  - `text-dense`（11px）：时间轴刻度、紧凑内联徽标。
  - `text-caption`（12px）：辅助标签、表头、次级按钮（`size="sm"`）。
  - `text-control`（13px）：默认按钮、输入框、侧栏导航与高密度列表行主文。
  - `text-body`（14px）：任务描述、文档正文、评论与对话消息阅读区。
  - `text-heading`（17px）：模态框标题与主区块标题。
  - `text-title`（22px）：详情页与一级页面主标题。
  - 新增字号 token 不得与颜色 token 同名（避免 `text-*` 被 Tailwind 解析成颜色，由 `scripts/style-tokens.test.mjs` 检查）。
- **等宽与对齐数字**：任务编号（如 `BAT-42`）、Git 分支与提交号、命令行片段、运行耗时、计数、令牌用量和费用一律加 `font-mono` 或 `tabular-nums`，保证列表纵列对齐且实时刷新不跳动。
- **圆角与阴影收敛**：交互控件与行内代码统一 `rounded-control`（7px），卡片、弹窗、菜单面板与日志框统一 `rounded-panel`（10px），胶囊徽标与状态点用 `rounded-full`。阴影只用 `shadow-(--shadow-card)`（静态面板）和 `shadow-(--shadow-popover)`（浮层与弹窗），模态背景统一 `backdrop:bg-scrim backdrop:backdrop-blur-[2px]`。

## 容器选型与交互无障碍

- **先查 `packages/ui` 再写界面**：按钮、图标按钮、输入框、字段包装、菜单、组合框、标签页、表格、徽标、状态点、空状态、确认框、抽屉均直接复用 `@baton/ui`，不在 `packages/views` 复制样式拼装平行控件。
- **浮层与容器边界**：
  - 单字段属性（状态、优先级、负责人、文件夹）优先用行内菜单或 `Combobox` 直接修改，不弹整页表单。
  - 聚焦短表单与危险确认用 `Dialog` / `ConfirmDialog`；带侧栏分区的复杂设置或运行详情用 `PanelDialog`；窄屏导航与文档侧边检视面板用 `Drawer`。
  - 原生 `<dialog>` 根节点上不加 `transform`、`translate`、`scale`、`rotate`、`filter` 或 `contain`，保证内部 `fixed` 浮层仍以视口定位；滚动条只出现在 `DialogBody` 内。
- **键盘流与可访问性硬约束**：
  - 禁用态按钮保持可命中（`disabled:cursor-not-allowed disabled:opacity-50`，不加 `pointer-events-none`），方便指针反馈与自动化定位。
  - 纯图标控件（`IconButton`）必须带明确的 `aria-label`；自定义列表与组合面板保留清晰的角色（`dialog`、`listbox`、`option`、`region`、`tablist`）并支持 `Escape` 关闭后焦点归位。
  - 保留全局 `:focus-visible` 的 `outline-action` 焦点环（滚动容器内预留 `p-1` 防止裁切），位移动画与脉冲效果补齐 `motion-reduce:transition-none` / `motion-reduce:animate-none`。
- **统一状态动效语言**：
  - 全站只使用 `tokens.css` 定义的三条减速曲线与三档时长：微交互与按压回弹（`--duration-micro` 120ms + `--ease-out-quart`）、菜单/组合框/气泡入场（`--duration-overlay` 150ms + `--ease-out-expo`，锚定触发方向 `transform-origin`）、抽屉/侧滑面板/滑动指示器/开关滑块（`--duration-sheet` 220ms + `--ease-sheet`）。
  - 优先驱动合成层属性（`transform`、`translate`、`scale`、`opacity`），使用 Tailwind v4 独立变换类时在 `transition-[...]` 中显式包含 `translate` / `scale`，禁用 `transition-all`；拖拽与跟手操作期间不叠加过渡延迟；快速查询与懒加载提示延迟 150ms 渐显以避免单帧闪烁。

## 窄分屏与响应式约束

- 界面需同时适配 13 寸笔记本左右分屏（`768px–1100px`）与移动端窄视口（`<768px`）：
  - 页面顶栏、过滤栏与弹窗底栏使用 `flex-wrap` 配合标题侧 `min-w-0 truncate`，禁止右侧次要按钮把主标题挤成逐字换行或撑破横向视口。
  - 看板多列与多字段数据表保持可读的最小列宽，在局部容器内 `overflow-x-auto` 横向滚动，不把所有列硬压在同一屏内。
  - 多栏面板在窄屏自动降级（如 `PanelDialog` 在 `max-md:` 下铺满视口，主侧栏切换为 `Drawer`）。
