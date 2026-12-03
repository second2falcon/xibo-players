package org.xibo.player

import android.app.Activity
import android.content.Intent
import android.os.Bundle
import android.text.InputType
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast

/** Minimal CMS connection form. */
class ConfigActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val cfg = Config(this)

        fun field(hint: String, value: String, type: Int = InputType.TYPE_CLASS_TEXT) =
            EditText(this).apply { this.hint = hint; setText(value); inputType = type; setSingleLine() }

        // Extras only pre-fill (typing on a TV remote is slow); Save still needs a press:
        // adb shell am start -n org.xibo.player/.ConfigActivity --es cmsUrl https://cms --es serverKey KEY --es displayName Lobby
        fun extra(k: String, d: String) = intent.getStringExtra(k) ?: d
        val url = field("CMS address, e.g. https://cms.example.com", extra("cmsUrl", cfg.cmsUrl), InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI)
        val key = field("CMS key", extra("serverKey", cfg.serverKey))
        val name = field("Display name", extra("displayName", cfg.displayName))
        val save = Button(this).apply { text = "Save and connect" }

        setContentView(LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(48, 48, 48, 48)
            addView(TextView(this@ConfigActivity).apply {
                text = "Hardware key: ${cfg.hardwareKey}\nAuthorise this display in the CMS after connecting."
            })
            listOf(url, key, name, save).forEach(::addView)
        })
        url.requestFocus()

        save.setOnClickListener {
            if (!url.text.startsWith("http")) {
                Toast.makeText(this, "CMS address must start with http:// or https://", Toast.LENGTH_LONG).show()
                return@setOnClickListener
            }
            cfg.cmsUrl = url.text.toString()
            cfg.serverKey = key.text.toString()
            cfg.displayName = name.text.toString()
            Thread { Core.restart(applicationContext) }.start()
            startActivity(Intent(this, MainActivity::class.java))
            finish()
        }
    }
}
