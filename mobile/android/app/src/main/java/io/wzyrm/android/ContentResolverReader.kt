package io.wzyrm.android

import android.content.ContentResolver
import android.net.Uri
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import java.io.IOException
import java.io.InputStream
import java.util.Locale

data class SharedFileMeta(
    val uri: Uri,
    val filename: String,
    val mimeType: String,
    val sizeBytes: Long
)

class ContentResolverByteSource(
    private val contentResolver: ContentResolver,
    private val meta: SharedFileMeta
) : ByteSource {
    override val filename: String = meta.filename
    override val mimeType: String = meta.mimeType
    override val sizeBytes: Long = meta.sizeBytes

    override fun openStream(skipBytes: Long): InputStream {
        val stream = contentResolver.openInputStream(meta.uri)
            ?: throw IOException("Unable to open shared file: ${meta.filename}")
        if (skipBytes > 0L) {
            try {
                ChunkedUploader.skipFully(stream, skipBytes)
            } catch (e: IOException) {
                try {
                    stream.close()
                } catch (_: Exception) {
                }
                throw e
            }
        }
        return stream
    }
}

object ContentResolverReader {
    fun inspect(contentResolver: ContentResolver, uri: Uri, fallbackMime: String? = null): SharedFileMeta {
        var displayName: String? = null
        var sizeBytes = -1L

        try {
            contentResolver.query(
                uri,
                arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE),
                null,
                null,
                null
            )?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val nameIdx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (nameIdx >= 0 && !cursor.isNull(nameIdx)) {
                        displayName = cursor.getString(nameIdx)
                    }
                    val sizeIdx = cursor.getColumnIndex(OpenableColumns.SIZE)
                    if (sizeIdx >= 0 && !cursor.isNull(sizeIdx)) {
                        sizeBytes = cursor.getLong(sizeIdx)
                    }
                }
            }
        } catch (_: Exception) {
        }

        if (sizeBytes < 0L) {
            try {
                contentResolver.openAssetFileDescriptor(uri, "r")?.use { afd ->
                    if (afd.length >= 0L) {
                        sizeBytes = afd.length
                    }
                }
            } catch (_: Exception) {
            }
        }

        val resolvedMime = contentResolver.getType(uri)
            ?.takeIf { it.isNotBlank() && it != "*/*" }
            ?: fallbackMime?.takeIf { it.isNotBlank() && it != "*/*" }
            ?: guessMimeFromName(displayName ?: uri.lastPathSegment)
            ?: "application/octet-stream"

        val safeName = sanitizeFilename(displayName)
            ?: sanitizeFilename(uri.lastPathSegment)
            ?: defaultFilenameForMime(resolvedMime)

        return SharedFileMeta(
            uri = uri,
            filename = safeName,
            mimeType = resolvedMime,
            sizeBytes = sizeBytes
        )
    }

    private fun sanitizeFilename(raw: String?): String? {
        if (raw.isNullOrBlank()) return null
        val leaf = raw.substringAfterLast('/').substringAfterLast('\\').trim()
        return leaf.takeIf { it.isNotEmpty() && it != "." && it != ".." }
    }

    private fun guessMimeFromName(name: String?): String? {
        if (name.isNullOrBlank()) return null
        val ext = name.substringAfterLast('.', "").lowercase(Locale.US)
        if (ext.isEmpty()) return null
        return MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext)
    }

    private fun defaultFilenameForMime(mimeType: String): String {
        val ext = MimeTypeMap.getSingleton().getExtensionFromMimeType(mimeType)
        return if (!ext.isNullOrBlank()) "shared.$ext" else "shared.bin"
    }
}
