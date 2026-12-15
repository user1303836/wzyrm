package io.wzyrm.android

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

    // Temporary content grants end with the service. Copy only failed uploads while access is live.
    fun retain(dir: File) {
        if (File(dir, MANIFEST).exists()) return
        val staging = File(dir.parentFile, ".${dir.name}")
        try {
            staging.mkdirs()
            val entries = JSONArray()
            files.forEachIndexed { index, source ->
                val size = source.openStream().use { input ->
                    File(staging, index.toString()).outputStream().use { input.copyTo(it) }
                }
                check(source.sizeBytes < 0 || source.sizeBytes == size)
                entries.put(JSONObject().put("name", source.filename).put("type", source.mimeType))
            }
            File(staging, MANIFEST).writeText(JSONObject()
                .put("library_id", libraryId)
                .put("channel", channel).put("channel_id", channelId).put("body", body).put("tags", JSONArray(tags))
                .put("clipboard", clipboard).put("files", entries).toString())
            check(staging.renameTo(dir))
        } finally {
            staging.deleteRecursively()
        }
    }

    companion object {
        private const val MANIFEST = "share.json"

        fun root(parent: File, hub: String): File =
            File(parent, "unsent/${UUID.nameUUIDFromBytes(hub.toByteArray())}")

        fun read(dir: File): PendingShare {
            val data = JSONObject(File(dir, MANIFEST).readText())
            val tags = data.getJSONArray("tags")
            val files = data.getJSONArray("files")
            return PendingShare(data.getString("channel"), data.getString("body"),
                List(tags.length()) { tags.getString(it) }, data.getBoolean("clipboard"),
                List(files.length()) { index ->
                    val file = File(dir, index.toString())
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
