package io.wzyrm.android

import android.app.Notification
import android.app.NotificationManager
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.Uri
import android.os.IBinder
import android.os.PowerManager
import android.os.SystemClock
import androidx.annotation.RequiresApi
import androidx.core.app.ServiceCompat
import androidx.core.content.IntentCompat
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import java.util.concurrent.ConcurrentLinkedQueue

class UploadService : Service() {
    private data class UploadTask(
        val hubUrl: String,
        val token: String?,
        val channelSlug: String,
        val body: String,
        val tags: List<String>,
        val uris: List<Uri>,
        val fallbackMime: String?,
        val sendToClipboard: Boolean
    )

    private val serviceScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val queue = ConcurrentLinkedQueue<UploadTask>()

    @Volatile
    private var activeJob: Job? = null

    @Volatile
    private var lastStartId: Int = 0

    @Volatile
    private var lastProgressNotif: Notification? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        lastStartId = startId
        when (intent?.action) {
            ACTION_CANCEL -> {
                queue.clear()
                activeJob?.cancel()
                lastProgressNotif = null
                UploadNotifications.postCancelled(this)
                ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
                stopSelf()
                return START_NOT_STICKY
            }

            ACTION_ENQUEUE -> {
                val channelSlug = intent.getStringExtra(EXTRA_CHANNEL_SLUG)?.trim().orEmpty()
                    .ifEmpty { HubConfig.DEFAULT_CHANNEL_SLUG }
                val body = intent.getStringExtra(EXTRA_BODY).orEmpty()
                val tags = intent.getStringArrayListExtra(EXTRA_TAGS).orEmpty()
                val uris = IntentCompat.getParcelableArrayListExtra(intent, EXTRA_URIS, Uri::class.java).orEmpty()
                val fallbackMime = intent.getStringExtra(EXTRA_FALLBACK_MIME)

                val existingNotif = lastProgressNotif
                val foregroundNotif = if (activeJob?.isActive == true && existingNotif != null) {
                    existingNotif
                } else {
                    UploadNotifications.buildProgress(
                        context = this,
                        channelSlug = channelSlug,
                        filename = null,
                        fileIndex = 0,
                        fileCount = uris.size,
                        bytesUploaded = 0L,
                        totalBytes = 0L
                    ).also { lastProgressNotif = it }
                }
                ServiceCompat.startForeground(
                    this,
                    UploadNotifications.NOTIFICATION_ID_PROGRESS,
                    foregroundNotif,
                    ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC
                )

                val config = (application as WzyrmApp).hubConfig
                queue.add(UploadTask(
                    config.getHubUrl(), config.getAuthToken(), channelSlug, body, tags, uris, fallbackMime,
                    sendToClipboard = intent.getBooleanExtra(EXTRA_SEND_TO_CLIPBOARD, false)
                ))
                drainQueue()
            }

            else -> {
                if (activeJob?.isActive != true && queue.isEmpty()) {
                    stopSelf(startId)
                }
            }
        }
        return START_NOT_STICKY
    }

    @RequiresApi(35)
    override fun onTimeout(startId: Int, fgsType: Int) {
        queue.clear()
        activeJob?.cancel()
        UploadNotifications.postFailed(this, "Upload paused by system time limit.")
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf(startId)
    }

    override fun onDestroy() {
        queue.clear()
        serviceScope.cancel()
        super.onDestroy()
    }

    private fun drainQueue() {
        synchronized(this) {
            if (activeJob?.isActive == true) return
            val next = queue.poll() ?: run {
                lastProgressNotif = null
                ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
                stopSelf(lastStartId)
                return
            }
            activeJob = serviceScope.launch {
                try {
                    runTask(next)
                } finally {
                    synchronized(this@UploadService) {
                        activeJob = null
                    }
                    drainQueue()
                }
            }
        }
    }

    private suspend fun runTask(task: UploadTask) {
        val app = application as WzyrmApp
        val hubUrl = task.hubUrl
        val token = task.token
        if (!HubUrl.isValid(hubUrl)) {
            UploadNotifications.postFailed(this, "Hub URL is not configured.")
            return
        }

        val notifManager = getSystemService(NotificationManager::class.java)
        val powerManager = getSystemService(PowerManager::class.java)
        val wakeLock = powerManager?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "wzyrm:UploadWakeLock")
        // Bounded wake lock prevents Doze throttling during multi-GB 4K uploads while capping battery risk.
        wakeLock?.acquire(WAKE_LOCK_TIMEOUT_MS)

        try {
            val uploadIds = ArrayList<String>(task.uris.size)
            val metas = task.uris.map { uri ->
                ContentResolverReader.inspect(contentResolver, uri, task.fallbackMime)
            }

            for ((index, meta) in metas.withIndex()) {
                var lastNotifTime = 0L
                val updateNotif = { uploaded: Long, total: Long, force: Boolean ->
                    val now = SystemClock.elapsedRealtime()
                    if (force || now - lastNotifTime >= NOTIF_UPDATE_INTERVAL_MS) {
                        lastNotifTime = now
                        val notif = UploadNotifications.buildProgress(
                            context = this,
                            channelSlug = task.channelSlug,
                            filename = meta.filename,
                            fileIndex = index,
                            fileCount = metas.size,
                            bytesUploaded = uploaded,
                            totalBytes = total
                        )
                        lastProgressNotif = notif
                        notifManager?.notify(UploadNotifications.NOTIFICATION_ID_PROGRESS, notif)
                    }
                }

                updateNotif(0L, meta.sizeBytes, true)
                val source = ContentResolverByteSource(contentResolver, meta)
                val uploadId = app.chunkedUploader.upload(hubUrl, token, source) { progress ->
                    updateNotif(progress.bytesUploaded, progress.totalBytes, false)
                }
                updateNotif(meta.sizeBytes.coerceAtLeast(1L), meta.sizeBytes, true)
                uploadIds.add(uploadId)
            }

            app.apiClient.createItem(
                hubUrl = hubUrl,
                token = token,
                channelSlug = task.channelSlug,
                body = task.body,
                tags = task.tags,
                uploadIds = uploadIds,
                sendToClipboard = task.sendToClipboard
            )

            val summary = when {
                metas.size == 1 -> metas.first().filename
                metas.size > 1 -> "${metas.size} files uploaded"
                else -> task.body.lineSequence().firstOrNull()?.take(80).orEmpty().ifBlank { "Saved" }
            }
            UploadNotifications.postComplete(this, task.channelSlug, summary)
        } catch (_: CancellationException) {
            // Cancellation notification is posted by ACTION_CANCEL or onTimeout.
        } catch (e: Exception) {
            UploadNotifications.postFailed(this, e.message ?: "Unable to reach hub")
        } finally {
            if (wakeLock?.isHeld == true) {
                try {
                    wakeLock.release()
                } catch (_: Exception) {
                }
            }
        }
    }

    companion object {
        const val ACTION_ENQUEUE = "io.wzyrm.android.action.ENQUEUE_UPLOAD"
        const val ACTION_CANCEL = "io.wzyrm.android.action.CANCEL_UPLOAD"
        const val EXTRA_CHANNEL_SLUG = "channel_slug"
        const val EXTRA_BODY = "body"
        const val EXTRA_TAGS = "tags"
        const val EXTRA_URIS = "uris"
        const val EXTRA_SEND_TO_CLIPBOARD = "send_to_clipboard"
        const val EXTRA_FALLBACK_MIME = "fallback_mime"

        private const val NOTIF_UPDATE_INTERVAL_MS = 350L
        private const val WAKE_LOCK_TIMEOUT_MS = 60L * 60L * 1000L
    }
}
