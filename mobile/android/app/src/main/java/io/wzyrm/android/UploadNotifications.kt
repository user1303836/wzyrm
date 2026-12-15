package io.wzyrm.android

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat

object UploadNotifications {
    const val CHANNEL_ID = "wzyrm_uploads"
    const val NOTIFICATION_ID_PROGRESS = 1001
    private const val NOTIFICATION_ID_RESULT_BASE = 2000

    private var nextResultId = NOTIFICATION_ID_RESULT_BASE

    fun ensureChannel(context: Context) {
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        val existing = manager.getNotificationChannel(CHANNEL_ID)
        if (existing != null) return
        val channel = NotificationChannel(
            CHANNEL_ID,
            context.getString(R.string.notif_channel_uploads),
            NotificationManager.IMPORTANCE_LOW
        ).apply {
            description = context.getString(R.string.notif_channel_uploads_desc)
            setShowBadge(false)
        }
        manager.createNotificationChannel(channel)
    }

    fun buildProgress(
        context: Context,
        uploadId: String,
        channelSlug: String,
        filename: String?,
        fileIndex: Int,
        fileCount: Int,
        bytesUploaded: Long,
        totalBytes: Long
    ): Notification {
        ensureChannel(context)
        val title = when {
            channelSlug.isBlank() -> context.getString(R.string.waiting_to_sync)
            fileCount > 1 -> context.getString(R.string.notif_uploading_file_count, fileIndex + 1, fileCount, channelSlug)
            fileCount == 1 -> context.getString(R.string.notif_uploading_title, channelSlug)
            else -> context.getString(R.string.notif_saving_title, channelSlug)
        }

        val indeterminate = totalBytes <= 0L
        val percent = if (!indeterminate) {
            ((bytesUploaded * 100L) / totalBytes).toInt().coerceIn(0, 100)
        } else {
            0
        }

        val detail = when {
            filename == null -> ""
            !indeterminate -> "$filename · ${HubUrl.formatBytes(bytesUploaded)} / ${HubUrl.formatBytes(totalBytes)}"
            bytesUploaded > 0L -> "$filename · ${HubUrl.formatBytes(bytesUploaded)}"
            else -> filename
        }

        val cancelIntent = Intent(context, UploadService::class.java).apply {
            action = UploadService.ACTION_CANCEL
            identifier = uploadId
        }
        val cancelPending = PendingIntent.getService(
            context,
            101,
            cancelIntent,
            PendingIntent.FLAG_IMMUTABLE
        )

        return NotificationCompat.Builder(context, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_notification_upload)
            .setContentTitle(title)
            .setContentText(detail)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setSilent(true)
            .setProgress(100, percent, indeterminate)
            .addAction(0, context.getString(R.string.notif_action_cancel), cancelPending)
            .setContentIntent(openAppPendingIntent(context))
            .build()
    }

    fun postComplete(context: Context, channelSlug: String, summary: String) {
        if (!canPostNotifications(context)) return
        ensureChannel(context)
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        val notif = NotificationCompat.Builder(context, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_notification_upload)
            .setContentTitle(context.getString(R.string.notif_done_title, channelSlug))
            .setContentText(summary)
            .setAutoCancel(true)
            .setContentIntent(openAppPendingIntent(context))
            .build()
        manager.notify(nextId(), notif)
    }

    fun postFailed(context: Context, message: String, retry: Intent? = null, title: Int = R.string.notif_failed_title) {
        if (!canPostNotifications(context)) return
        ensureChannel(context)
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        val id = nextId()
        val notif = NotificationCompat.Builder(context, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_notification_upload)
            .setContentTitle(context.getString(title))
            .apply {
                if (retry != null) {
                    val action = PendingIntent.getForegroundService(context, id, retry,
                        PendingIntent.FLAG_ONE_SHOT or PendingIntent.FLAG_IMMUTABLE)
                    addAction(0, context.getString(R.string.offline_retry), action)
                }
            }
            .setContentText(message)
            .setStyle(NotificationCompat.BigTextStyle().bigText(message))
            .setAutoCancel(true)
            .setContentIntent(openAppPendingIntent(context))
            .build()
        manager.notify(id, notif)
    }

    fun postCancelled(context: Context) {
        if (!canPostNotifications(context)) return
        ensureChannel(context)
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        val notif = NotificationCompat.Builder(context, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_notification_upload)
            .setContentTitle(context.getString(R.string.notif_cancelled_title))
            .setAutoCancel(true)
            .build()
        manager.notify(nextId(), notif)
    }

    private fun canPostNotifications(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return true
        return ContextCompat.checkSelfPermission(
            context,
            Manifest.permission.POST_NOTIFICATIONS
        ) == PackageManager.PERMISSION_GRANTED
    }

    private fun openAppPendingIntent(context: Context): PendingIntent {
        val openIntent = Intent(context, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        return PendingIntent.getActivity(
            context,
            201,
            openIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
    }

    @Synchronized
    private fun nextId(): Int {
        val id = nextResultId
        nextResultId++
        if (nextResultId > NOTIFICATION_ID_RESULT_BASE + 500) {
            nextResultId = NOTIFICATION_ID_RESULT_BASE
        }
        return id
    }
}
