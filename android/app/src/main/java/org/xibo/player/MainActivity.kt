package org.xibo.player

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.view.KeyEvent
import android.view.View
import android.view.WindowManager
import android.webkit.ConsoleMessage
import android.webkit.JavascriptInterface
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient

/** Full-screen WebView running XLR, fed by the Go core. */
class MainActivity : Activity() {
    private lateinit var web: WebView
    private val ui = Handler(Looper.getMainLooper())
    private val url = "http://localhost:${Config.PORT}/"

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (!Config(this).isConfigured) {
            startActivity(Intent(this, ConfigActivity::class.java))
            finish()
            return
        }
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)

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
        }
        setContentView(web)

        Core.push = { js -> ui.post { web.evaluateJavascript(js, null) } }
        Thread {
            try {
                Core.start(applicationContext)
            } catch (e: Exception) {
                Log.e("XiboCore", "core failed to start", e)
            }
            ui.post { web.loadUrl(url) }
        }.start()
    }

    override fun onResume() {
        super.onResume()
        @Suppress("DEPRECATION")
        window.decorView.systemUiVisibility = (View.SYSTEM_UI_FLAG_FULLSCREEN
            or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION or View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY)
    }

    override fun onDestroy() {
        Core.push = null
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
