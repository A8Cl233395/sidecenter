package top.sidecenter.display

import android.content.Context
import android.net.Uri

data class AppConfig(
    val hubUrl: String,
    val token: String,
    val autoSleepEnabled: Boolean,
    val autoSwipeUnlock: Boolean,
    val sleepDelaySec: Int,
    val trustSelfSigned: Boolean,
) {
    val isConfigured: Boolean
        get() = hubUrl.isNotBlank()

    fun normalizedHttpBase(): String {
        val trimmed = hubUrl.trim().trimEnd('/')
        if (trimmed.isEmpty()) return ""
        return if (trimmed.startsWith("http://") || trimmed.startsWith("https://")) {
            trimmed
        } else {
            "http://$trimmed"
        }
    }

    fun buildWebUrl(): String {
        val base = normalizedHttpBase()
        if (base.isEmpty()) return ""
        return if (token.isNotBlank()) {
            "$base/?token=${Uri.encode(token.trim())}"
        } else {
            "$base/"
        }
    }

    fun buildBeaconWsUrl(): String {
        val base = normalizedHttpBase()
        if (base.isEmpty()) return ""
        val wsBase = when {
            base.startsWith("https://") -> "wss://" + base.removePrefix("https://")
            base.startsWith("http://") -> "ws://" + base.removePrefix("http://")
            else -> "ws://$base"
        }
        val tokenPart = if (token.isNotBlank()) "&token=${Uri.encode(token.trim())}" else ""
        return "$wsBase/ws/display?beacon=true$tokenPart"
    }
}

object Prefs {
    private const val PREFS_NAME = "sidecenter_display"
    private const val KEY_HUB_URL = "hub_url"
    private const val KEY_TOKEN = "token"
    private const val KEY_AUTO_SLEEP = "auto_sleep"
    private const val KEY_AUTO_SWIPE_UNLOCK = "auto_swipe_unlock"
    private const val KEY_SLEEP_DELAY = "sleep_delay_sec"
    private const val KEY_TRUST_SELF_SIGNED = "trust_self_signed"

    fun load(context: Context): AppConfig {
        val sp = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        return AppConfig(
            hubUrl = sp.getString(KEY_HUB_URL, "") ?: "",
            token = sp.getString(KEY_TOKEN, "") ?: "",
            autoSleepEnabled = sp.getBoolean(KEY_AUTO_SLEEP, true),
            autoSwipeUnlock = sp.getBoolean(KEY_AUTO_SWIPE_UNLOCK, true),
            sleepDelaySec = sp.getInt(KEY_SLEEP_DELAY, 8).coerceIn(1, 300),
            trustSelfSigned = sp.getBoolean(KEY_TRUST_SELF_SIGNED, false),
        )
    }

    fun save(context: Context, cfg: AppConfig) {
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE).edit()
            .putString(KEY_HUB_URL, cfg.hubUrl.trim())
            .putString(KEY_TOKEN, cfg.token.trim())
            .putBoolean(KEY_AUTO_SLEEP, cfg.autoSleepEnabled)
            .putBoolean(KEY_AUTO_SWIPE_UNLOCK, cfg.autoSwipeUnlock)
            .putInt(KEY_SLEEP_DELAY, cfg.sleepDelaySec.coerceIn(1, 300))
            .putBoolean(KEY_TRUST_SELF_SIGNED, cfg.trustSelfSigned)
            .apply()
    }
}
