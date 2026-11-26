package top.sidecenter.display

import android.accessibilityservice.AccessibilityService
import android.accessibilityservice.GestureDescription
import android.graphics.Path
import android.graphics.Point
import android.util.Log
import android.view.WindowManager
import android.view.accessibility.AccessibilityEvent

class ScreenLockAccessibilityService : AccessibilityService() {

    override fun onServiceConnected() {
        super.onServiceConnected()
        instance = this
    }

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        // Intentionally unused: this service only invokes lock screen & unlock swipe gesture.
    }

    override fun onInterrupt() {
        // No-op.
    }

    override fun onDestroy() {
        if (instance === this) {
            instance = null
        }
        super.onDestroy()
    }

    @Suppress("DEPRECATION")
    private fun performSwipeUp(): Boolean {
        val wm = getSystemService(WindowManager::class.java)
        val size = Point()
        wm?.defaultDisplay?.getRealSize(size)
        val w = if (size.x > 0) size.x.toFloat() else resources.displayMetrics.widthPixels.toFloat()
        val h = if (size.y > 0) size.y.toFloat() else resources.displayMetrics.heightPixels.toFloat()
        if (w <= 0f || h <= 0f) return false

        val path = Path().apply {
            moveTo(w * 0.5f, h * 0.85f)
            lineTo(w * 0.5f, h * 0.20f)
        }
        val stroke = GestureDescription.StrokeDescription(path, 0L, 300L)
        val gesture = GestureDescription.Builder().addStroke(stroke).build()
        val ok = dispatchGesture(gesture, object : GestureResultCallback() {
            override fun onCompleted(gestureDescription: GestureDescription?) {
                Log.i("SideCenterBeacon", "Swipe-up gesture completed (${w.toInt()}x${h.toInt()})")
            }

            override fun onCancelled(gestureDescription: GestureDescription?) {
                Log.w("SideCenterBeacon", "Swipe-up gesture cancelled")
            }
        }, null)
        Log.i("SideCenterBeacon", "dispatchGesture returned=$ok (${w.toInt()}x${h.toInt()})")
        return ok
    }

    companion object {
        @Volatile
        private var instance: ScreenLockAccessibilityService? = null

        fun isEnabled(): Boolean = instance != null

        fun lockScreen(): Boolean {
            val svc = instance ?: return false
            return svc.performGlobalAction(GLOBAL_ACTION_LOCK_SCREEN)
        }

        fun swipeUpToUnlock(): Boolean {
            val svc = instance ?: return false
            return svc.performSwipeUp()
        }
    }
}
