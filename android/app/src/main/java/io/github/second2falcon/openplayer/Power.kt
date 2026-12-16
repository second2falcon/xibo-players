package io.github.second2falcon.openplayer

import android.app.admin.DeviceAdminReceiver
import android.app.admin.DevicePolicyManager
import android.content.ComponentName
import android.content.Context
import android.os.PowerManager
import android.util.Log

/**
 * Switches the TV by sleeping and waking the stick itself. With HDMI-CEC on, Android sends the TV
 * <Standby> when the stick goes to sleep and One Touch Play (<Image View On> + <Active Source>) when
 * it wakes, exactly as when the remote's power button is used. Sending CEC directly
 * (HdmiControlManager) needs a system app, which a sideloaded APK can't be.
 *
 * - Sleep: DevicePolicyManager.lockNow(), which needs this app as device admin. One-time adb step:
 *   adb shell dpm set-active-admin io.github.second2falcon.openplayer/.PowerAdmin
 * - Wake: a screen wake lock with ACQUIRE_CAUSES_WAKEUP.
 * - A partial wake lock keeps the CPU (core, XMR, timers, watchdog) running while the screen is off,
 *   so the player can wake the TV again on schedule.
 */
object Power {
    private const val TAG = "XiboPower"
    private var cpu: PowerManager.WakeLock? = null

    fun admin(ctx: Context) = ComponentName(ctx, PowerAdmin::class.java)

    @Synchronized
    fun keepCpuAwake(ctx: Context) {
        if (cpu != null) return
        cpu = pm(ctx).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "openplayer:cpu").apply {
            setReferenceCounted(false)
            acquire()
        }
    }

    /** Never throws; returns an error message when the stick can't do it. */
    fun set(ctx: Context, on: Boolean): String? {
        val pm = pm(ctx)
        Log.i(TAG, "TV ${if (on) "on" else "off"} (screen interactive=${pm.isInteractive})")
        val error = try {
            if (on) {
                @Suppress("DEPRECATION") // still the only way to wake the screen without an activity
                pm.newWakeLock(PowerManager.SCREEN_BRIGHT_WAKE_LOCK or PowerManager.ACQUIRE_CAUSES_WAKEUP, "openplayer:wake")
                    .acquire(10_000)
                null
            } else {
                val dpm = ctx.getSystemService(Context.DEVICE_POLICY_SERVICE) as DevicePolicyManager
                if (!dpm.isAdminActive(admin(ctx))) {
                    "TV off needs device admin: adb shell dpm set-active-admin ${ctx.packageName}/.PowerAdmin"
                } else {
                    if (pm.isInteractive) dpm.lockNow()
                    null
                }
            }
        } catch (e: Exception) {
            Log.e(TAG, "power", e)
            "TV ${if (on) "on" else "off"} failed: ${e.message}"
        }
        error?.let { Log.w(TAG, it) }
        return error
    }

    private fun pm(ctx: Context) = ctx.getSystemService(Context.POWER_SERVICE) as PowerManager
}

/** Device admin with only the force-lock policy, so [Power] can put the stick to sleep. */
class PowerAdmin : DeviceAdminReceiver()
