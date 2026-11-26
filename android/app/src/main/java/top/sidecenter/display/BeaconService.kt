package top.sidecenter.display

import android.app.KeyguardManager
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.util.Log
import androidx.core.app.NotificationCompat
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject
import java.security.SecureRandom
import java.security.cert.X509Certificate
import java.util.concurrent.TimeUnit
import javax.net.ssl.SSLContext
import javax.net.ssl.TrustManager
import javax.net.ssl.X509TrustManager

class BeaconService : Service() {

    private val mainHandler = Handler(Looper.getMainLooper())
    private var client: OkHttpClient? = null
    private var webSocket: WebSocket? = null
    private var destroyed = false
    private var lastPcConnected: Boolean? = null

    private val reconnectRunnable = Runnable {
        if (!destroyed) connectWebSocket()
    }

    private val sleepRunnable = Runnable {
        if (destroyed) return@Runnable
        if (SideCenterApp.status.pcConnected) return@Runnable
        val cfg = Prefs.load(this)
        if (!cfg.autoSleepEnabled) return@Runnable

        Log.i(TAG, "PC offline debounce elapsed; releasing GeckoView and locking screen")
        MainActivity.requestSleepIfOpen()
        mainHandler.postDelayed({
            if (!destroyed && !SideCenterApp.status.pcConnected) {
                val locked = ScreenLockAccessibilityService.lockScreen()
                if (!locked) {
                    Log.w(TAG, "Accessibility lockScreen failed (service not enabled)")
                }
            }
        }, 250L)
    }

    override fun onCreate() {
        super.onCreate()
        ensureNotificationChannel()
        SideCenterApp.updateStatus { it.copy(serviceRunning = true, lastError = "") }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        startInForeground(buildNotification("Connecting to Hub..."))

        when (intent?.action) {
            ACTION_STOP -> {
                stopSelf()
                return START_NOT_STICKY
            }
            ACTION_RELOAD -> {
                lastPcConnected = null
                disconnectWebSocket()
                connectWebSocket()
            }
            else -> {
                if (webSocket == null) {
                    connectWebSocket()
                }
            }
        }
        return START_STICKY
    }

    override fun onDestroy() {
        destroyed = true
        mainHandler.removeCallbacksAndMessages(null)
        disconnectWebSocket()
        client?.dispatcher?.executorService?.shutdown()
        client?.connectionPool?.evictAll()
        client = null
        SideCenterApp.updateStatus {
            it.copy(serviceRunning = false, hubConnected = false, pcConnected = false)
        }
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    private fun startInForeground(notification: Notification) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIF_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        } else {
            startForeground(NOTIF_ID, notification)
        }
    }

    private fun ensureNotificationChannel() {
        val nm = getSystemService(NotificationManager::class.java)
        val channel = NotificationChannel(
            CHANNEL_ID,
            "SideCenter Beacon",
            NotificationManager.IMPORTANCE_LOW
        ).apply {
            description = "Maintains lightweight PC online/offline beacon connection"
            setShowBadge(false)
        }
        nm.createNotificationChannel(channel)

        val wakeChannel = NotificationChannel(
            WAKE_CHANNEL_ID,
            "SideCenter Auto Wake",
            NotificationManager.IMPORTANCE_HIGH
        ).apply {
            description = "Wakes the display when PC comes online"
            setSound(null, null)
            enableVibration(false)
            setShowBadge(false)
        }
        nm.createNotificationChannel(wakeChannel)
    }

    private fun updateNotification(text: String) {
        val nm = getSystemService(NotificationManager::class.java)
        nm.notify(NOTIF_ID, buildNotification(text))
    }

    private fun buildNotification(contentText: String): Notification {
        val openSettings = PendingIntent.getActivity(
            this,
            0,
            Intent(this, SettingsActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_stat_sidecenter)
            .setContentTitle("SideCenter Display")
            .setContentText(contentText)
            .setOngoing(true)
            .setSilent(true)
            .setContentIntent(openSettings)
            .build()
    }

    private fun buildOkHttpClient(trustSelfSigned: Boolean): OkHttpClient {
        val builder = OkHttpClient.Builder()
            .pingInterval(20, TimeUnit.SECONDS)
            .connectTimeout(10, TimeUnit.SECONDS)
            .readTimeout(0, TimeUnit.MILLISECONDS)

        if (trustSelfSigned) {
            val trustAll = object : X509TrustManager {
                override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) {}
                override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {}
                override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
            }
            val sslCtx = SSLContext.getInstance("TLS")
            sslCtx.init(null, arrayOf<TrustManager>(trustAll), SecureRandom())
            builder.sslSocketFactory(sslCtx.socketFactory, trustAll)
            builder.hostnameVerifier { _, _ -> true }
        }
        return builder.build()
    }

    private fun disconnectWebSocket() {
        mainHandler.removeCallbacks(reconnectRunnable)
        mainHandler.removeCallbacks(sleepRunnable)
        webSocket?.close(1000, "reconnecting")
        webSocket = null
    }

    private fun connectWebSocket() {
        val cfg = Prefs.load(this)
        val wsUrl = cfg.buildBeaconWsUrl()
        if (wsUrl.isEmpty()) {
            SideCenterApp.updateStatus { it.copy(hubConnected = false, lastError = "Hub URL not configured") }
            updateNotification("Hub URL not configured (tap to setup)")
            return
        }

        mainHandler.removeCallbacks(reconnectRunnable)
        client?.dispatcher?.executorService?.shutdown()
        client?.connectionPool?.evictAll()
        val ok = buildOkHttpClient(cfg.trustSelfSigned)
        client = ok

        val req = Request.Builder().url(wsUrl).build()
        Log.i(TAG, "Connecting beacon WebSocket: $wsUrl")
        webSocket = ok.newWebSocket(req, object : WebSocketListener() {
            override fun onOpen(ws: WebSocket, response: Response) {
                mainHandler.post {
                    if (destroyed || ws !== webSocket) return@post
                    SideCenterApp.updateStatus { it.copy(hubConnected = true, lastError = "") }
                    updateNotification("Hub connected · waiting for PC status")
                }
            }

            override fun onMessage(ws: WebSocket, text: String) {
                mainHandler.post {
                    if (destroyed || ws !== webSocket) return@post
                    handleMessage(text)
                }
            }

            override fun onClosed(ws: WebSocket, code: Int, reason: String) {
                mainHandler.post {
                    if (destroyed || ws !== webSocket) return@post
                    onSocketDown("Disconnected ($code)")
                }
            }

            override fun onFailure(ws: WebSocket, t: Throwable, response: Response?) {
                mainHandler.post {
                    if (destroyed || ws !== webSocket) return@post
                    onSocketDown(t.message ?: "Connection failed")
                }
            }
        })
    }

    private fun onSocketDown(reason: String) {
        webSocket = null
        SideCenterApp.updateStatus { it.copy(hubConnected = false, lastError = reason) }
        updateNotification("Reconnecting Hub... ($reason)")
        mainHandler.removeCallbacks(reconnectRunnable)
        mainHandler.postDelayed(reconnectRunnable, 2500L)
    }

    private fun handleMessage(raw: String) {
        try {
            val obj = JSONObject(raw)
            if (obj.optString("type") != "pc_status") return
            val payload = obj.optJSONObject("payload") ?: return
            val connected = payload.optBoolean("connected", false)
            handlePcStatus(connected)
        } catch (e: Exception) {
            Log.w(TAG, "Malformed beacon message: ${e.message}")
        }
    }

    private fun handlePcStatus(connected: Boolean) {
        val prev = lastPcConnected
        lastPcConnected = connected
        SideCenterApp.updateStatus { it.copy(pcConnected = connected) }
        updateNotification(if (connected) "Hub connected · PC ONLINE" else "Hub connected · PC OFFLINE")

        val cfg = Prefs.load(this)
        if (connected) {
            mainHandler.removeCallbacks(sleepRunnable)
            val pm = getSystemService(PowerManager::class.java)
            val screenOff = !pm.isInteractive
            if (prev != true || screenOff || !MainActivity.isDisplayActive()) {
                wakeDisplay()
            }
        } else if (cfg.autoSleepEnabled) {
            mainHandler.removeCallbacks(sleepRunnable)
            mainHandler.postDelayed(sleepRunnable, cfg.sleepDelaySec * 1000L)
        }
    }

    @Suppress("DEPRECATION")
    private fun wakeDisplay() {
        Log.i(TAG, "Waking screen and launching MainActivity")
        val pm = getSystemService(PowerManager::class.java)
        try {
            val wl = pm.newWakeLock(
                PowerManager.SCREEN_BRIGHT_WAKE_LOCK or
                    PowerManager.ACQUIRE_CAUSES_WAKEUP or
                    PowerManager.ON_AFTER_RELEASE,
                "sidecenter:wake"
            )
            wl.acquire(5000L)
        } catch (e: Exception) {
            Log.w(TAG, "Failed to acquire wake lock: ${e.message}")
        }

        // If MainActivity is already alive, immediately resume GeckoView and keep-screen-on.
        MainActivity.requestWakeIfOpen()

        // Use FullScreenIntent notification (Android 10/11+ sanctioned way to wake & launch over lockscreen).
        postWakeFullScreenIntent()

        val cfg = Prefs.load(this)
        val km = getSystemService(KeyguardManager::class.java)
        if (cfg.autoSwipeUnlock && km != null && km.isKeyguardLocked) {
            mainHandler.postDelayed({
                if (destroyed) return@postDelayed
                if (km.isKeyguardLocked) {
                    Log.i(TAG, "Dispatching accessibility swipe-up to unlock")
                    ScreenLockAccessibilityService.swipeUpToUnlock()
                }
            }, 500L)

            mainHandler.postDelayed({
                if (destroyed) return@postDelayed
                if (km.isKeyguardLocked) {
                    Log.i(TAG, "Retrying accessibility swipe-up to unlock")
                    ScreenLockAccessibilityService.swipeUpToUnlock()
                }
                MainActivity.requestWakeIfOpen()
                cancelWakeNotification(this)
            }, 1300L)
        } else {
            mainHandler.postDelayed({
                cancelWakeNotification(this)
            }, 2000L)
        }
    }

    private fun postWakeFullScreenIntent() {
        val wakeIntent = Intent(this, MainActivity::class.java).apply {
            action = MainActivity.ACTION_WAKE_DISPLAY
            addFlags(
                Intent.FLAG_ACTIVITY_NEW_TASK or
                    Intent.FLAG_ACTIVITY_SINGLE_TOP or
                    Intent.FLAG_ACTIVITY_REORDER_TO_FRONT
            )
        }
        val pi = PendingIntent.getActivity(
            this,
            2,
            wakeIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        val notif = NotificationCompat.Builder(this, WAKE_CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_stat_sidecenter)
            .setContentTitle("SideCenter")
            .setContentText("PC Online · Waking Display")
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setCategory(NotificationCompat.CATEGORY_CALL)
            .setSilent(true)
            .setAutoCancel(true)
            .setFullScreenIntent(pi, true)
            .build()

        val nm = getSystemService(NotificationManager::class.java)
        nm.notify(WAKE_NOTIF_ID, notif)

        // Also attempt direct startActivity safely (succeeds when unlocked or permitted by ROM).
        try {
            startActivity(wakeIntent)
        } catch (e: Exception) {
            Log.i(TAG, "Direct startActivity blocked by OS (using FullScreenIntent): ${e.message}")
        }
    }

    companion object {
        private const val TAG = "SideCenterBeacon"
        private const val CHANNEL_ID = "sidecenter_beacon"
        private const val WAKE_CHANNEL_ID = "sidecenter_wake"
        private const val NOTIF_ID = 1001
        private const val WAKE_NOTIF_ID = 1002
        const val ACTION_RELOAD = "top.sidecenter.display.ACTION_RELOAD"
        const val ACTION_STOP = "top.sidecenter.display.ACTION_STOP"

        fun start(context: Context, reload: Boolean = false) {
            val intent = Intent(context, BeaconService::class.java).apply {
                if (reload) action = ACTION_RELOAD
            }
            context.startForegroundService(intent)
        }

        fun cancelWakeNotification(context: Context) {
            val nm = context.getSystemService(NotificationManager::class.java)
            nm?.cancel(WAKE_NOTIF_ID)
        }
    }
}
