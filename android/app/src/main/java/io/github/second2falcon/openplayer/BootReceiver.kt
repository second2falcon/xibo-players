package io.github.second2falcon.openplayer

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/**
 * Starts the player after boot. Android 10+ blocks activity starts from the background
 * on phones, so on those set the app as the HOME launcher instead; most TV boxes allow it.
 */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(ctx: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED) return
        ctx.startActivity(Intent(ctx, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
    }
}
