package io.wzyrm.android

import android.app.Notification
import android.app.NotificationManager
import android.app.Service
import android.content.Context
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
import java.io.File
import java.util.UUID
import java.util.concurrent.ConcurrentLinkedQueue

class UploadService : Service() {
    private data class UploadTask(
        val retryId: String?,
        val hubUrl: String,
        val token: String?,
        val channelSlug: String,
        val body: String,
        val tags: List<String>,
        val uris: List<Uri>,
        val fallbackMime: String?,
        val sendToClipboard: Boolean,
        val channelId: String?,
        val libraryId: String?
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
                    intent.getStringExtra(EXTRA_RETRY_ID), config.getHubUrl(), config.getAuthToken(), channelSlug, body, tags, uris, fallbackMime,
                    sendToClipboard = intent.getBooleanExtra(EXTRA_SEND_TO_CLIPBOARD, false),
                    channelId = intent.getStringExtra(EXTRA_CHANNEL_ID)?.takeIf { it.isNotBlank() },
                    libraryId = config.getLibraryId()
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
        val id = task.retryId ?: UUID.randomUUID().toString()
        val dir = File(PendingShare.root(noBackupFilesDir, hubUrl), id)
        if (task.retryId != null && !dir.isDirectory) return
        var pending: PendingShare? = null

        val notifManager = getSystemService(NotificationManager::class.java)
        val powerManager = getSystemService(PowerManager::class.java)
        val wakeLock = powerManager?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "wzyrm:UploadWakeLock")
        // Bounded wake lock prevents Doze throttling during multi-GB 4K uploads while capping battery risk.
        wakeLock?.acquire(WAKE_LOCK_TIMEOUT_MS)

        try {
            val share = if (task.retryId != null) PendingShare.read(dir) else PendingShare(
                task.channelSlug, task.body, task.tags, task.sendToClipboard, task.uris.map { uri ->
                    val meta = ContentResolverReader.inspect(contentResolver, uri, task.fallbackMime)
                    ContentResolverByteSource(contentResolver, meta)
                }, task.channelId, task.libraryId
            )
            pending = share
            check(HubUrl.isValid(hubUrl)) { "Hub URL is not configured." }
            if (task.retryId != null) share.verifyRetryLibrary(app.apiClient, hubUrl)
            val uploadIds = ArrayList<String>(share.files.size)
            for ((index, source) in share.files.withIndex()) {
                var lastNotifTime = 0L
                val updateNotif = { uploaded: Long, total: Long, force: Boolean ->
                    val now = SystemClock.elapsedRealtime()
                    if (force || now - lastNotifTime >= NOTIF_UPDATE_INTERVAL_MS) {
                        lastNotifTime = now
                        val notif = UploadNotifications.buildProgress(
                            context = this,
                            channelSlug = share.channel,
                            filename = source.filename,
                            fileIndex = index,
                            fileCount = share.files.size,
                            bytesUploaded = uploaded,
                            totalBytes = total
                        )
                        lastProgressNotif = notif
                        notifManager?.notify(UploadNotifications.NOTIFICATION_ID_PROGRESS, notif)
                    }
                }

                updateNotif(0L, source.sizeBytes, true)
                val uploadId = app.chunkedUploader.upload(hubUrl, token, source) { progress ->
                    updateNotif(progress.bytesUploaded, progress.totalBytes, false)
                }
                updateNotif(source.sizeBytes.coerceAtLeast(1L), source.sizeBytes, true)
                uploadIds.add(uploadId)
            }

            val created = app.apiClient.createItem(
                hubUrl = hubUrl,
                token = token,
                channelSlug = share.channelId ?: share.channel,
                body = share.body,
                tags = share.tags,
                uploadIds = uploadIds,
                sendToClipboard = share.clipboard,
                captureId = id
            )

            val summary = when {
                share.files.size == 1 -> share.files.first().filename
                share.files.size > 1 -> "${share.files.size} files uploaded"
                else -> share.body.lineSequence().firstOrNull()?.take(80).orEmpty().ifBlank { "Saved" }
            }
            if (task.retryId != null) dir.deleteRecursively()
            pending = null
            UploadNotifications.postComplete(this, created.channelSlug, summary)
        } catch (_: CancellationException) {
            // Cancellation notification is posted by ACTION_CANCEL or onTimeout.
        } catch (e: Exception) {
            val retry = pending?.let { share ->
                runCatching {
                    share.retain(dir)
                    retryIntent(this, id, share.channel)
                }.getOrNull()
            }
            val message = e.message ?: "Unable to reach hub"
            UploadNotifications.postFailed(this, if (retry != null) message else "$message. Please share again.", retry)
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
        private const val EXTRA_RETRY_ID = "retry_id"

        fun retryIntent(context: Context, id: String, channel: String? = null) =
            Intent(context, UploadService::class.java).apply {
                action = ACTION_ENQUEUE
                putExtra(EXTRA_RETRY_ID, UUID.fromString(id).toString())
                putExtra(EXTRA_CHANNEL_SLUG, channel)
            }

        const val ACTION_ENQUEUE = "io.wzyrm.android.action.ENQUEUE_UPLOAD"
        const val ACTION_CANCEL = "io.wzyrm.android.action.CANCEL_UPLOAD"
        const val EXTRA_CHANNEL_SLUG = "channel_slug"
        const val EXTRA_CHANNEL_ID = "channel_id"
        const val EXTRA_BODY = "body"
        const val EXTRA_TAGS = "tags"
        const val EXTRA_URIS = "uris"
        const val EXTRA_SEND_TO_CLIPBOARD = "send_to_clipboard"
        const val EXTRA_FALLBACK_MIME = "fallback_mime"

        private const val NOTIF_UPDATE_INTERVAL_MS = 350L
        private const val WAKE_LOCK_TIMEOUT_MS = 60L * 60L * 1000L
    }
}
