# OpenCode TUI Bridge Plugin (`sidecenter-bridge`)

Lightweight companion plugin for OpenCode v2 TUI that reports each TUI instance's PID and active `sessionID` to `%LOCALAPPDATA%\SideCenter\opencode-clients\tui-<pid>.json` so SideCenter can:

- Detect whether the OpenCode terminal hosting a session is currently in focus;
- Focus the exact terminal window (including distinguishing multiple Windows Terminal windows) when tapping a task card or completion popup on the secondary screen.

## Installation

Copy this folder to `~/.config/opencode/plugins/sidecenter-bridge` (or point directly to its path) and add it to `~/.config/opencode/cli.json`:

```json
{
  "plugins": [
    {
      "package": "/path/to/opencode/plugins/sidecenter-bridge"
    }
  ]
}
```

Restart OpenCode TUI to activate.
