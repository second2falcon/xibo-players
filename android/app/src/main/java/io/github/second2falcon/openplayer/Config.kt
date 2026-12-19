package io.github.second2falcon.openplayer

import android.annotation.SuppressLint
import android.content.Context
import android.os.Build
import android.provider.Settings
import org.json.JSONObject
import java.security.MessageDigest
import java.util.UUID

/** Player settings, kept in SharedPreferences. */
class Config(private val ctx: Context) {
    private val prefs = ctx.getSharedPreferences("player", Context.MODE_PRIVATE)

    var cmsUrl: String
        get() = prefs.getString("cmsUrl", "")!!
        set(v) = prefs.edit().putString("cmsUrl", v.trim().trimEnd('/')).apply()
    var serverKey: String
        get() = prefs.getString("serverKey", "")!!
        set(v) = prefs.edit().putString("serverKey", v.trim()).apply()
    var displayName: String
        get() = prefs.getString("displayName", Build.MODEL)!!
        set(v) = prefs.edit().putString("displayName", v.trim()).apply()

    /** Last screen rotation the CMS asked for (0/90/180/270), so the player boots rotated even offline. */
    var rotation: Int
        get() = prefs.getInt("rotation", 0)
        set(v) = prefs.edit().putInt("rotation", v).apply()

    val isConfigured get() = cmsUrl.isNotEmpty() && serverKey.isNotEmpty()

    /** 40 hex chars like Electron's machine-id based key; generated once and kept. */
    val hardwareKey: String get() = once("hardwareKey") { sha1(androidId() + UUID.randomUUID()) }

    /** Random channel the CMS uses to address this display over XMR; generated once and kept. */
    val xmrChannel: String get() = once("xmrChannel") { UUID.randomUUID().toString() }

    fun toCoreJson(webDir: String, libraryDir: String): String = JSONObject()
        .put("cmsUrl", cmsUrl)
        .put("cmsKey", serverKey)
        .put("libraryDir", libraryDir)
        .put("hardwareKey", hardwareKey)
        .put("displayName", displayName)
        .put("xmrChannel", xmrChannel)
        // Registering as android gets the Android display profile (Orientation etc.); WebSocket XMR
        // needs android >= 408. The CMS only records the licence string we report, it enforces nothing;
        // anything but "licensed"/"trial" shows as "not licensed" in the display list.
        .put("clientType", "android")
        .put("clientCode", 408)
        .put("licenceResult", "OSS")
        .put("clientVersion", "android-" + ctx.packageManager.getPackageInfo(ctx.packageName, 0).versionName)
        .put("port", PORT)
        .put("webDir", webDir)
        .toString()

    private fun once(key: String, make: () -> String): String =
        prefs.getString(key, null) ?: make().also { prefs.edit().putString(key, it).apply() }

    @SuppressLint("HardwareIds")
    private fun androidId() = Settings.Secure.getString(ctx.contentResolver, Settings.Secure.ANDROID_ID) ?: ""

    private fun sha1(s: String) =
        MessageDigest.getInstance("SHA-1").digest(s.toByteArray()).joinToString("") { "%02x".format(it) }

    companion object {
        const val PORT = 9696
    }
}
