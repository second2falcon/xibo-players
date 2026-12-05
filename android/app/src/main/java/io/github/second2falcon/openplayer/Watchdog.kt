package io.github.second2falcon.openplayer

import android.app.AlarmManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.SystemClock
import android.util.Log

/**
 * Keeps the player running and counts crashes.
 *
 * - While the player is alive, MainActivity re-arms an alarm every minute that would relaunch it
 *   in [RELAUNCH_MS]. If the process dies (native crash, uncaught exception, out-of-memory kill)
 *   nobody re-arms it, so the alarm brings the player back.
 * - Crashes (renderer gone, uncaught exception, relaunch by the alarm) are timestamped in prefs.
 *   [LIMIT] or more within [WINDOW_MS] shows a warning on screen.
 */
object Watchdog {
    const val EXTRA_RELAUNCH = "watchdogRelaunch"
    const val LIMIT = 5
    private const val WINDOW_MS = 10 * 60_000L
    private const val RELAUNCH_MS = 3 * 60_000L
    private const val TAG = "XiboWatchdog"

    fun arm(ctx: Context) = alarms(ctx).set(
        AlarmManager.ELAPSED_REALTIME_WAKEUP, SystemClock.elapsedRealtime() + RELAUNCH_MS, relaunch(ctx))

    /** Settings screen open on purpose: don't pull the player back over it. */
    fun disarm(ctx: Context) = alarms(ctx).cancel(relaunch(ctx))

    /** Records a crash and returns how many happened in the last 10 minutes. */
    @Synchronized
    fun recordCrash(ctx: Context, what: String): Int {
        val now = System.currentTimeMillis()
        val recent = times(ctx).filter { now - it < WINDOW_MS } + now
        prefs(ctx).edit().putString("crashes", recent.joinToString(",")).commit() // commit: we may be dying
        Log.e(TAG, "crash #${recent.size} in 10 min: $what")
        return recent.size
    }

    fun recentCrashes(ctx: Context): Int {
        val now = System.currentTimeMillis()
        return times(ctx).count { now - it < WINDOW_MS }
    }

    fun warning(ctx: Context): String? = recentCrashes(ctx).let {
        if (it >= LIMIT) "Warning: the player crashed $it times in the last 10 minutes" else null
    }

    /** Java/Kotlin exceptions: count them, then let Android kill the process; the alarm restarts it. */
    private var handlerInstalled = false

    @Synchronized
    fun installCrashHandler(ctx: Context) {
        if (handlerInstalled) return
        handlerInstalled = true
        val previous = Thread.getDefaultUncaughtExceptionHandler()
        Thread.setDefaultUncaughtExceptionHandler { t, e ->
            try { recordCrash(ctx, "uncaught ${e.javaClass.simpleName}: ${e.message}") } catch (_: Throwable) {}
            previous?.uncaughtException(t, e)
        }
    }

    private fun times(ctx: Context) =
        prefs(ctx).getString("crashes", "")!!.split(',').mapNotNull { it.toLongOrNull() }

    private fun prefs(ctx: Context) = ctx.getSharedPreferences("watchdog", Context.MODE_PRIVATE)
    private fun alarms(ctx: Context) = ctx.getSystemService(Context.ALARM_SERVICE) as AlarmManager
    private fun relaunch(ctx: Context) = PendingIntent.getActivity(
        ctx, 0,
        Intent(ctx, MainActivity::class.java).putExtra(EXTRA_RELAUNCH, true).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
}
