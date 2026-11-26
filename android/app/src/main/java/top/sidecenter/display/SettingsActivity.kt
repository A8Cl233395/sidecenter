package top.sidecenter.display

import android.annotation.SuppressLint
import android.content.Intent
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Bundle
import android.os.PowerManager
import android.provider.Settings
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.widget.Button
import android.widget.CheckBox
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AppCompatActivity

class SettingsActivity : AppCompatActivity() {

    private lateinit var statusView: TextView
    private lateinit var hubUrlInput: EditText
    private lateinit var tokenInput: EditText
    private lateinit var sleepDelayInput: EditText
    private lateinit var autoSleepCheck: CheckBox
    private lateinit var autoSwipeUnlockCheck: CheckBox
    private lateinit var trustSelfSignedCheck: CheckBox

    private val statusListener: (RuntimeStatus) -> Unit = { st ->
        runOnUiThread { renderStatus(st) }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(buildUi())

        val cfg = Prefs.load(this)
        hubUrlInput.setText(cfg.hubUrl)
        tokenInput.setText(cfg.token)
        sleepDelayInput.setText(cfg.sleepDelaySec.toString())
        autoSleepCheck.isChecked = cfg.autoSleepEnabled
        autoSwipeUnlockCheck.isChecked = cfg.autoSwipeUnlock
        trustSelfSignedCheck.isChecked = cfg.trustSelfSigned
    }

    override fun onResume() {
        super.onResume()
        SideCenterApp.addStatusListener(statusListener)
    }

    override fun onPause() {
        SideCenterApp.removeStatusListener(statusListener)
        super.onPause()
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()

    private fun sharpBox(bg: Int, border: Int = Color.parseColor("#2B2B2B")): GradientDrawable =
        GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = 0f
            setColor(bg)
            setStroke(dp(1), border)
        }

    private fun buildUi(): View {
        val bg = Color.parseColor("#1F1F1F")
        val panel = Color.parseColor("#181818")
        val panel2 = Color.parseColor("#2A2D2E")
        val textPrimary = Color.parseColor("#CCCCCC")
        val textMuted = Color.parseColor("#888888")
        val accent = Color.parseColor("#0078D4")

        val scroll = ScrollView(this).apply {
            setBackgroundColor(bg)
            isFillViewport = true
        }

        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(20), dp(20), dp(28))
        }

        fun addLabel(text: String) {
            root.addView(TextView(this).apply {
                this.text = text
                setTextColor(textMuted)
                textSize = 11f
                typeface = Typeface.MONOSPACE
                setPadding(0, dp(12), 0, dp(4))
            })
        }

        fun makeInput(hint: String, inputType: Int): EditText = EditText(this).apply {
            this.hint = hint
            setHintTextColor(Color.parseColor("#5A5A5A"))
            setTextColor(textPrimary)
            textSize = 14f
            typeface = Typeface.MONOSPACE
            this.inputType = inputType
            background = sharpBox(panel)
            setPadding(dp(12), dp(10), dp(12), dp(10))
        }

        fun makeButton(label: String, bgColor: Int, onClick: () -> Unit): Button = Button(this).apply {
            text = label
            setTextColor(Color.WHITE)
            textSize = 13f
            typeface = Typeface.MONOSPACE
            isAllCaps = true
            background = sharpBox(bgColor, bgColor)
            setPadding(dp(14), dp(12), dp(14), dp(12))
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply { topMargin = dp(10) }
            setOnClickListener { onClick() }
        }

        // Header
        root.addView(TextView(this).apply {
            text = "SIDECENTER // ANDROID DISPLAY"
            setTextColor(Color.WHITE)
            textSize = 16f
            typeface = Typeface.MONOSPACE
            setPadding(0, 0, 0, dp(10))
        })

        // Status panel
        statusView = TextView(this).apply {
            setTextColor(textPrimary)
            textSize = 12f
            typeface = Typeface.MONOSPACE
            background = sharpBox(panel)
            setPadding(dp(12), dp(10), dp(12), dp(10))
        }
        root.addView(statusView)

        // Hub URL
        addLabel("HUB URL (e.g. http://192.168.1.100:8090 or https://host:8090)")
        hubUrlInput = makeInput("http://192.168.1.100:8090", InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI)
        root.addView(hubUrlInput)

        // Token
        addLabel("AUTH TOKEN (OPTIONAL)")
        tokenInput = makeInput("Leave blank if auth disabled", InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD)
        root.addView(tokenInput)

        // Sleep delay
        addLabel("PC OFFLINE SLEEP DELAY (SECONDS)")
        sleepDelayInput = makeInput("8", InputType.TYPE_CLASS_NUMBER)
        root.addView(sleepDelayInput)

        // Checkboxes
        autoSleepCheck = CheckBox(this).apply {
            text = "Auto lock screen when PC goes offline"
            setTextColor(textPrimary)
            textSize = 13f
            setPadding(dp(6), dp(12), 0, dp(4))
        }
        root.addView(autoSleepCheck)

        autoSwipeUnlockCheck = CheckBox(this).apply {
            text = "Auto swipe-up to unlock when waking on lockscreen"
            setTextColor(textPrimary)
            textSize = 13f
            setPadding(dp(6), dp(4), 0, dp(4))
        }
        root.addView(autoSwipeUnlockCheck)

        trustSelfSignedCheck = CheckBox(this).apply {
            text = "Trust self-signed TLS cert (Beacon WebSocket)"
            setTextColor(textPrimary)
            textSize = 13f
            setPadding(dp(6), dp(4), 0, dp(8))
        }
        root.addView(trustSelfSignedCheck)

        // Primary action
        root.addView(makeButton("Save & Open Display", accent) { saveAndLaunch() })

        // Permission helpers
        root.addView(makeButton("1. Enable Accessibility (Auto Lock)", panel2) {
            startActivity(Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS))
        })

        root.addView(makeButton("2. Disable Battery Optimization", panel2) {
            requestIgnoreBatteryOptimization()
        })

        root.addView(makeButton("Test Hardware Lock Screen", panel2) {
            if (!ScreenLockAccessibilityService.lockScreen()) {
                Toast.makeText(this, "Please enable 'SideCenter 自动熄屏' in Accessibility first", Toast.LENGTH_LONG).show()
            }
        })

        // Tip
        root.addView(TextView(this).apply {
            text = "Tip: Set Android screen lock to 'None' or 'Swipe' (no PIN) for automatic wake & unlock. Press Back in display mode to return here."
            setTextColor(textMuted)
            textSize = 11f
            gravity = Gravity.START
            setPadding(0, dp(14), 0, 0)
        })

        scroll.addView(root)
        return scroll
    }

    private fun renderStatus(st: RuntimeStatus) {
        val pm = getSystemService(PowerManager::class.java)
        val batteryOk = pm?.isIgnoringBatteryOptimizations(packageName) == true
        val accOk = ScreenLockAccessibilityService.isEnabled()

        val lines = buildList {
            add("HUB     : ${if (st.hubConnected) "ONLINE" else "OFFLINE"}")
            add("PC      : ${if (st.pcConnected) "ONLINE" else "OFFLINE"}")
            add("LOCK ACC: ${if (accOk) "ENABLED" else "NOT ENABLED"}")
            add("BATTERY : ${if (batteryOk) "UNRESTRICTED" else "OPTIMIZED (DISABLE THIS)"}")
            if (st.lastError.isNotBlank()) {
                add("ERROR   : ${st.lastError}")
            }
        }
        statusView.text = lines.joinToString("\n")
    }

    private fun saveAndLaunch() {
        val url = hubUrlInput.text.toString().trim()
        if (url.isEmpty()) {
            Toast.makeText(this, "Hub URL is required", Toast.LENGTH_SHORT).show()
            return
        }
        val delay = sleepDelayInput.text.toString().toIntOrNull()?.coerceIn(1, 300) ?: 8
        val cfg = AppConfig(
            hubUrl = url,
            token = tokenInput.text.toString().trim(),
            autoSleepEnabled = autoSleepCheck.isChecked,
            autoSwipeUnlock = autoSwipeUnlockCheck.isChecked,
            sleepDelaySec = delay,
            trustSelfSigned = trustSelfSignedCheck.isChecked,
        )
        Prefs.save(this, cfg)
        BeaconService.start(this, reload = true)

        val intent = Intent(this, MainActivity::class.java).apply {
            action = MainActivity.ACTION_WAKE_DISPLAY
            putExtra(MainActivity.EXTRA_FORCE_RELOAD, true)
            addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        }
        startActivity(intent)
        finish()
    }

    @SuppressLint("BatteryLife")
    private fun requestIgnoreBatteryOptimization() {
        val pm = getSystemService(PowerManager::class.java)
        if (pm?.isIgnoringBatteryOptimizations(packageName) == true) {
            Toast.makeText(this, "Already unrestricted", Toast.LENGTH_SHORT).show()
            return
        }
        try {
            val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS).apply {
                data = Uri.parse("package:$packageName")
            }
            startActivity(intent)
        } catch (_: Exception) {
            startActivity(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
        }
    }
}
