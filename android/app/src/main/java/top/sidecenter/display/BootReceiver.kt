package top.sidecenter.display

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        if (intent?.action != Intent.ACTION_BOOT_COMPLETED) return
        val cfg = Prefs.load(context)
        if (cfg.isConfigured) {
            BeaconService.start(context)
        }
    }
}
