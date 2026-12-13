package top.sidecenter.display

import android.content.Context
import android.util.Log
import android.view.View
import org.mozilla.geckoview.GeckoResult
import org.mozilla.geckoview.GeckoRuntime
import org.mozilla.geckoview.GeckoRuntimeSettings
import org.mozilla.geckoview.GeckoSession
import org.mozilla.geckoview.GeckoSessionSettings
import org.mozilla.geckoview.GeckoView
import org.mozilla.geckoview.WebRequestError

object DisplayEngineFactory {
    @Volatile
    private var runtime: GeckoRuntime? = null

    private fun getOrCreateRuntime(context: Context): GeckoRuntime {
        runtime?.let { return it }
        synchronized(this) {
            runtime?.let { return it }
            val settings = GeckoRuntimeSettings.Builder()
                .consoleOutput(false)
                .automaticFontSizeAdjustment(false)
                .build()
            return GeckoRuntime.create(context.applicationContext, settings).also {
                runtime = it
            }
        }
    }

    fun create(context: Context): DisplayEngine = GeckoDisplayEngine(context)

    private class GeckoDisplayEngine(private val context: Context) : DisplayEngine {
        private val geckoView = GeckoView(context)
        private var session: GeckoSession? = null
        private var loadedUrl: String = ""

        override val view: View get() = geckoView
        override val engineName: String get() = "GeckoView"

        override fun load(url: String, forceReload: Boolean) {
            if (url.isEmpty()) return
            val existing = session
            if (!forceReload && existing != null && existing.isOpen && loadedUrl == url) {
                existing.setActive(true)
                return
            }

            releaseSession()
            val rt = getOrCreateRuntime(context)
            val settings = GeckoSessionSettings.Builder()
                .usePrivateMode(false)
                .userAgentOverride("${GeckoSession.getDefaultUserAgent()} SideCenterApp")
                .build()
            val next = GeckoSession(settings)
            next.navigationDelegate = object : GeckoSession.NavigationDelegate {
                override fun onLoadError(
                    session: GeckoSession,
                    uri: String?,
                    error: WebRequestError
                ): GeckoResult<String>? {
                    Log.e("SideCenterBeacon", "Gecko load error for $uri: cat=${error.category} code=${error.code}")
                    return null
                }
            }
            next.open(rt)
            next.setActive(true)
            geckoView.setSession(next)
            Log.i("SideCenterBeacon", "GeckoView loading URI: $url")
            next.loadUri(url)

            session = next
            loadedUrl = url
        }

        override fun onResume() {
            session?.takeIf { it.isOpen }?.setActive(true)
        }

        override fun sleep() {
            releaseSession()
        }

        override fun destroy() {
            releaseSession()
        }

        override fun isActive(): Boolean = session?.isOpen == true

        private fun releaseSession() {
            session?.let { s ->
                geckoView.releaseSession()
                if (s.isOpen) {
                    s.close()
                }
            }
            session = null
            loadedUrl = ""
        }
    }
}
