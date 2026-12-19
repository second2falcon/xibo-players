package io.github.second2falcon.openplayer

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.view.KeyEvent
import android.view.View
import android.view.Gravity
import android.view.WindowManager
import android.widget.FrameLayout
import android.widget.TextView
import android.webkit.ConsoleMessage
import android.webkit.RenderProcessGoneDetail
import android.webkit.JavascriptInterface
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient

/** Full-screen WebView running XLR, fed by the Go core. */
class MainActivity : Activity() {
    private lateinit var web: WebView
    private lateinit var status: TextView
    private lateinit var screen: FrameLayout // web + status bar, rotated as a whole
    private val ui = Handler(Looper.getMainLooper())
    private val url = "http://localhost:${Config.PORT}/"
    @Volatile private var coreStatus: String? = "Starting..."
    private val heartbeat = object : Runnable {
        override fun run() {
            Watchdog.arm(this@MainActivity)
            showStatus() // lets an old crash warning expire
            ui.postDelayed(this, 60_000)
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (!Config(this).isConfigured) {
            startActivity(Intent(this, ConfigActivity::class.java))
            finish()
            return
        }
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        Power.keepCpuAwake(applicationContext) // the player keeps running while the TV is off
        Watchdog.installCrashHandler(applicationContext)
        // The alarm only fires if the process died without re-arming it, so this launch follows a crash.
        if (intent.getBooleanExtra(Watchdog.EXTRA_RELAUNCH, false)) {
            Watchdog.recordCrash(this, "player restarted by watchdog")
        }

        web = WebView(this)
        web.settings.javaScriptEnabled = true
        web.settings.domStorageEnabled = true
        web.settings.mediaPlaybackRequiresUserGesture = false
        web.addJavascriptInterface(Bridge(), "Android")
        web.webChromeClient = object : WebChromeClient() {
            override fun onConsoleMessage(m: ConsoleMessage): Boolean {
                Log.d("XiboWeb", "${m.message()} (${m.sourceId()}:${m.lineNumber()})")
                return true
            }
        }
        web.webViewClient = object : WebViewClient() {
            override fun onReceivedError(v: WebView, req: WebResourceRequest, err: WebResourceError) {
                // The core's server may not be listening yet; retry the page itself only.
                if (req.isForMainFrame) ui.postDelayed({ web.loadUrl(url) }, 3000)
            }

            // The WebView renderer can die (out of memory on 1 GB sticks, GPU trouble). Without
            // this the whole app is killed with it; instead rebuild the activity and carry on.
            override fun onRenderProcessGone(v: WebView, detail: RenderProcessGoneDetail): Boolean {
                Log.e("XiboWeb", "renderer gone, crashed=${detail.didCrash()}; recreating")
                Watchdog.recordCrash(this@MainActivity, "WebView renderer gone (crashed=${detail.didCrash()})")
                Thread { Core.reportCrashes(applicationContext) }.start()
                (web.parent as? FrameLayout)?.removeView(web) // onDestroy destroys it
                ui.post { recreate() }
                return true
            }
        }
        status = TextView(this).apply {
            setBackgroundColor(0xAA000000.toInt())
            setTextColor(0xFFFFFFFF.toInt())
            setPadding(24, 12, 24, 12)
        }
        screen = FrameLayout(this).apply {
            addView(web)
            addView(status, FrameLayout.LayoutParams(-2, -2, Gravity.BOTTOM or Gravity.START))
        }
        setContentView(FrameLayout(this).apply {
            addView(screen)
            addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ -> layoutScreen() }
        })
        Core.rotate = { deg -> ui.post { rotate(deg) } }
        Core.showStatus = { s -> coreStatus = s; ui.post { showStatus() } }
        showStatus()
        ui.post(heartbeat)

        Core.push = { js -> ui.post { web.evaluateJavascript(js, null) } }
        Core.screenshot = ::grabScreen
        Thread {
            Core.start(applicationContext)
            ui.post { web.loadUrl(url) }
        }.start()
    }

    /**
     * Rotation is done in-app by rotating the view, not with setRequestedOrientation or adb wm tricks:
     * TV sticks (Fire TV in particular) force landscape and ignore orientation requests. The WebView
     * is laid out with swapped width/height for 90/270, so XLR sees a real portrait viewport.
     */
    private fun rotate(deg: Int) {
        val cfg = Config(this)
        if (cfg.rotation == deg) return
        cfg.rotation = deg
        layoutScreen()
        web.reload() // XLR sizes the layout once at start; reload so it fits the new viewport
    }

    private fun layoutScreen() {
        val root = screen.parent as? View ?: return
        val deg = Config(this).rotation
        val swap = deg == 90 || deg == 270
        val w = if (swap) root.height else root.width
        val h = if (swap) root.width else root.height
        val lp = screen.layoutParams as FrameLayout.LayoutParams
        screen.rotation = deg.toFloat()
        if (w == 0 || (lp.width == w && lp.height == h)) return
        // Defer: requesting layout from inside a layout pass is ignored.
        ui.post { screen.layoutParams = FrameLayout.LayoutParams(w, h, Gravity.CENTER) }
    }

    /** Bottom bar: crash warning (if any) and CMS status until READY; hidden when both are empty. */
    private fun showStatus() {
        val text = listOfNotNull(Watchdog.warning(this), coreStatus).joinToString("\n")
        status.text = text
        status.visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
    }

    override fun onResume() {
        super.onResume()
        @Suppress("DEPRECATION")
        window.decorView.systemUiVisibility = (View.SYSTEM_UI_FLAG_FULLSCREEN
            or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION or View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY)
    }

    /**
     * Draws the WebView into a JPEG on the UI thread. ponytail: View.draw misses
     * hardware video surfaces (they come out black); use MediaProjection if that matters.
     */
    private fun grabScreen(): ByteArray? {
        val task = java.util.concurrent.FutureTask {
            val bmp = android.graphics.Bitmap.createBitmap(web.width, web.height, android.graphics.Bitmap.Config.RGB_565)
            web.draw(android.graphics.Canvas(bmp))
            java.io.ByteArrayOutputStream().also {
                bmp.compress(android.graphics.Bitmap.CompressFormat.JPEG, 70, it)
                bmp.recycle()
            }.toByteArray()
        }
        ui.post(task)
        return try { task.get(5, java.util.concurrent.TimeUnit.SECONDS) } catch (e: Exception) { null }
    }

    override fun onDestroy() {
        Core.push = null
        Core.screenshot = null
        Core.showStatus = null
        Core.rotate = null
        ui.removeCallbacks(heartbeat)
        if (::web.isInitialized) web.destroy()
        super.onDestroy()
    }

    /** Menu key (TV remote) or Settings key opens the config screen. */
    override fun onKeyDown(keyCode: Int, event: KeyEvent): Boolean {
        if (keyCode == KeyEvent.KEYCODE_MENU || keyCode == KeyEvent.KEYCODE_SETTINGS) {
            startActivity(Intent(this, ConfigActivity::class.java))
            return true
        }
        return super.onKeyDown(keyCode, event)
    }

    /** Called from the page as window.Android.*. */
    inner class Bridge {
        @JavascriptInterface fun layouts(): String = Core.layoutsJson
        @JavascriptInterface fun collectNow() = Core.collectNow()
    }
}
