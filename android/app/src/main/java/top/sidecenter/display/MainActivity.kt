package top.sidecenter.display

import android.app.KeyguardManager
import android.content.Intent
import android.graphics.Color
import android.os.Bundle
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.WindowManager
import android.widget.FrameLayout
import android.widget.TextView
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat

class MainActivity : AppCompatActivity() {

    private lateinit var rootContainer: FrameLayout
    private lateinit var engine: DisplayEngine
    private lateinit var sleepNotice: TextView

    private var sleeping = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setShowWhenLocked(true)
        setTurnScreenOn(true)

        rootContainer = FrameLayout(this).apply {
            setBackgroundColor(Color.BLACK)
        }
        engine = DisplayEngineFactory.create(this)
        engine.view.layoutParams = FrameLayout.LayoutParams(
            FrameLayout.LayoutParams.MATCH_PARENT,
            FrameLayout.LayoutParams.MATCH_PARENT
        )
        sleepNotice = TextView(this).apply {
            text = "PC OFFLINE · STANDBY\n(Press Back for Settings)"
            setTextColor(Color.parseColor("#444444"))
            textSize = 12f
            gravity = Gravity.CENTER
            visibility = View.GONE
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT
            )
        }

        rootContainer.addView(engine.view)
        rootContainer.addView(sleepNotice)
        setContentView(rootContainer)

        ViewCompat.setOnApplyWindowInsetsListener(rootContainer) { v, insets ->
            val cutout = insets.getInsets(WindowInsetsCompat.Type.displayCutout())
            val hPad = maxOf(cutout.left, cutout.right)
            val vPad = maxOf(cutout.top, cutout.bottom)
            v.setPadding(hPad, vPad, hPad, vPad)
            insets
        }
        ViewCompat.requestApplyInsets(rootContainer)

        activeInstance = this
        applyImmersiveMode()

        val cfg = Prefs.load(this)
        if (!cfg.isConfigured) {
            startActivity(Intent(this, SettingsActivity::class.java))
            return
        }

        BeaconService.start(this)
        handleIntentAction(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleIntentAction(intent)
    }

    override fun onResume() {
        super.onResume()
        activeInstance = this
        applyImmersiveMode()
        val cfg = Prefs.load(this)
        if (cfg.isConfigured && !sleeping) {
            engine.onResume()
            engine.load(cfg.buildWebUrl(), forceReload = false)
        }
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) applyImmersiveMode()
    }

    override fun onDestroy() {
        if (activeInstance === this) {
            activeInstance = null
        }
        engine.destroy()
        super.onDestroy()
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        startActivity(Intent(this, SettingsActivity::class.java))
    }

    override fun onKeyLongPress(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_VOLUME_DOWN) {
            startActivity(Intent(this, SettingsActivity::class.java))
            return true
        }
        return super.onKeyLongPress(keyCode, event)
    }

    private fun handleIntentAction(intent: Intent?) {
        val forceReload = intent?.getBooleanExtra(EXTRA_FORCE_RELOAD, false) == true
        when (intent?.action) {
            ACTION_SLEEP_DISPLAY -> enterSleepMode()
            ACTION_WAKE_DISPLAY -> wakeAndDisplay(forceReload)
            else -> wakeAndDisplay(forceReload)
        }
    }

    private fun wakeAndDisplay(forceReload: Boolean = false) {
        sleeping = false
        BeaconService.cancelWakeNotification(this)
        dismissKeyguardIfPossible()
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        applyImmersiveMode()

        sleepNotice.visibility = View.GONE
        engine.view.visibility = View.VISIBLE

        val cfg = Prefs.load(this)
        if (cfg.isConfigured) {
            engine.load(cfg.buildWebUrl(), forceReload = forceReload)
        }
    }

    private fun enterSleepMode() {
        sleeping = true
        window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        engine.sleep()
        engine.view.visibility = View.INVISIBLE
        sleepNotice.visibility = View.VISIBLE
    }

    private fun dismissKeyguardIfPossible() {
        val km = getSystemService(KeyguardManager::class.java)
        if (km != null && km.isKeyguardLocked) {
            km.requestDismissKeyguard(this, null)
        }
    }

    @Suppress("DEPRECATION")
    private fun applyImmersiveMode() {
        window.decorView.systemUiVisibility = (
            View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
                or View.SYSTEM_UI_FLAG_LAYOUT_STABLE
                or View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
                or View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
                or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                or View.SYSTEM_UI_FLAG_FULLSCREEN
            )
    }

    companion object {
        const val ACTION_WAKE_DISPLAY = "top.sidecenter.display.ACTION_WAKE_DISPLAY"
        const val ACTION_SLEEP_DISPLAY = "top.sidecenter.display.ACTION_SLEEP_DISPLAY"
        const val EXTRA_FORCE_RELOAD = "force_reload"

        @Volatile
        private var activeInstance: MainActivity? = null

        fun isDisplayActive(): Boolean {
            val act = activeInstance ?: return false
            return !act.sleeping && act.engine.isActive()
        }

        fun requestSleepIfOpen() {
            val act = activeInstance ?: return
            act.runOnUiThread {
                act.enterSleepMode()
            }
        }

        fun requestWakeIfOpen(): Boolean {
            val act = activeInstance ?: return false
            act.runOnUiThread {
                act.wakeAndDisplay()
            }
            return true
        }
    }
}
