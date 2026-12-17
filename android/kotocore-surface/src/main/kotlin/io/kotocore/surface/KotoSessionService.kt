package io.kotocore.surface

import android.app.Notification
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder

/**
 * Headless, zero-UI foreground service that keeps a meeting/voice session alive
 * across screen-off and app switching on stock Android (100% public Android APIs,
 * zero Shizuku, zero hidden APIs, zero hardcoded theme/branding).
 *
 * Host apps supply their own Notification via [notificationFactory] before starting.
 */
class KotoSessionService : Service() {
    companion object {
        const val ACTION_START = "io.kotocore.surface.START"
        const val ACTION_STOP = "io.kotocore.surface.STOP"
        const val NOTIFICATION_ID = 4701

        @Volatile
        var notificationFactory: ((Context, String, String) -> Notification)? = null

        @Volatile
        var onSessionInterrupted: ((String) -> Unit)? = null

        fun start(context: Context, title: String, subtitle: String) {
            val intent = Intent(context, KotoSessionService::class.java).apply {
                action = ACTION_START
                putExtra("title", title)
                putExtra("subtitle", subtitle)
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                context.startForegroundService(intent)
            } else {
                context.startService(intent)
            }
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, KotoSessionService::class.java))
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
            return START_NOT_STICKY
        }
        val title = intent?.getStringExtra("title") ?: ""
        val subtitle = intent?.getStringExtra("subtitle") ?: ""
        val notification = notificationFactory?.invoke(this, title, subtitle)
            ?: throw IllegalStateException("KotoSessionService.notificationFactory must be set by host app")

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(
                NOTIFICATION_ID,
                notification,
                ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE
            )
        } else {
            startForeground(NOTIFICATION_ID, notification)
        }
        return START_NOT_STICKY
    }

    override fun onTaskRemoved(rootIntent: Intent?) {
        onSessionInterrupted?.invoke("task_removed")
        super.onTaskRemoved(rootIntent)
    }
}
