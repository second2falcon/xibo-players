package org.xibo.player

import android.content.Context
import android.util.Log
import mobile.Listener
import mobile.Mobile
import org.json.JSONObject
import java.io.File

/**
 * Glue to the Go player core (gomobile AAR). The core does XMDS, downloads, schedule,
 * XMR and serves the library + player page on http://localhost:9696/.
 * Callbacks arrive on Go threads; [push] must hop to the UI thread itself.
 */
object Core : Listener {
    private const val TAG = "XiboCore"

    /** Last layouts JSON from the core, so a freshly loaded page can pull it. */
    @Volatile var layoutsJson: String = "null"
        private set

    /** Runs a JS snippet in the player page; set by MainActivity. */
    @Volatile var push: ((String) -> Unit)? = null

    /** Grabs the screen as JPEG; set by MainActivity. */
    @Volatile var screenshot: (() -> ByteArray?)? = null

    private var running = false

    @Synchronized
    fun start(ctx: Context) {
        if (running) return
        val cfg = Config(ctx)
        if (!cfg.isConfigured) return
        val webDir = copyWebAssets(ctx)
        val libDir = File(ctx.filesDir, "library").apply { mkdirs() }
        Mobile.start(cfg.toCoreJson(webDir.absolutePath, libDir.absolutePath), libDir.absolutePath, this)
        running = true
    }

    @Synchronized
    fun restart(ctx: Context) {
        if (running) Mobile.stop()
        running = false
        start(ctx)
    }

    fun collectNow() = Mobile.collectNow()

    override fun onLayouts(json: String) {
        layoutsJson = json
        push?.invoke("window.xiboPlayer && xiboPlayer.onLayouts($json)")
    }

    override fun onXmr(action: String, json: String) {
        Log.i(TAG, "XMR $action $json")
        if (action == "screenShot") screenshot?.invoke()?.let { Mobile.submitScreenshot(it) }
        push?.invoke("window.xiboPlayer && xiboPlayer.onXmr(${JSONObject.quote(action)}, $json)")
    }

    override fun onStatus(json: String) {
        Log.i(TAG, "status $json")
    }

    /** The page (index.html + XLR) ships as assets; copy it fresh so app updates replace it. */
    private fun copyWebAssets(ctx: Context): File {
        val out = File(ctx.filesDir, "web")
        out.deleteRecursively()
        fun copy(path: String, dest: File) {
            val children = ctx.assets.list(path).orEmpty()
            if (children.isEmpty()) {
                dest.parentFile?.mkdirs()
                ctx.assets.open(path).use { i -> dest.outputStream().use { i.copyTo(it) } }
            } else {
                children.forEach { copy("$path/$it", File(dest, it)) }
            }
        }
        copy("web", out)
        return out
    }
}
