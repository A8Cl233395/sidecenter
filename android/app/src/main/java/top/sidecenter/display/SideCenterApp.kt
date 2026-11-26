package top.sidecenter.display

import android.app.Application
import java.util.concurrent.CopyOnWriteArraySet

data class RuntimeStatus(
    val serviceRunning: Boolean = false,
    val hubConnected: Boolean = false,
    val pcConnected: Boolean = false,
    val lastError: String = "",
)

class SideCenterApp : Application() {
    companion object {
        @Volatile
        var status: RuntimeStatus = RuntimeStatus()
            private set

        private val listeners = CopyOnWriteArraySet<(RuntimeStatus) -> Unit>()

        fun updateStatus(transform: (RuntimeStatus) -> RuntimeStatus) {
            val next = transform(status)
            if (next == status) return
            status = next
            for (l in listeners) {
                l(next)
            }
        }

        fun addStatusListener(listener: (RuntimeStatus) -> Unit) {
            listeners.add(listener)
            listener(status)
        }

        fun removeStatusListener(listener: (RuntimeStatus) -> Unit) {
            listeners.remove(listener)
        }
    }
}
