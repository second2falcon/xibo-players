package io.github.second2falcon.openplayer

import android.app.Activity
import android.content.Intent
import android.os.Bundle
import android.text.InputType
import android.util.Log
import android.util.TypedValue
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL

/**
 * CMS connection screen: an activation code for the CMS "Add Display via code" flow,
 * with the manual address/key form underneath as a fallback.
 */
class ConfigActivity : Activity() {
    @Volatile private var active = true

    override fun onDestroy() {
        active = false
        super.onDestroy()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Watchdog.disarm(this)
        // A device admin can't be uninstalled; this lets go of it first:
        // adb shell am start -n io.github.second2falcon.openplayer/.ConfigActivity --ez removeAdmin true
        if (intent.getBooleanExtra("removeAdmin", false)) {
            (getSystemService(DEVICE_POLICY_SERVICE) as android.app.admin.DevicePolicyManager)
                .removeActiveAdmin(Power.admin(this))
        }
        val cfg = Config(this)

        fun field(hint: String, value: String, type: Int = InputType.TYPE_CLASS_TEXT) =
            EditText(this).apply { this.hint = hint; setText(value); inputType = type; setSingleLine() }

        // Extras only pre-fill (typing on a TV remote is slow); Save still needs a press:
        // adb shell am start -n io.github.second2falcon.openplayer/.ConfigActivity --es cmsUrl https://cms --es serverKey KEY --es displayName Lobby
        fun extra(k: String, d: String) = intent.getStringExtra(k) ?: d
        val url = field("CMS address, e.g. https://cms.example.com", extra("cmsUrl", cfg.cmsUrl), InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI)
        val key = field("CMS key", extra("serverKey", cfg.serverKey))
        val name = field("Display name", extra("displayName", cfg.displayName))
        val save = Button(this).apply { text = "Save and connect" }
        val codeView = TextView(this).apply {
            text = "Getting an activation code..."
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 22f)
            setPadding(0, 0, 0, 32)
        }

        setContentView(LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(48, 48, 48, 48)
            addView(codeView)
            addView(TextView(this@ConfigActivity).apply {
                text = "Or enter the details by hand. Hardware key: ${cfg.hardwareKey}"
            })
            listOf(url, key, name, save).forEach(::addView)
        })
        url.requestFocus()

        save.setOnClickListener {
            if (!url.text.startsWith("http")) {
                Toast.makeText(this, "CMS address must start with http:// or https://", Toast.LENGTH_LONG).show()
                return@setOnClickListener
            }
            connect(cfg, url.text.toString(), key.text.toString(), name.text.toString())
        }

        Thread { pollActivationCode(cfg, codeView) }.start()
    }

    private fun connect(cfg: Config, cmsUrl: String, cmsKey: String, displayName: String) {
        cfg.cmsUrl = cmsUrl
        cfg.serverKey = cmsKey
        cfg.displayName = displayName
        Thread { Core.restart(applicationContext) }.start()
        startActivity(Intent(this, MainActivity::class.java))
        finish()
    }

    /**
     * Xibo's hosted activation service, the same one the official players use (see
     * electron-player ConfigHandler.ts). The player gets a code, the CMS operator types it in
     * Displays > Add Display, the CMS posts its address and key to the service, and the player
     * picks them up here. The key comes back as "key||code" so the CMS can apply the
     * Add Display settings on first registration; the CMS accepts it like that on every call.
     */
    private fun pollActivationCode(cfg: Config, view: TextView) {
        fun show(s: String) = runOnUiThread { view.text = s }
        while (active) {
            try {
                val gen = http("POST", "$ACTIVATION/generateCode", JSONObject()
                    .put("hardwareId", cfg.hardwareKey)
                    .put("type", "android")
                    .put("version", packageManager.getPackageInfo(packageName, 0).versionName)
                    .toString())
                val userCode = gen.getString("user_code")
                val deviceCode = gen.getString("device_code")
                show("Activation code: $userCode\nIn the CMS go to Displays > Add Display and enter this code.")
                while (active) {
                    Thread.sleep(POLL_MS)
                    val d = http("GET", "$ACTIVATION/getDetails?user_code=$userCode&device_code=$deviceCode", null)
                    if (d.has("message")) continue // not claimed yet
                    val cmsUrl = d.getString("cmsAddress")
                    val cmsKey = d.getString("cmsKey")
                    runOnUiThread { if (active) connect(cfg, cmsUrl.trimEnd('/'), cmsKey, cfg.displayName) }
                    return
                }
            } catch (e: Exception) {
                // Expired code or no network: get a fresh code after a pause.
                Log.w("XiboConfig", "activation code", e)
                show("Activation code unavailable (no internet?). Retrying...\nYou can still enter the details below.")
                try { Thread.sleep(POLL_MS) } catch (_: InterruptedException) { return }
            }
        }
    }

    private fun http(method: String, url: String, json: String?): JSONObject {
        val c = URL(url).openConnection() as HttpURLConnection
        c.requestMethod = method
        c.connectTimeout = 10_000
        c.readTimeout = 10_000
        if (json != null) {
            c.doOutput = true
            c.setRequestProperty("Content-Type", "application/json")
            c.outputStream.use { it.write(json.toByteArray()) }
        }
        try {
            if (c.responseCode !in 200..299) throw java.io.IOException("HTTP ${c.responseCode} from $url")
            return JSONObject(c.inputStream.bufferedReader().readText())
        } finally {
            c.disconnect()
        }
    }

    companion object {
        private const val ACTIVATION = "https://auth.signlicence.co.uk"
        private const val POLL_MS = 12_500L // Electron's interval
    }
}
