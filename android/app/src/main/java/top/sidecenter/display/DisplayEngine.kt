package top.sidecenter.display

import android.view.View

interface DisplayEngine {
    val view: View
    val engineName: String
    fun load(url: String, forceReload: Boolean)
    fun onResume()
    fun sleep()
    fun destroy()
    fun isActive(): Boolean
}
