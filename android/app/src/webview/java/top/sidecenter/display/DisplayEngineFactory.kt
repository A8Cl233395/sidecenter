package top.sidecenter.display

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Color
import android.util.Log
import android.view.View
import android.webkit.WebChromeClient
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient

object DisplayEngineFactory {
    fun create(context: Context): DisplayEngine = SystemWebViewEngine(context)

    @SuppressLint("SetJavaScriptEnabled")
    private class SystemWebViewEngine(context: Context) : DisplayEngine {
        private val webView = WebView(context).apply {
            setBackgroundColor(Color.BLACK)
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.mediaPlaybackRequiresUserGesture = false
            settings.useWideViewPort = true
            settings.loadWithOverviewMode = true
            settings.cacheMode = WebSettings.LOAD_DEFAULT
            settings.userAgentString = "${settings.userAgentString} SideCenterApp"
            webViewClient = WebViewClient()
            webChromeClient = WebChromeClient()
        }
        private var loadedUrl: String = ""
        private var active = false

        override val view: View get() = webView
        override val engineName: String get() = "System WebView"

        override fun load(url: String, forceReload: Boolean) {
            if (url.isEmpty()) return
            webView.onResume()
            webView.resumeTimers()
            if (!forceReload && active && loadedUrl == url) {
                return
            }
            Log.i("SideCenterBeacon", "System WebView loading URI: $url")
            webView.loadUrl(url)
            loadedUrl = url
            active = true
        }

        override fun onResume() {
            if (active) {
                webView.onResume()
                webView.resumeTimers()
            }
        }

        override fun sleep() {
            active = false
            loadedUrl = ""
            webView.stopLoading()
            webView.loadUrl("about:blank")
            webView.onPause()
            webView.pauseTimers()
        }

        override fun destroy() {
            sleep()
            webView.destroy()
        }

        override fun isActive(): Boolean = active
    }
}
