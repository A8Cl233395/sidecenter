import { mkdirSync, renameSync, rmSync, writeFileSync } from "node:fs"
import os from "node:os"
import path from "node:path"
import { createEffect, onCleanup } from "solid-js"

type TuiCtx = {
  location?: { directory?: string }
  ui?: {
    router?: { current?: () => any }
    tabs?: { list?: () => readonly { sessionID?: string; active?: boolean }[] }
  }
}

function presenceDir(): string {
  const base = process.env.LOCALAPPDATA || path.join(os.homedir(), "AppData", "Local")
  return path.join(base, "SideCenter", "opencode-clients")
}

function extractSessionID(route: any): string {
  if (!route || typeof route !== "object") return ""
  if (typeof route.sessionID === "string") return route.sessionID
  if (route.params && typeof route.params.sessionID === "string") return route.params.sessionID
  return ""
}

export default {
  id: "sidecenter-bridge",
  setup(ctx: TuiCtx) {
    const dir = presenceDir()
    const filePath = path.join(dir, `tui-${process.pid}.json`)
    const tmpPath = `${filePath}.tmp`
    let lastJson = ""

    const writePresence = (activeSessionId: string, sessionIds: string[], directory: string) => {
      try {
        mkdirSync(dir, { recursive: true })
        const payload = JSON.stringify({
          client: "tui",
          pid: process.pid,
          activeSessionId,
          sessionIds,
          directory,
          updatedAt: Date.now(),
        })
        if (payload === lastJson) return
        lastJson = payload
        writeFileSync(tmpPath, payload, "utf8")
        renameSync(tmpPath, filePath)
      } catch {
        // Never disrupt OpenCode TUI on filesystem errors
      }
    }

    const cleanup = () => {
      try {
        rmSync(filePath, { force: true })
        rmSync(tmpPath, { force: true })
      } catch {}
    }

    createEffect(() => {
      let activeSessionId = ""
      const idSet = new Set<string>()
      try {
        const route = ctx.ui?.router?.current?.()
        activeSessionId = extractSessionID(route)
        if (activeSessionId) idSet.add(activeSessionId)

        const tabs = ctx.ui?.tabs?.list?.() ?? []
        for (const tab of tabs) {
          if (tab?.sessionID) {
            idSet.add(tab.sessionID)
            if (tab.active && !activeSessionId) activeSessionId = tab.sessionID
          }
        }
      } catch {}

      const directory = ctx.location?.directory || process.cwd()
      writePresence(activeSessionId, Array.from(idSet), directory)
    })

    process.once("exit", cleanup)
    onCleanup(() => {
      process.off("exit", cleanup)
      cleanup()
    })
  },
}
