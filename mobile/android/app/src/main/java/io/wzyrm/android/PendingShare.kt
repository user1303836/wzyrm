package io.wzyrm.android

import okhttp3.Dispatcher
import okhttp3.OkHttpClient
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.InputStream
import java.util.UUID

internal data class PendingShare(
    val channel: String,
    val body: String,
    val tags: List<String>,
    val clipboard: Boolean,
    val files: List<ByteSource>,
    val channelId: String? = null,
    val libraryId: String? = null
) {
    suspend fun verifyRetryLibrary(client: WzyrmApiClient, hubUrl: String) {
        if (libraryId == null) return
        check(client.fetchHealthLibraryId(hubUrl, null) == libraryId) {
            "Reconnect to the original library to retry this share."
        }
    }

    fun stage(parent: File, hub: String): String {
        val id = UUID.randomUUID().toString()
        retain(File(root(parent, hub), id))
        return id
    }

    // Publish the manifest and files together while the share sheet still has its URI grants.
    fun retain(dir: File) {
        if (File(dir, MANIFEST).exists()) return
        val staging = File(dir.parentFile, ".${dir.name}")
        try {
            staging.mkdirs()
            val entries = JSONArray()
            files.forEachIndexed { index, source ->
                val size = source.openStream().use { input ->
                    File(staging, index.toString()).outputStream().use { output ->
                        input.copyTo(output).also { output.fd.sync() }
                    }
                }
                check(source.sizeBytes < 0 || source.sizeBytes == size)
                entries.put(JSONObject().put("name", source.filename).put("type", source.mimeType))
            }
            val manifest = JSONObject()
                .put("library_id", libraryId)
                .put("channel", channel).put("channel_id", channelId).put("body", body).put("tags", JSONArray(tags))
                .put("clipboard", clipboard).put("files", entries).toString()
            File(staging, MANIFEST).outputStream().use {
                it.write(manifest.toByteArray())
                it.fd.sync()
            }
            check(staging.renameTo(dir))
        } finally {
            staging.deleteRecursively()
        }
    }

    companion object {
        private const val MANIFEST = "share.json"

        fun root(parent: File, hub: String): File =
            File(parent, "unsent/${UUID.nameUUIDFromBytes(hub.toByteArray())}")

        fun pendingIds(parent: File, hub: String, libraryId: String?): List<String> =
            root(parent, hub).listFiles().orEmpty().filter { dir ->
                !dir.isHidden && dir.isDirectory && runCatching {
                    UUID.fromString(dir.name)
                    val share = read(dir)
                    libraryId == null || share.libraryId == null || libraryId == share.libraryId
                }.getOrDefault(false)
            }.sortedBy { it.lastModified() }.map { it.name }

        fun read(dir: File): PendingShare {
            val data = JSONObject(File(dir, MANIFEST).readText())
            val tags = data.getJSONArray("tags")
            val files = data.getJSONArray("files")
            return PendingShare(data.getString("channel"), data.getString("body"),
                List(tags.length()) { tags.getString(it) }, data.getBoolean("clipboard"),
                List(files.length()) { index ->
                    val file = File(dir, index.toString())
                    check(file.isFile) { "Missing shared file." }
                    val entry = files.getJSONObject(index)
                    object : ByteSource {
                        override val filename = entry.getString("name")
                        override val mimeType = entry.getString("type")
                        override val sizeBytes = file.length()
                        override fun openStream(skipBytes: Long): InputStream =
                            file.inputStream().apply { channel.position(skipBytes) }
                    }
                }, data.optString("channel_id", "").takeIf { it.isNotBlank() },
                data.optString("library_id", "").takeIf { it.isNotBlank() })
        }
    }
}

internal class UploadTask(parent: File, val hubUrl: String, val token: String?, id: String, val channel: String) {
    val id = UUID.fromString(id).toString()
    val dir = File(PendingShare.root(parent, hubUrl), this.id)
    // Blocking execute() calls outlive coroutine cancellation. Never cancel the shared app dispatcher.
    private val dispatcher = Dispatcher()

    fun client(base: OkHttpClient) = base.newBuilder().dispatcher(dispatcher).build()
    fun interrupt() = dispatcher.cancelAll()
}

internal class UploadQueue {
    private val tasks = linkedMapOf<String, UploadTask>()
    private var paused = false
    val current get() = if (paused) null else tasks.values.firstOrNull()

    fun pause() {
        current?.interrupt()
        paused = true
    }

    operator fun contains(id: String) = !paused && id in tasks

    fun enqueue(task: UploadTask) {
        if (!paused) tasks.putIfAbsent(task.id, task)
    }

    fun cancel(id: String): Boolean {
        if (paused) return false
        val task = tasks.remove(id) ?: return false
        task.interrupt()
        return task.dir.deleteRecursively()
    }

    fun finish(task: UploadTask, saved: Boolean) {
        if (!paused && tasks.remove(task.id, task) && saved) task.dir.deleteRecursively()
    }
}
