# SideCenter

面向桌边副屏设备（旧手机、平板等）的三端协同控制台框架：**PC Agent（Windows） + Hub Server（Linux/Windows） + Web Display（React/TS）**。

核心设计理念：
- **PC 端极致轻量、实现干净**：PC Agent 常驻游戏/工作主机，优先直调系统原生 API / 自带 DLL（零 CGO、零重型依赖），无显示端在线时彻底休眠（零轮询、零发包）；外部接口请求、缓存和复杂加工尽量放到 Hub 服务端或 Web 端处理。
- **单人内网极简架构**：单 PC 连接、零冗余握手、可选 Token 鉴权。
- **三端一体编译期插件**：每个功能一个独立目录 `plugins/<id>/`，包含 `pc/`、`server/`、`web/` 中任意子集，构建期由 `cmd/plugingen` 自动生成注册表并编入对应端，主程序零改动。
- **桌边仪器级 Web UI**：四区全屏锁定（左栏切换 / 中间主视图 / 右栏快捷块 / 底栏常驻条）、全直角（零圆角）、平移/抽屉动效（零淡入淡出）、VS Code Dark Modern 配色 + OLED 纯黑模式 + OLED 防烧屏 + 全面屏安全区适配，支持网页端点击切换与拖拽排序。
- **想要什么自己加**：框架已经搭好了，想要什么功能直接向自己的 Agent 许愿即可。

---

## 一、项目结构

```text
sidecenter/
├── cmd/
│   ├── plugingen/          # 扫描 plugins/*/plugin.toml，自动生成三端注册表
│   ├── pc/                 # Windows 无窗口 + 系统托盘 PC Agent
│   └── server/             # Hub 中枢服务（WebSocket 路由、状态缓存、静态 SPA 托管）
├── pkg/
│   ├── protocol/           # 三端共享通信协议（state_snapshot / state_update / action_request / action_result）
│   └── plugin/             # PCPlugin 与 ServerPlugin 接口及注册表
├── internal/
│   ├── pc/                 # PC Agent 运行时（断线自动重连、状态重放）+ plugins_gen.go
│   └── server/             # Hub 运行时 + 可选 Token 鉴权 + plugins_gen.go
├── plugins/                # 所有功能插件（三端同目录）
│   ├── clock/              # 纯 Web 插件：桌边时钟 + 连接状态 [web]
│   ├── media-smtc/         # 三端插件：Windows SMTC + 网易云 3.x webdb.dat + 双语同步歌词 [pc, server, web]
│   ├── opencode/           # 双端插件：OpenCode 本地会话状态监控与快捷切窗 [pc, web]
│   ├── perf-monitor/       # 双端插件：atiadlxx.dll (FPS/GPU/VRAM) + Win32 (CPU/RAM) [pc, web]
│   ├── instant-replay/     # 双端插件：全局热键 (Ctrl+Alt+Shift+S) / OBS 保存即时回放 [pc, web]
│   ├── oopz/               # 双端插件：Oopz 语音频道成员/头像/说话状态同步 + 闭麦/闭听筒控制 [pc, web]
│   └── win-notify/         # 双端插件：Windows 通知转发至副屏 + 专注助手免打扰接管 [pc, web]
├── web/                    # Vite + React + TypeScript 前端（Bun 构建）
│   └── src/
│       ├── sdk/            # WebPlugin / SlotRegistration 类型、WebSocket Hook、localStorage 布局管理
│       ├── components/     # LayoutDrawer（右侧滑出式布局 & OLED 设置抽屉）
│       └── plugins.gen.ts  # 由 plugingen 自动生成
├── build.ps1               # 一键代码生成 + 全端构建（含 Linux 交叉编译）+ 自动触发 post-build.ps1
├── post-build.ps1          # 原子上传 Linux Server + web/dist 至内网服务器并重启 MCSManager 实例
└── .env.example            # 构建与部署配置模板（复制到 .env 使用）
```

---

## 二、开发环境与常用命令

### 依赖要求
- **Go 1.24+**（当前 `CGO_ENABLED=0` 纯 Go 编译，无需 GCC/CGO）
- **Bun**（或 Node.js / npm，用于构建 `web/`）
- **SSH / SCP**（仅 `post-build.ps1` 自动部署时需要）

### 本地开发联调

1. **生成插件注册表**（新增/删改插件目录后必须执行）：
   ```powershell
   go run ./cmd/plugingen
   ```

2. **启动 Hub Server（本地调试）**：
   ```powershell
   # 生产/正式证书模式（默认强制要求证书，启用严格 HTTPS/WSS）：
   go run ./cmd/server -addr :8090 -tls-cert fullchain.pem -tls-key privkey.pem

   # 本地调试模式（-insecure：自动生成自签名 TLS 证书，并在同端口同时兼容 HTTPS/WSS 与明文 HTTP/WS）：
   go run ./cmd/server -addr 127.0.0.1:8090 -insecure
   ```
   > 对应环境变量：`SIDECENTER_TLS_CERT`、`SIDECENTER_TLS_KEY`、`SIDECENTER_INSECURE=1`。

3. **启动 PC Agent（终端带日志，不启托盘）**：
   ```powershell
   go run ./cmd/pc -hub ws://127.0.0.1:8090/ws/pc -no-tray
   # 若连接自签名 wss:// 服务端，可加 -insecure（或设置 SIDECENTER_INSECURE=1）跳过证书校验
   ```

4. **启动 Web 热更新开发服务器**（自动代理 `/ws` 与 `/api` 到 `127.0.0.1:8090`）：
   ```powershell
   cd web
   bun install
   bun run dev
   ```

5. **前端类型检查**：
   ```powershell
   cd web
   bun x tsc --noEmit
   ```

### 生产构建与自动部署

复制 `.env.example` 为 `.env` 并填好服务器地址、嵌入 PC 端的 `DEFAULT_HUB` 以及 `MCSM_INSTANCE_ID`：

```powershell
.\build.ps1                  # 全量构建 + 自动运行 post-build.ps1 更新并重启内网服务器
.\build.ps1 -SkipHook        # 仅本地构建，不上传服务器
.\build.ps1 -SkipHook -SkipWeb  # 仅重编 Go 二进制（改了 PC/Server 代码时最快）
.\post-build.ps1             # 仅上传已有构建产物并重启服务器
```

构建产物输出在 `dist/`：
- `dist/sidecenter-pc.exe`：Windows 无窗口托盘版（内置 `DEFAULT_HUB`，日志写入 `%TEMP%\sidecenter-pc.log`）
- `dist/sidecenter-server.exe`：Windows Hub 服务端
- `dist/sidecenter-server-linux-amd64`：Linux amd64 单文件 Hub 服务端

---

## 三、如何开发一个新插件（核心指南）

新增功能只需在 `plugins/` 下创建一个新目录，例如 `plugins/my-feature/`，**无需修改任何主程序代码**。

### 第 1 步：创建 `plugin.toml`

```toml
id = "my-feature"
name = "My Feature"
enabled = true
order = 30          # 控制插件注册顺序（数字越小越靠前）
```

> `pc/`、`server/`、`web/` 三个子目录都是**可选的**，`plugingen` 会按目录存在情况自动编入对应端：
> - 只有 `web/` → 纯前端插件（参考 `plugins/clock`）
> - `pc/` + `web/` → 采集/控制类插件（参考 `plugins/perf-monitor`、`plugins/instant-replay`）
> - `pc/` + `server/` + `web/` → 需要服务端二次加工/外部 API 代理的插件（参考 `plugins/media-smtc`）

---

### 第 2 步：编写 PC 端（`plugins/my-feature/pc/plugin.go`，可选）

实现 `plugin.PCPlugin` 接口，并在 `init()` 中调用 `plugin.RegisterPC(...)`：

```go
package pc

import (
	"context"
	"encoding/json"
	"time"

	"sidecenter/pkg/plugin"
)

type MyState struct {
	Value     int   `json:"value"`
	UpdatedAt int64 `json:"updatedAt"`
}

type myPlugin struct{}

func init() {
	plugin.RegisterPC(&myPlugin{})
}

func (p *myPlugin) ID() string { return "my-feature" }

func (p *myPlugin) Start(ctx context.Context, pctx plugin.PCContext) error {
	for {
		// 无网页连接时自动休眠，零轮询开销
		if !pctx.WaitDisplays(ctx) {
			return ctx.Err()
		}
		ticker := time.NewTicker(1 * time.Second)
		for pctx.HasDisplays() {
			select {
			case <-ticker.C:
				pctx.PublishState(MyState{Value: 42, UpdatedAt: time.Now().UnixMilli()})
			case <-ctx.Done():
				ticker.Stop()
				return ctx.Err()
			}
		}
		ticker.Stop()
	}
}

func (p *myPlugin) HandleAction(ctx context.Context, action string, payload json.RawMessage) (any, error) {
	// 处理来自 Web 端 invoke("do_something", {...}) 的指令
	return map[string]any{"ok": true}, nil
}
```

**Windows 侧开发注意事项**：
- 项目强制 `CGO_ENABLED=0`，调用 Windows DLL 请使用 `golang.org/x/sys/windows`（`NewLazySystemDLL`）。
- 若涉及 Windows 专属 API，使用 `//go:build windows` 与 `//go:build !windows` 拆文件，确保非 Windows 交叉编译不报错。
- 若需启动子进程，必须设置 `SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}`（`CREATE_NO_WINDOW`），防止在无窗口 GUI 模式下弹出黑框。
- 若插件需要在编译期构建内嵌辅助程序或生成资源，直接在插件自身的 `*.go` 文件中声明标准 `//go:generate` 指令即可；`build.ps1` 会在编译 `sidecenter-pc.exe` 前统一执行 `go generate ./plugins/...`（参考 `plugins/oopz/pc/overlay_stub_windows.go`），无需修改根目录构建脚本。

---

### 第 3 步：编写服务端（`plugins/my-feature/server/plugin.go`，可选）

实现 `plugin.ServerPlugin` 接口并在 `init()` 中注册：
- `OnPCState(ctx, raw)`：在 PC 上报状态进入缓存前拦截/加工数据（例如 `media-smtc` 在此异步查网易云歌词并调用 `srv.PublishState(...)` 回推）。
- `HandleAction(ctx, action, payload)`：返回 `handled = true` 表示由服务端直接处理；返回 `handled = false` 则由 Hub 自动透传给 PC Agent。

---

### 第 4 步：编写 Web 端（`plugins/my-feature/web/index.tsx`，可选）

一个插件可以通过 `slots` 同时注册到多个布局区域（`'center' | 'right' | 'bottom'`），网页上用户可在 `EDIT` 抽屉里自由开关和排序：

```tsx
import React from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';

interface MyState {
  value?: number;
}

const MyCenterView: React.FC<WidgetProps<MyState>> = ({ state, invoke, pcConnected }) => (
  <div className="sc-center-empty">
    <div className="sc-tag">MY // FEATURE</div>
    <div className="sc-center-empty-title">VALUE: {state?.value ?? '--'}</div>
    <button
      className="sc-sharp-btn is-accent"
      disabled={!pcConnected}
      onClick={() => invoke('do_something')}
    >
      RUN ACTION
    </button>
  </div>
);

const myPlugin: WebPlugin<MyState> = {
  id: 'my-feature',
  name: 'My Feature',
  slots: [
    {
      slotId: 'my-feature:center',
      zone: 'center',       // 可选: 'center' | 'right' | 'bottom'
      label: 'MYFEAT',
      shortCode: 'MY',      // 左栏 2-3 字符短代号
      defaultEnabled: true, // 新插件首次加载时会自动合入用户本地布局
      Component: MyCenterView,
    },
  ],
};

export default myPlugin;
```

---

### 第 5 步：重新生成并构建

```powershell
.\build.ps1
```

`plugingen` 会自动发现新插件并更新 `internal/pc/plugins_gen.go`、`internal/server/plugins_gen.go` 和 `web/src/plugins.gen.ts`。

---

## 四、通信协议速览

所有消息通过 WebSocket（PC 连 `/ws/pc`，显示端连 `/ws/display`）以 JSON `protocol.Message` 传输：

| `type` | 方向 | 说明 |
| :--- | :--- | :--- |
| `state_snapshot` | Hub → Web | 显示端首次连上时立即下发全量缓存状态 + `pcConnected` |
| `state_update` | PC → Hub → Web | 某插件状态更新（`plugin` + `payload`） |
| `pc_status` | Hub → Web | PC Agent 上线/离线状态变化 |
| `action_request` | Web → Hub → PC | 触发插件动作（`requestId` + `plugin` + `action` + `payload`） |
| `action_result` | PC → Hub → Web | 动作执行结果回执（`requestId` + `ok` + `payload` / `error`） |

HTTP 调试接口（可直接用 `curl` 验证）：
- `GET /api/state`：查看 Hub 当前缓存的所有插件状态快照。
- `POST /api/action`：`{"plugin":"instant-replay","action":"save"}`。

---

## 五、现有插件用到的 Hack / 变通手段说明

为了保持**零 CGO、零管理员权限、零第三方常驻软件依赖**，现有插件在 Windows 上采用了一些务实的变通做法，维护或扩展时请留意其边界：

### 1. `media-smtc`（媒体控制 + 网易云 3.x 增强）
- **常驻 PowerShell 5.1 WinRT 桥接**（[smtc_worker.ps1](plugins/media-smtc/pc/smtc_worker.ps1)）：
  Go 没有零 CGO 的官方 WinRT 绑定，因此内嵌一段 PowerShell 5.1 脚本作为常驻隐藏子进程（`CREATE_NO_WINDOW`），通过 stdin/stdout 单行 JSON 调用 Windows 原生 `GlobalSystemMediaTransportControlsSessionManager`。
  - *局限*：PowerShell 5.1 对通用 SMTC `Thumbnail` 的 COM 流解包兼容性较差，非网易云播放器可能拿不到内嵌封面。
- **直读网易云 3.x 本地 SQLite（`webdb.dat`）**（[netease_windows.go](plugins/media-smtc/pc/netease_windows.go)）：
  网易云官方 SMTC 阉割了专辑名、总时长和实时进度（始终返回 `0`），因此直接调用 Windows 系统自带的 `winsqlite3.dll`，以 `mode=ro&immutable=1` 只读打开 `%LOCALAPPDATA%\Netease\CloudMusic\Library\webdb.dat` 的 `historyTracks` 表，按歌名反查 `songId`、高清封面 URL、专辑名、时长和 `playtime`。
  - *局限*：`playtime` 仅在切歌时写入，后续进度靠本地播放/暂停时钟推算，因此在网易云客户端里**手动拖动进度条会导致两边脱节**（给网易云装 BetterNCM + `InfLink-rs` 补全 SMTC 进度后会自动优先使用真实进度）。
- **服务端直连网易云非官方歌词接口**（[plugins/media-smtc/server/plugin.go](plugins/media-smtc/server/plugin.go)）：
  拿到 `songId` 后直接请求 `music.163.com/api/song/lyric?id=...&lv=-1&tv=-1` 合并原词与 `tlyric` 中文翻译（失败时回退 `lrclib.net`）。

### 2. `perf-monitor`（性能监控）
- **直调 AMD 私有驱动 DLL（`atiadlxx.dll`）**（[adl_windows.go](plugins/perf-monitor/pc/adl_windows.go)）：
  直接通过 `ADL2_New_QueryPMLogData_Get`（使用硬编码传感器 ID：边缘温度 `8`、热点 `9`、GPU 占用 `19`）、`ADL2_Adapter_DedicatedVRAMUsage_Get` 和 `ADL2_Adapter_FrameMetrics_Get` 读取数据。
  - *局限*：仅支持 AMD 显卡；`FrameMetrics` 是每秒轮询一次的驱动统计值（4 秒窗口算平均 FPS，30 秒窗口算 1% Low 与 Max），并非逐帧 ETW/PresentMon 采样。
- **不采集 CPU 温度**（[sys_windows.go](plugins/perf-monitor/pc/sys_windows.go)）：
  CPU 占用和频率通过原生 Win32（`NtQuerySystemInformation`、`CallNtPowerInformation`）零开销获取；但 Windows 不对普通权限进程暴露 Ryzen CPU 温度，为避免引入内核驱动或管理员权限，目前刻意留空。

### 3. `instant-replay`（即时回放）
- **模拟全局快捷键（`SendInput`）**（[hotkey_windows.go](plugins/instant-replay/pc/hotkey_windows.go)）：
  默认 `hotkey` 模式通过 `user32.dll` `SendInput` + `MapVirtualKeyW` 硬件扫描码向系统发送 `Ctrl+Alt+Shift+S`，属于盲发快捷键，无法得知录屏软件是否实际落盘成功（如使用 OBS，推荐切到 `SIDECENTER_REPLAY_MODE=obs` 直连 OBS WebSocket v5 获取真实回执）。

### 4. `oopz`（Oopz 语音同步与控制）
- **双子协议接入本地 WebSocket（`ws://127.0.0.1:10274`）**（[plugin.go](plugins/oopz/pc/plugin.go)）：
  - `screen.share` 子协议：用于实时双向同步闭麦/闭听筒状态与指令，并接收屏幕共享触发的 `users_detail_updated`。
  - `overlay.oopz` 子协议：接入 Oopz 游戏内覆盖层通道，直接获取当前语音频道全员真实昵称、本地头像路径及每人的实时说话/闭麦状态；本地 `.webp.png` 头像优先读取同目录体积小 ~10 倍的 `.webp` 源文件转为内联 `data:image/webp;base64,...` 下发，同时将学到的用户信息持久化缓存到 `%LOCALAPPDATA%\sidecenter\oopz_users.json`。
- **无窗口空壳自动替换 `oopz-overlay2.exe`**（[overlay_stub_windows.go](plugins/oopz/pc/overlay_stub_windows.go)、[overlay_stub/main.go](plugins/oopz/pc/overlay_stub/main.go)）：
  - Oopz 仅在开启「游戏内覆盖层」时才会通过 `overlay.oopz` 推送全员资料。插件通过 `//go:generate` + `//go:embed` 内嵌一个零窗口、零 CPU 的空壳 `oopz-overlay2.exe`（沿用官方单实例互斥锁并阻塞等待父进程 `oopz.exe` 退出）；每次连上 Oopz 本地 WebSocket 时按 SHA-256 自动校验 `%LOCALAPPDATA%\oopz\overlay\oopz-overlay2.exe`，不一致时自动备份原文件为 `.bak` 并替换，既保留完整全员数据推送又避免主屏弹出浮窗（设置 `SIDECENTER_OOPZ_KEEP_OVERLAY=1` 可关闭自动替换）。

### 5. PC Agent 无窗口托盘
- **纯 Go 运行时生成 PNG 托盘图标**（[tray_windows.go](cmd/pc/tray_windows.go)）：
  通过 `Shell_NotifyIconW` 和 `CreateIconFromResourceEx`（Vista+ 支持直接传入 PNG 字节流）动态绘制图标，省去外部 `.ico` 文件与 CGO；GUI 模式（`-H=windowsgui`）下日志直接写入 `%TEMP%\sidecenter-pc.log` 以规避无效 `os.Stderr` 句柄。
