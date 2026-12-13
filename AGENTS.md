# AGENTS.md — SideCenter Development Guide for AI Agents

This repository is **SideCenter**, a personal single-user LAN secondary-screen console (`PC Agent` + `Hub Server` + `Web Display`) built with **Go (zero CGO)** and **Vite + React + TypeScript (Bun)**.

Follow the architectural invariants and conventions below whenever modifying or extending this codebase.

---

## 1. Core Architecture & Invariants

0. **Ultra-Lightweight PC Agent & Clean Implementation (Top Priority)**
   - **Keep the PC Agent (`cmd/pc`, `plugins/*/pc`) as light as possible** (it runs alongside games on the user's PC): prefer direct Win32/driver syscalls and OS-bundled DLLs (`ntdll.dll`, `kernel32.dll`, `powrprof.dll`, `user32.dll`, `atiadlxx.dll`, `winsqlite3.dll`) over spawning heavy interpreters, WMI polling, or heavy dependencies.
   - **Zero idle cost on PC**: Polling PC plugins MUST block on `pctx.WaitDisplays(ctx)` / `pctx.HasDisplays()` so the PC consumes ~0% CPU and sends 0 packets when no Web Display is open. Deduplicate unchanged snapshots before publishing.
   - **Offload non-local work to Hub Server / Web**: External API calls, caching, data enrichment, and rich UI logic belong on the Hub Server or Web Display rather than the PC Agent (server/web resource footprint is not a bottleneck).
   - **Keep actions non-blocking (10s timeout) & snapshots compact**: `InvokePC` and `invokeAction` enforce a 10s timeout, and WebSocket frames are capped at `4 MB` (`/ws/pc`) / `1 MB` (`/ws/display`). Long-running tasks (e.g. AI dispatch, shell commands) MUST return immediately from `HandleAction` and stream progress via `PublishState`; avoid stuffing large blobs/logs into every state snapshot.
   - **No unbounded in-memory collections**: Every `map`, cache, or history slice across PC, Server, and Web — especially ID-keyed tracking tables (`seen`, `pending`, caches) — MUST have explicit pruning, lifecycle cleanup, or a fixed size cap/eviction policy so long-running processes never leak memory or degrade lookup speed.
   - Keep code direct, clean, and easy to audit without unnecessary abstractions or ceremony.

1. **Single-PC, Controlled LAN Design**
   - Hub (`internal/server/hub.go`) manages **one** PC Agent connection (`h.pc`) and N Web Display subscribers (`h.displays`). Do NOT add multi-PC routing, complex device registration, or handshake ceremonies (`hello` / `hostname` / plugin-list reporting were intentionally removed).
   - Hub sends `display_active` (`active: true/false`) to the PC Agent whenever `len(h.displays)` crosses `0 ↔ 1`. Polling PC plugins MUST gate their loops on `pctx.WaitDisplays(ctx)` / `pctx.HasDisplays()` so the PC sleeps with zero polling when no display is open.
   - Auth (`internal/server/auth.go`) is a simple optional shared token (`-token` / `SIDECENTER_TOKEN`); empty token means auth disabled.

2. **Compile-Time Co-Located Plugins (`plugins/<id>/`)**
   - Every feature lives in `plugins/<id>/` with `plugin.toml` and any combination of `pc/`, `server/`, `web/`.
   - **Plugin pre-build via `//go:generate`**: `build.ps1` runs `go generate ./plugins/...` (under `CGO_ENABLED=0 GOOS=windows GOARCH=amd64`) right before building `sidecenter-pc.exe`. Plugins that need embedded helper binaries or generated assets MUST declare `//go:generate` inside their own `plugins/<id>/` directory rather than hardcoding plugin-specific steps in `build.ps1`.
   - **Never manually edit generated files**:
     - `internal/pc/plugins_gen.go`
     - `internal/server/plugins_gen.go`
     - `web/src/plugins.gen.ts`
   - Always run `go run ./cmd/plugingen` (or `.\build.ps1`) after adding, removing, or renaming plugins.

3. **Zero CGO & Pure-Go Windows Interop**
   - All Go binaries build with `CGO_ENABLED=0` (and `cmd/server` cross-compiles to `linux/amd64`).
   - Use `golang.org/x/sys/windows` (`NewLazySystemDLL`) for Windows APIs and system DLLs (e.g. `user32.dll`, `ntdll.dll`, `powrprof.dll`, `atiadlxx.dll`, `winsqlite3.dll`).
   - Isolate OS-specific code using `//go:build windows` and `//go:build !windows` files so cross-compilation never breaks.
   - `sidecenter-pc.exe` builds with `-H=windowsgui` (windowless tray app).
     - Any child process spawned by PC plugins MUST set `SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}` (`CREATE_NO_WINDOW`) so no console window flashes.
     - Never write logs to `io.MultiWriter(os.Stderr, f)` in GUI mode — under `-H=windowsgui`, `os.Stderr` is invalid and causes `MultiWriter` to fail before writing to `f`. Write directly to the log file (`%TEMP%\sidecenter-pc.log`).

---

## 2. Web UI Design Language (Strict Rules)

Full specification: [`docs/design-language.md`](docs/design-language.md). Shared UI primitives live in `web/src/ui/index.tsx` and tokens in `web/src/styles.css`. Enforced on build by `bun run lint:design` (`web/scripts/check-design.ts`).

The Web UI targets a **desk-side phone/tablet** (landscape primary, portrait responsive) locked to `100vw × 100dvh` (`overflow: hidden`):

- **Zero rounded corners**: `border-radius: 0 !important` globally. Never introduce rounded pills, circles, or rounded cards.
- **No opacity/fade animations**: All transitions must use geometric motion (`transform: translateX/Y/3d`, sliding tracks, drawer reveals, wipe bars) with the 3 standard durations (`--dur-press: 80ms`, `--dur-state: 160ms`, `--dur-view: 240ms`).
- **4-Zone Grid Layout** (`web/src/styles.css`):
  - `left` (`--rail-w: 64px`): Center view switcher + HUB/PC square `<Led>` indicators + `EDIT` / `FULL` tools (`--hit: 44px`).
  - `center`: Vertical sliding track (`translateY`) with right-edge pager ticks (`.sc-center-pager`), or multi-pane dashboard grid on wide screens.
  - `right` (`--right-w: 132px`, spans full height top-to-bottom): Compact stacked tiles (`height: var(--dock-h)` = `64px` each) — either readout-type (`<Tile>`) or control-only (no narrow nav headers).
  - `bottom` (`--dock-h: 64px`, ends at the left edge of `right` rail): Persistent single-slot dock; left artwork/icon block MUST align pixel-for-pixel with `--rail-w`, and dock buttons (`<IconBtn fill />`) must be exact 1:1 squares.
- **Tokens & Theme System**:
  - Default: **VS Code Dark Modern** (`--bg: #1f1f1f`, `--panel: #181818`, `--raised: #2a2d2e`, `--sunken: #141414`, `--press: #37373d`, `--line: #2b2b2b`, `--line-strong: #454545`, `--text: #cccccc`, `--text-muted: #9d9d9d`, `--accent: #0078d4`, `--accent-text: #4daafc`, `--danger-text: #ff6b6b`).
  - OLED Mode (`:root[data-theme='oled']`): Pure `#000000` backgrounds.
  - **No hardcoded hex colors** outside `:root` in CSS or in plugin TSX; **minimum font size `11px`** (`--fs-cap`); **minimum hit target `44×44px`** (`--hit`); use `--data-fps/cpu/gpu/ram` for telemetry charts/labels (never mix with signal colors).
  - **Five semantic tones** (`live`, `ok`, `attn`, `bad`, `idle`) encoded by color + LED shape + concise English label. Offline/idle are `idle` (never red or green).
  - **OLED Burn-In Guard** (`layout.burnInGuard`): Periodic `±4px` `translate3d` pixel shift + `brightness(0.78)` on `.sc-deck`. Because `.sc-deck` is transformed, NEVER place `position: fixed` overlays inside `.sc-deck` or plugin widgets — mount overlays as siblings of `.sc-deck` inside `.sc-viewport`.
  - **Co-located plugin CSS**: Each plugin keeps layout-only CSS in `plugins/<id>/web/style.css` (imported by `index.tsx`) and reuses `web/src/ui` primitives (`ViewHeader`, `Badge`, `Count`, `Led`, `Btn`, `IconBtn`, `ConfirmBtn`, `Toggle`, `Seg`, `Tile`, `EmptyState`, `Bar`, `Icon`, `useAction`).
- **SVG Charts**: Always add `vectorEffect="non-scaling-stroke"` on `<polyline>` / `<line>` when using `preserveAspectRatio="none"` so diagonal strokes never stretch.

---

## 3. Slot-Based Web Plugin Contract

Plugins register one or more UI slots in `plugins/<id>/web/index.tsx`:

```ts
export interface WebPlugin<TState = unknown> {
  id: string;
  name: string;
  slots: {
    slotId: string;               // e.g. "<pluginId>:<zone>"
    zone: 'center' | 'right' | 'bottom';
    label: string;                // Short uppercase label
    shortCode: string;            // 2-3 char code for left rail
    defaultEnabled?: boolean;     // Defaults to true; auto-merged once via knownSlots
    Component: React.FC<WidgetProps<TState>>;
  }[];
}
```

- `web/src/sdk/layout.ts` persists layout in `localStorage` (`sidecenter_layout_v1`) and uses `knownSlots` to auto-enable newly added `defaultEnabled` slots without overwriting existing user preferences.
- `web/tsconfig.json` maps `react` / `react/*` so files under `../plugins/*/web/` typecheck cleanly with `bun x tsc --noEmit`.

---

## 4. Existing Plugins Reference

| Plugin | Tiers | Key Implementation Notes |
| :--- | :--- | :--- |
| `clock` | `web` | Desk clock + HUB/PC status strip (`center`, `right`). |
| `media-smtc` | `pc`, `server`, `web` | PC: persistent PowerShell 5.1 WinRT SMTC bridge (`smtc_worker.ps1`) + pure-Go `winsqlite3.dll` reader for NetEase Cloud Music 3.x `webdb.dat` (`netease_windows.go`). Server: NetEase official lyric + `tlyric` Chinese translation API with LRCLIB fallback. Web: full-height scrolling bilingual lyrics (`center`) + compact dock (`bottom`). |
| `opencode` | `pc`, `web` | PC: connects to local OpenCode SSE stream (gated on `WaitDisplays`) + Win32 window focus helper (`window_windows.go`). Web: live AI session/tool status (`center`, `right`). |
| `perf-monitor` | `pc`, `web` | PC: `atiadlxx.dll` ADL2 (`PMLog` GPU usage/temp, `DedicatedVRAMUsage`, `FrameMetrics` FPS with 4s avg / 30s 1% low & max) + Win32 `NtQuerySystemInformation` / `CallNtPowerInformation` / `GlobalMemoryStatusEx`. Web: 2×2 dual-line sparkline grid (`center`), 4-row compact readout (`right`), optional Steam ribbon (`bottom`). |
| `instant-replay` | `pc`, `web` | PC: `SendInput` with `MapVirtualKeyW` scan codes (default `Ctrl+Alt+Shift+S`) or OBS WebSocket v5 (`SIDECENTER_REPLAY_MODE=obs`). Web: compact 64px right-rail trigger tile with sliding wipe confirmation (`right`). |
| `oopz` | `pc`, `web` | PC: connects to Oopz local WS `ws://127.0.0.1:10274` using both `screen.share` (mic/headphone control & `users_detail_updated`) and `overlay.oopz` (full channel members, names, local WebP avatars encoded as bounded data URIs, per-member talking/muted), tails `%TEMP%\oopz\log\*.log`, and embeds a headless `oopz-overlay2.exe` stub via `//go:generate` + `//go:embed` that auto-replaces Oopz's overlay exe on connect (with `.bak` backup; opt out via `SIDECENTER_OOPZ_KEEP_OVERLAY=1`). Web: voice channel member grid + mic/headphone controls (`center`) and compact quick-toggle tile (`right`). |
| `usage` | `pc`, `server`, `web` | PC/Server: queries and caches local/remote AI provider quota buckets (weekly / 5h remaining percentages and reset times). Web: multi-provider quota grid with manual refresh (`center`) and lowest-quota warning tile (`right`). |
| `win-notify` | `pc`, `web` | PC: intercepts Windows toast notifications and suppresses PC popups via Focus Assist (`AlarmsOnly`) while a Web Display is active, restoring the saved profile on disconnect/shutdown. Web: headless background service (`slots: []`) toggling Focus Assist suppression; notifications themselves render via the shell's `NotifyStack`. |

---

## 5. Build, Verification & Deployment Workflow

- **Full build + auto-deploy to `SIDECENTER_REMOTE_HOST` (from `.env`) + MCSManager restart**:
  ```powershell
  .\build.ps1
  ```
  - Reads `.env` (`DEFAULT_HUB`, `DEFAULT_TOKEN`, `SIDECENTER_REMOTE_HOST`, `SIDECENTER_REMOTE_DIR`, `MCSM_*`).
  - Embeds `DEFAULT_HUB` into `dist/sidecenter-pc.exe` via `-ldflags "-X main.DefaultHubURL=..."`.
  - Runs `post-build.ps1` automatically unless `-SkipHook` is passed.
- **Local-only Go rebuild (fast)**:
  ```powershell
  .\build.ps1 -SkipHook -SkipWeb
  ```
- **TypeScript strict check**:
  ```powershell
  Push-Location web; bun x tsc --noEmit; Pop-Location
  ```
- **Local end-to-end smoke test**:
  Start `.\dist\sidecenter-server.exe -addr 127.0.0.1:18090 -insecure` (or pass `-tls-cert` & `-tls-key` for strict TLS) and `.\dist\sidecenter-pc.exe -hub ws://127.0.0.1:18090/ws/pc -no-tray`, then inspect `GET http://127.0.0.1:18090/api/state`.
- **Important**: Never commit `.env` (contains MCSManager API key and local server config; git-ignored). When testing changes to `sidecenter-pc.exe`, note that an already-running tray instance causes Go on Windows to leave `dist/sidecenter-pc.exe~`; remind the user to restart the tray exe to pick up PC-side changes.
