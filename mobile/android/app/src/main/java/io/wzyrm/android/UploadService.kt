package io.wzyrm.android

import android.app.NotificationManager
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.IBinder
import android.os.PowerManager
import android.os.SystemClock
import androidx.annotation.RequiresApi
import androidx.core.app.ServiceCompat
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.UUID

class UploadService : Service() {
    // Queue transitions and Android lifecycle callbacks share the main dispatcher.
    private val serviceScope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private val queue = UploadQueue()
    private var activeJob: Job? = null
    private var lastStartId = 0

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        lastStartId = startId
        running = queue
        val id = intent?.identifier
        if (id != null) when (intent.action) {
            ACTION_CANCEL -> {
                if (queue.current?.id == id) {
                    activeJob?.cancel()
                    activeJob = null
                }
                if (queue.cancel(id)) UploadNotifications.postCancelled(this)
            }
            ACTION_ENQUEUE -> {
                val config = (application as WzyrmApp).hubConfig
                val channel = intent.getStringExtra(EXTRA_CHANNEL_SLUG).orEmpty()
                queue.enqueue(UploadTask(noBackupFilesDir, config.getHubUrl(), config.getAuthToken(), id, channel))
            }
        }
        drainQueue()
        return START_NOT_STICKY
    }

    @RequiresApi(35)
    override fun onTimeout(startId: Int, fgsType: Int) {
        queue.pause()
        activeJob?.cancel()
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf()
        UploadNotifications.postFailed(this, getString(R.string.notif_timeout), title = R.string.waiting_to_sync)
    }

    override fun onDestroy() {
        queue.pause()
        if (running === queue) running = null
        serviceScope.cancel()
        super.onDestroy()
    }

    private fun drainQueue() {
        if (activeJob != null) return
        val next = queue.current
        if (next == null) {
            ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
            stopSelf(lastStartId)
            return
        }
        ServiceCompat.startForeground(
            this, UploadNotifications.NOTIFICATION_ID_PROGRESS,
            UploadNotifications.buildProgress(this, next.id, next.channel, null, 0, 0, 0L, 0L),
            ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC
        )
        activeJob = serviceScope.launch {
            var saved = false
            try {
                val result = withContext(Dispatchers.IO) { runTask(next) } ?: return@launch
                saved = true
                UploadNotifications.postComplete(this@UploadService, result.first, result.second)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (e: Exception) {
                currentCoroutineContext().ensureActive()
                UploadNotifications.postFailed(this@UploadService, e.message ?: "Unable to reach hub",
                    retryIntent(this@UploadService, next.id, next.channel))
            } finally {
                if (queue.current === next) {
                    queue.finish(next, saved)
                    activeJob = null
                    drainQueue()
                }
            }
        }
    }

    private suspend fun runTask(task: UploadTask): Pair<String, String>? {
        val app = application as WzyrmApp
        val hubUrl = task.hubUrl
        val token = task.token
        if (!task.dir.isDirectory) return null
        val share = PendingShare.read(task.dir)
        check(HubUrl.isValid(hubUrl)) { "Hub URL is not configured." }
        val client = task.client(app.httpClient)
        val api = WzyrmApiClient(client)
        val uploader = ChunkedUploader(client)
        share.verifyRetryLibrary(api, hubUrl)

        val notifManager = getSystemService(NotificationManager::class.java)
        val powerManager = getSystemService(PowerManager::class.java)
        val wakeLock = powerManager?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "wzyrm:UploadWakeLock")
        wakeLock?.acquire(WAKE_LOCK_TIMEOUT_MS)
        val context = currentCoroutineContext()
        try {
            val uploadIds = ArrayList<String>(share.files.size)
            for ((index, source) in share.files.withIndex()) {
                var lastNotifTime = 0L
                val updateNotif = { uploaded: Long, total: Long, force: Boolean ->
                    context.ensureActive()
                    val now = SystemClock.elapsedRealtime()
                    if (force || now - lastNotifTime >= NOTIF_UPDATE_INTERVAL_MS) {
                        lastNotifTime = now
                        val notif = UploadNotifications.buildProgress(
                            context = this,
                            uploadId = task.id,
                            channelSlug = share.channel,
                            filename = source.filename,
                            fileIndex = index,
                            fileCount = share.files.size,
                            bytesUploaded = uploaded,
                            totalBytes = total
                        )
                        serviceScope.launch {
                            if (queue.current === task) notifManager?.notify(UploadNotifications.NOTIFICATION_ID_PROGRESS, notif)
                        }
                    }
                }

                updateNotif(0L, source.sizeBytes, true)
                val uploadId = uploader.upload(hubUrl, token, source) { progress ->
                    updateNotif(progress.bytesUploaded, progress.totalBytes, false)
                }
                updateNotif(source.sizeBytes.coerceAtLeast(1L), source.sizeBytes, true)
                uploadIds.add(uploadId)
            }

            context.ensureActive()
            val created = api.createItem(
                hubUrl = hubUrl,
                token = token,
                channelSlug = share.channelId ?: share.channel,
                body = share.body,
                tags = share.tags,
                uploadIds = uploadIds,
                sendToClipboard = share.clipboard,
                captureId = task.id
            )
            check(created.id.isNotBlank()) { "Missing confirmation from the hub. Retry to check this save." }

            val summary = when {
                share.files.size == 1 -> share.files.first().filename
                share.files.size > 1 -> "${share.files.size} files uploaded"
                else -> share.body.lineSequence().firstOrNull()?.take(80).orEmpty().ifBlank { "Saved" }
            }
            return created.channelSlug to summary
        } finally {
            if (wakeLock?.isHeld == true) runCatching { wakeLock.release() }
        }
    }

    companion object {
        private var running: UploadQueue? = null
        fun isUploading(id: String) = running?.contains(id) == true

        fun retryIntent(context: Context, id: String, channel: String = "") =
            Intent(context, UploadService::class.java).apply {
                action = ACTION_ENQUEUE
                identifier = UUID.fromString(id).toString()
                putExtra(EXTRA_CHANNEL_SLUG, channel)
            }

        private const val ACTION_ENQUEUE = "io.wzyrm.android.action.ENQUEUE_UPLOAD"
        const val ACTION_CANCEL = "io.wzyrm.android.action.CANCEL_UPLOAD"
        private const val EXTRA_CHANNEL_SLUG = "channel_slug"
        private const val NOTIF_UPDATE_INTERVAL_MS = 350L
        private const val WAKE_LOCK_TIMEOUT_MS = 60L * 60L * 1000L
    }
}
