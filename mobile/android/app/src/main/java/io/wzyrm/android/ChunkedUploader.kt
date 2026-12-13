package io.wzyrm.android

import io.wzyrm.android.WzyrmApiClient.Companion.JSON_MEDIA_TYPE
import io.wzyrm.android.WzyrmApiClient.Companion.encodePathSegment
import io.wzyrm.android.WzyrmApiClient.Companion.optNonNullString
import io.wzyrm.android.WzyrmApiClient.Companion.parseErrorMessage
import io.wzyrm.android.WzyrmApiClient.Companion.requestBuilder
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONObject
import java.io.IOException
import java.io.InputStream

interface ByteSource {
    val filename: String
    val mimeType: String
    val sizeBytes: Long
    fun openStream(skipBytes: Long = 0L): InputStream
}

data class UploadProgress(
    val bytesUploaded: Long,
    val totalBytes: Long
)

class ChunkedUploader(
    private val httpClient: OkHttpClient = WzyrmApiClient.defaultHttpClient(),
    private val chunkSizeBytes: Int = DEFAULT_CHUNK_SIZE_BYTES,
    private val retryDelaysMs: LongArray = DEFAULT_RETRY_DELAYS_MS
) {
    suspend fun upload(
        hubUrl: String,
        token: String?,
        source: ByteSource,
        onProgress: (UploadProgress) -> Unit = {}
    ): String = withContext(Dispatchers.IO) {
        require(chunkSizeBytes > 0) { "chunkSizeBytes must be positive" }
        val base = HubUrl.normalize(hubUrl)
        val session = createSession(base, token, source)
        val buffer = ByteArray(chunkSizeBytes)

        var offset = session.receivedBytes
        var resyncCount = 0
        var stream: InputStream? = source.openStream(offset)

        try {
            while (true) {
                currentCoroutineContext().ensureActive()
                val activeStream = stream ?: source.openStream(offset).also { stream = it }
                val read = readFullChunk(activeStream, buffer)
                if (read <= 0) {
                    break
                }

                when (val result = uploadChunkWithRetry(base, token, session.id, offset, buffer, read)) {
                    is ChunkOutcome.Committed -> {
                        offset = result.receivedBytes
                        onProgress(UploadProgress(offset, source.sizeBytes))
                    }
                    is ChunkOutcome.Resync -> {
                        resyncCount++
                        if (resyncCount > MAX_RESYNCS) {
                            throw IOException("Upload offset resync limit exceeded")
                        }
                        stream?.close()
                        stream = null
                        offset = result.receivedBytes
                        onProgress(UploadProgress(offset, source.sizeBytes))
                    }
                }
            }
        } finally {
            try {
                stream?.close()
            } catch (_: Exception) {
            }
        }

        completeSessionWithRetry(base, token, session.id)
        session.id
    }

    private fun createSession(baseUrl: String, token: String?, source: ByteSource): UploadSessionState {
        val body = JSONObject()
            .put("filename", source.filename.ifBlank { "upload.bin" })
            .put("mime_type", source.mimeType.ifBlank { "application/octet-stream" })
            .put("total_size", if (source.sizeBytes >= 0L) source.sizeBytes else 0L)
            .toString()
            .toRequestBody(JSON_MEDIA_TYPE)

        val req = requestBuilder("$baseUrl/api/v1/uploads", token)
            .post(body)
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            return parseSession(raw)
        }
    }

    private fun getSession(baseUrl: String, token: String?, uploadId: String): UploadSessionState {
        val req = requestBuilder("$baseUrl/api/v1/uploads/${encodePathSegment(uploadId)}", token)
            .get()
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            return parseSession(raw)
        }
    }

    private suspend fun uploadChunkWithRetry(
        baseUrl: String,
        token: String?,
        uploadId: String,
        offset: Long,
        buffer: ByteArray,
        length: Int
    ): ChunkOutcome {
        val url = "$baseUrl/api/v1/uploads/${encodePathSegment(uploadId)}"
        val expectedEnd = offset + length
        var lastError: IOException? = null

        for (attempt in 0..retryDelaysMs.size) {
            currentCoroutineContext().ensureActive()

            // Re-check server progress before retrying after a dropped socket or 5xx.
            if (attempt > 0) {
                delay(retryDelaysMs[attempt - 1])
                currentCoroutineContext().ensureActive()
                val remote = try {
                    getSession(baseUrl, token, uploadId)
                } catch (_: IOException) {
                    null
                }
                if (remote != null) {
                    if (remote.receivedBytes == expectedEnd) {
                        return ChunkOutcome.Committed(remote.receivedBytes)
                    }
                    if (remote.receivedBytes != offset) {
                        return ChunkOutcome.Resync(remote.receivedBytes)
                    }
                }
            }

            try {
                val req = requestBuilder(url, token)
                    .header("X-Upload-Offset", offset.toString())
                    .patch(buffer.toRequestBody(OCTET_STREAM_MEDIA_TYPE, 0, length))
                    .build()

                httpClient.newCall(req).execute().use { resp ->
                    val raw = resp.body?.string().orEmpty()
                    if (resp.isSuccessful) {
                        val received = try {
                            JSONObject(raw).optLong("received_bytes", expectedEnd)
                        } catch (_: Exception) {
                            expectedEnd
                        }
                        return ChunkOutcome.Committed(received)
                    }
                    if (resp.code == 409) {
                        val serverReceived = parseConflictOffset(raw)
                        if (serverReceived != null) {
                            return if (serverReceived == expectedEnd) {
                                ChunkOutcome.Committed(serverReceived)
                            } else {
                                ChunkOutcome.Resync(serverReceived)
                            }
                        }
                        throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
                    }
                    val apiErr = ApiException(resp.code, parseErrorMessage(resp.code, raw))
                    if (!isRetryableStatus(resp.code)) {
                        throw apiErr
                    }
                    lastError = apiErr
                }
            } catch (e: ApiException) {
                if (!isRetryableStatus(e.statusCode)) throw e
                lastError = e
            } catch (e: IOException) {
                lastError = e
            }
        }

        throw lastError ?: IOException("Chunk upload failed at offset $offset")
    }

    private suspend fun completeSessionWithRetry(baseUrl: String, token: String?, uploadId: String) {
        val url = "$baseUrl/api/v1/uploads/${encodePathSegment(uploadId)}/complete"
        var lastError: IOException? = null

        for (attempt in 0..retryDelaysMs.size) {
            currentCoroutineContext().ensureActive()
            if (attempt > 0) {
                delay(retryDelaysMs[attempt - 1])
                currentCoroutineContext().ensureActive()
            }
            try {
                val req = requestBuilder(url, token)
                    .post(EMPTY_BODY)
                    .build()

                httpClient.newCall(req).execute().use { resp ->
                    val raw = resp.body?.string().orEmpty()
                    if (resp.isSuccessful) {
                        return
                    }
                    val apiErr = ApiException(resp.code, parseErrorMessage(resp.code, raw))
                    if (!isRetryableStatus(resp.code)) {
                        throw apiErr
                    }
                    lastError = apiErr
                }
            } catch (e: ApiException) {
                if (!isRetryableStatus(e.statusCode)) throw e
                lastError = e
            } catch (e: IOException) {
                lastError = e
            }
        }

        throw lastError ?: IOException("Failed to finalize upload session $uploadId")
    }

    private fun parseSession(raw: String): UploadSessionState {
        val obj = JSONObject(raw)
        val id = obj.optNonNullString("id", "")
        if (id.isBlank()) {
            throw IOException("Upload session missing id")
        }
        return UploadSessionState(
            id = id,
            receivedBytes = obj.optLong("received_bytes", 0L),
            status = obj.optNonNullString("status", "open")
        )
    }

    private fun parseConflictOffset(raw: String): Long? {
        return try {
            val obj = JSONObject(raw)
            if (obj.has("received_bytes") && !obj.isNull("received_bytes")) {
                obj.getLong("received_bytes")
            } else {
                null
            }
        } catch (_: Exception) {
            null
        }
    }

    private fun isRetryableStatus(code: Int): Boolean {
        return code == 408 || code == 429 || code in 500..599
    }

    private data class UploadSessionState(
        val id: String,
        val receivedBytes: Long,
        val status: String
    )

    private sealed interface ChunkOutcome {
        data class Committed(val receivedBytes: Long) : ChunkOutcome
        data class Resync(val receivedBytes: Long) : ChunkOutcome
    }

    companion object {
        const val DEFAULT_CHUNK_SIZE_BYTES = 4 * 1024 * 1024
        private const val MAX_RESYNCS = 8
        private val DEFAULT_RETRY_DELAYS_MS = longArrayOf(1_500L, 3_000L, 6_000L, 12_000L, 20_000L)
        private val OCTET_STREAM_MEDIA_TYPE = "application/octet-stream".toMediaType()
        private val EMPTY_BODY = ByteArray(0).toRequestBody(null, 0, 0)

        internal fun readFullChunk(input: InputStream, buffer: ByteArray): Int {
            var total = 0
            while (total < buffer.size) {
                val n = input.read(buffer, total, buffer.size - total)
                if (n < 0) break
                if (n > 0) total += n
            }
            return total
        }

        internal fun skipFully(input: InputStream, bytesToSkip: Long) {
            var remaining = bytesToSkip
            val scratch = ByteArray(16 * 1024)
            while (remaining > 0L) {
                val skipped = input.skip(remaining)
                if (skipped > 0L) {
                    remaining -= skipped
                } else {
                    val toRead = minOf(remaining, scratch.size.toLong()).toInt()
                    val n = input.read(scratch, 0, toRead)
                    if (n < 0) {
                        throw IOException("Unexpected EOF while skipping to offset $bytesToSkip")
                    }
                    remaining -= n.toLong()
                }
            }
        }
    }
}
