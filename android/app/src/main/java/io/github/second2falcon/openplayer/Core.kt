package io.github.second2falcon.openplayer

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

    /** Shows a one-line status on screen (null hides it); set by MainActivity. */
    @Volatile var showStatus: ((String?) -> Unit)? = null

    /** Applies a screen rotation in degrees from the CMS; set by MainActivity. */
    @Volatile var rotate: ((Int) -> Unit)? = null

    /** Grabs the screen as JPEG; set by MainActivity. */
    @Volatile var screenshot: (() -> ByteArray?)? = null

    private var running = false
    private var appCtx: Context? = null

    /** Never throws: failures are logged and shown on screen. */
    @Synchronized
    fun start(ctx: Context) {
        if (running) return
        appCtx = ctx.applicationContext
        val cfg = Config(ctx)
        if (!cfg.isConfigured) return
        Log.i(TAG, "starting core for ${cfg.cmsUrl}")
        try {
            val webDir = copyWebAssets(ctx)
            val libDir = File(ctx.filesDir, "library").apply { mkdirs() }
            val json = cfg.toCoreJson(webDir.absolutePath, libDir.absolutePath)
            // ponytail: Stop() doesn't wait for the old server to release the port, so retry briefly.
            for (attempt in 1..10) {
                try {
                    Mobile.start(json, libDir.absolutePath, this)
                    running = true
                    Log.i(TAG, "core started")
                    reportCrashes(ctx)
                    showStatus?.invoke("Connecting to ${cfg.cmsUrl}...")
                    return
                } catch (e: Exception) {
                    if (attempt == 10) throw e
                    Log.w(TAG, "core start attempt $attempt failed: ${e.message}")
                    Thread.sleep(1000)
                }
            }
        } catch (e: Exception) {
            Log.e(TAG, "core failed to start", e)
            showStatus?.invoke("Player core failed to start: ${e.message}")
        }
    }

    @Synchronized
    fun restart(ctx: Context) {
        if (running) Mobile.stop()
        running = false
        start(ctx)
    }

    fun collectNow() = Mobile.collectNow()

    /** Tells the CMS (display faults) when the watchdog sees a crash burst; no-op otherwise. */
    fun reportCrashes(ctx: Context) {
        val warning = Watchdog.warning(ctx) ?: return
        if (!running) return // Core.start reports it once the core is up
        try {
            Mobile.reportFault(1004, warning) // 1004 = general error, as in electron-player Faults.ts
        } catch (e: Exception) {
            Log.w(TAG, "reportFault failed", e)
        }
    }

    override fun onLayouts(json: String) {
        layoutsJson = json
        push?.invoke("window.xiboPlayer && xiboPlayer.onLayouts($json)")
    }

    override fun onXmr(action: String, json: String) {
        Log.i(TAG, "XMR $action $json")
        if (action == "screenShot") screenshot?.invoke()?.let { Mobile.submitScreenshot(it) }
        push?.invoke("window.xiboPlayer && xiboPlayer.onXmr(${JSONObject.quote(action)}, $json)")
    }

    override fun onPower(json: String) {
        val ctx = appCtx ?: return
        val error = Power.set(ctx, JSONObject(json).optBoolean("on", true)) ?: return
        try {
            Mobile.reportFault(1004, error) // shows in the CMS display's faults
        } catch (e: Exception) {
            Log.w(TAG, "reportFault failed", e)
        }
    }

    override fun onLog(line: String) {
        Log.i("XiboGo", line)
    }

    override fun onStatus(json: String) {
        Log.i(TAG, "status $json")
        // Keep the CMS state visible until the display is READY (e.g. WAITING = not authorised yet).
        val o = JSONObject(json)
        val code = o.optString("code")
        if (o.has("rotation")) rotate?.invoke(o.getInt("rotation"))
        showStatus?.invoke(if (code == "READY") null else "CMS: $code ${o.optString("message")}")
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
