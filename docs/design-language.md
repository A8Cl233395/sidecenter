# SideCenter Deck 设计语言与规范（v2）

适用范围：`web/src/**` 与 `plugins/*/web/**`。
共享原语位于 [web/src/ui/index.tsx](../web/src/ui/index.tsx)，令牌与基础样式位于 [web/src/styles.css](../web/src/styles.css)，自动化校验位于 [web/scripts/check-design.ts](../web/scripts/check-design.ts)。

---

## 1. 六条设计原则

1. **一臂可读**：桌边 50–80cm 侧向扫读。最小字号 `11px`；主读数 ≥ `20px`；正文与次要文字在 OLED 烧屏保护（`brightness(0.78)`）下仍保持可读对比度。
2. **一触即达**：一个表面只承载一个主操作；点击区域 ≥ `44×44px`；次级操作放在独立分区并用分割线隔开。
3. **状态三重编码**：所有状态同时使用 **颜色 + 形状 + 文字/图标** 表达。
4. **颜色有专职**：强调色（`--accent`）专用于当前焦点/进行中/主操作；信号色（`--ok`/`--warn`/`--danger`）专用于状态；数据类别色（`--data-*`）专用于图表和指标标签。
5. **几何运动**：零圆角（`border-radius: 0 !important`）；动效仅使用位移（`translate`）、擦除（`wipe`）、滑轨（`track`），时长限定 3 档。
6. **暗场友好**：适合深夜与 OLED 屏幕，保持低亮度暗底；按下反馈统一纯平切换 `--press`（主按钮 `--accent-press`）。

---

## 2. 设计令牌（Tokens）

插件 CSS 仅写布局，颜色与字号全部引用 `:root` 令牌（最小字号 `11px`）。

### 2.1 颜色

| 分类 | 令牌 | Dark Modern | OLED | 用途 |
| :-- | :-- | :-- | :-- | :-- |
| 表面 | `--bg` | `#1f1f1f` | `#000000` | 主画布 |
| | `--panel` | `#181818` | `#000000` | 侧栏、底栏、卡片底 |
| | `--raised` | `#2a2d2e` | `#0f0f0f` | 激活行、选中项、抬升层 |
| | `--sunken` | `#141414` | `#000000` | 嵌入区（输入框、歌词舞台、AI 输出区） |
| | `--press` | `#37373d` | `#1c1c1c` | 统一按下态 |
| | `--danger-surface` | `#24191b` | `#000000` | 录制/回放专用底色 |
| | `--scrim-drawer` / `--scrim-modal` | `rgba(0,0,0,0.5)` / `0.6` | 同左 | 抽屉 / 通知全屏遮罩 |
| 线条 | `--line` | `#2b2b2b` | `#1f1f1f` | `bg`/`panel` 上的分割线 |
| | `--line-strong` | `#454545` | `#3c3c3c` | 控件描边、`raised` 上的分割线 |
| 文字 | `--text-strong` | `#ffffff` | `#ffffff` | 主读数、标题 |
| | `--text` | `#cccccc` | `#cccccc` | 正文 |
| | `--text-muted` | `#9d9d9d` | `#9d9d9d` | 次要信息、说明、未激活歌词 |
| | `--text-faint` | `#6e7681` | `#6e7681` | 装饰性符号（分隔符、箭头） |
| | `--text-disabled` | `#5a5a5a` | `#5a5a5a` | 禁用态 |
| 强调 | `--accent` / `--accent-press` | `#0078d4` / `#026ec1` | 同左 | 填充：主按钮、选中块、进度条 |
| | `--on-accent` | `#ffffff` | `#ffffff` | `--accent` 填充上的文字 |
| | `--accent-text` | `#4daafc` | `#4daafc` | 强调色作**文字或细线**时必须使用此令牌 |
| 信号 | `--ok` / `--warn` / `--danger` | `#3fb950` / `#cca700` / `#f14c4c` | 同左 | 状态填充、色条、LED |
| | `--danger-text` | `#ff6b6b` | `#ff6b6b` | 红色文字（尤其在 `--raised` 上） |
| | `--on-signal` | `#0b0b0b` | `#0b0b0b` | `--ok`/`--warn`/`--danger` 填充上的文字 |
| 数据 | `--data-fps` / `--data-cpu` / `--data-gpu` / `--data-ram` | `#4fc1ff` / `#d7ba7d` / `#73c991` / `#c586c0` | 同左 | 性能图表与指标标签专用 |

### 2.2 字体与字号阶梯

- `--sans`：所有人读文字（标题、正文、状态词、按钮、中文）。
- `--mono`：仅用于数字读数、短代码（`shortCode`、`Kicker`）、单位、快捷键。
- 字重仅使用 `400 / 600 / 700`。
- 大写标签字间距 `--ls-cap: 0.06em`，大号数字字间距 `--ls-num: -0.02em`；中文保持默认字间距与常规字形（`normal`）；变化数字统一加 `font-variant-numeric: tabular-nums`。

| 令牌 | 大小 | 行高 | 用途 |
| :-- | :-- | :-- | :-- |
| `--fs-cap` | `11px` | `14px` | 大写标签、kicker、右栏紧凑读数（**下限**） |
| `--fs-sm` | `12px` | `16px` | 次要信息、时间戳、副行、徽章 |
| `--fs-body` | `14px` | `20px` | 正文、列表主行、按钮 |
| `--fs-title` | `16px` | `22px` | 卡片标题、空状态标题、歌词 |
| `--fs-h` | `20px` | `26px` | 视图主标题、右栏 tile 主读数 |
| `--fs-notify-title` | `clamp(18px, 3vw, 24px)` | `1.3` | 通知弹窗标题 |
| `--fs-notify-body` | `clamp(14px, 2.2vw, 17px)` | `1.45` | 通知弹窗正文 |
| `--fs-num-m` | `clamp(28px, 4vw, 40px)` | `1` | 指标格读数 |
| `--fs-num-l` | `clamp(44px, 8vw, 96px)` | `0.95` | 网格时钟等大读数 |
| `--fs-display` | `clamp(56px, 14vw, 132px)` | `0.95` | 桌面时钟主读数 |

### 2.3 间距、尺寸、动效与层级

- 间距：`--sp-1: 4px` / `--sp-2: 8px` / `--sp-3: 12px` / `--sp-4: 16px` / `--sp-5: 24px`。
- 尺寸：`--hit: 44px`（触控最小点击区）、`--ctl-h: 40px` / `--ctl-h-sm: 32px`（紧凑按钮/分段器/输入框的视觉高度）、`--stripe: 3px`、`--focus: 2px`、`--led: 8px`。
- 动效：`--dur-press: 80ms` / `--dur-state: 160ms` / `--dur-view: 240ms`，缓动 `--ease-slide: cubic-bezier(0.2, 0.9, 0.2, 1)`，并在 `prefers-reduced-motion: reduce` 下归零。显式允许的过渡例外：`Toggle` 轨道色（`background`/`border-color`）、底栏折叠（`grid-template-rows`）、以及实时倒计时条（如 OpenCode TTL `500ms` 步进）。
- 层级：`--z-modal-backdrop: 38` → `--z-modal: 39` → `--z-drawer-backdrop: 40` → `--z-drawer: 41`。所有浮层挂在 `.sc-viewport` 下、`.sc-deck` 之外。

---

## 3. 五档状态语义（`Tone`）

| `Tone` | 颜色 | LED 形状 | 含义 | 标准用词 |
| :-- | :-- | :-- | :-- | :-- |
| `live` | `--accent` | ■ 实心 | 进行中、当前焦点 | 运行中 / 播放中 |
| `ok` | `--ok` | ■ 实心 | 正常连接、成功、说话中 | 已连接 / 完成 / 已保存 / 说话中 |
| `attn` | `--warn` | ◩ 对角半填 | 需要关注/等待处理、重连中 | 待处理 / 重连中 / 已中断 |
| `bad` | `--danger` | ■ 实心 | 失败、或已静音/禁言 | 失败 / 已闭麦 / 已闭听筒 |
| `idle` | `--text-muted` | □ 空心 | 空闲、离线、未运行（正常态） | 空闲 / PC 离线 / 未运行 |

> **关键约束**：离线、未运行与空闲统一归类为 `idle`。

---

## 4. 交互规范

1. **单一主操作**：控制型 tile（如 OOPZ 闭麦/闭听筒）全格用于按键；导航走左栏或整块可点的读数型 tile。卡片内部需要次级按钮（如折叠）时，放在独立分区并用分割线隔开。
2. **三阶段反馈（`useAction`）**：
   - 按下（`:active`）：纯平切换 `--press`（主按钮 `--accent-press`）。
   - 处理中（> 150ms）：底边 `2px` 几何滑块（`<PendingBar />`），屏蔽重复点击并保持原色。
   - 结果：开关类以 PC 回传的权威状态为准；一次性动作成功显示 `ok` 擦除 `1.2s`，任何失败显示 `bad` 擦除 `1.6s`。
3. **导航符号**：`›`（`<Icon name="chevron" />`）表示在 SideCenter 内跳转；`↗`（`<Icon name="external" />`）表示在 PC 上打开/聚焦。
4. **通知弹窗**：所有通知统一采用全屏遮罩 + 居中卡片，确保桌边扫视醒目；点击遮罩仅关闭最顶一条。
5. **危险操作二次确认**：重置默认、全部停止使用 `<ConfirmBtn>`（首次点击触发 `3s` 红色擦除确认态，再次点击执行）。
6. **中央切换提示**：单页模式下右缘显示竖条位置指示（`.sc-center-pager`）；临时视图左栏 tab 使用 `TEMP` 角标标识。

---

## 5. 共享组件（`web/src/ui/index.tsx`）

`ViewHeader`、`Kicker`、`Badge`、`Count`、`Led`、`EmptyState`、`Bar`、`Btn`、`IconBtn`、`ConfirmBtn`、`Toggle`、`Seg`、`Tile`、`Icon`、`PendingBar`、`Wipe`、`useAction`。

---

## 6. 文案规范

- **统一英文界面**：状态词、空状态说明、按钮动作、设置项与通知提示统一使用简洁英文（句子使用正常大小写）；`shortCode`、`Kicker`、品牌名与指标名（`FPS/CPU/GPU/RAM`）使用英文大写。
- 状态用名词/形容词（`Mic muted` / `Online` / `Idle`），按钮用动词（`Mute` / `Reset Default`），空状态写成“发生了什么 + 怎么做”。
- 数字与单位、斜杠紧密相连：`72°C`、`12.4/16.0GB`。
