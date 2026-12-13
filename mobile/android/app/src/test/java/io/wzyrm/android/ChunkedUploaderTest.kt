package io.wzyrm.android

import kotlinx.coroutines.test.runTest
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.util.concurrent.atomic.AtomicInteger

class ChunkedUploaderTest {
    private lateinit var server: MockWebServer
    private lateinit var uploader: ChunkedUploader

    @Before
    fun setUp() {
        server = MockWebServer()
        server.start()
        uploader = ChunkedUploader(
            httpClient = OkHttpClient(),
            chunkSizeBytes = 1024,
            retryDelaysMs = longArrayOf(10L, 10L, 10L)
        )
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    @Test
    fun uploadsMultiChunkPayloadInOrderWithAuthAndDeviceHeaders() = runTest {
        val payload = ByteArray(3500) { i -> (i * 31 % 251).toByte() }
        val assembled = ByteArrayOutputStream()
        val offsets = mutableListOf<Long>()
        val authHeaders = mutableListOf<String?>()
        val deviceHeaders = mutableListOf<String?>()
        var completed = false

        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                authHeaders.add(request.getHeader("Authorization"))
                deviceHeaders.add(request.getHeader("X-Device-Name"))
                return when {
                    request.method == "POST" && request.path == "/api/v1/uploads" -> {
                        val reqJson = JSONObject(request.body.readUtf8())
                        assertEquals("clip.mp4", reqJson.getString("filename"))
                        assertEquals("video/mp4", reqJson.getString("mime_type"))
                        assertEquals(3500L, reqJson.getLong("total_size"))
                        MockResponse().setResponseCode(201).setBody(
                            """{"id":"upl_1","received_bytes":0,"status":"open"}"""
                        )
                    }
                    request.method == "PATCH" && request.path == "/api/v1/uploads/upl_1" -> {
                        val off = request.getHeader("X-Upload-Offset")!!.toLong()
                        assertEquals(assembled.size().toLong(), off)
                        offsets.add(off)
                        assembled.write(request.body.readByteArray())
                        MockResponse().setResponseCode(200).setBody(
                            """{"id":"upl_1","received_bytes":${assembled.size()},"status":"open"}"""
                        )
                    }
                    request.method == "POST" && request.path == "/api/v1/uploads/upl_1/complete" -> {
                        completed = true
                        MockResponse().setResponseCode(200).setBody(
                            """{"id":"upl_1","received_bytes":${assembled.size()},"status":"complete"}"""
                        )
                    }
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }

        val progressUpdates = mutableListOf<Long>()
        val id = uploader.upload(
            hubUrl = server.url("/").toString(),
            token = "tok_secret",
            source = trickleByteSource("clip.mp4", "video/mp4", payload, maxRead = 113)
        ) { p -> progressUpdates.add(p.bytesUploaded) }

        assertEquals("upl_1", id)
        assertEquals(listOf(0L, 1024L, 2048L, 3072L), offsets)
        assertEquals(listOf(1024L, 2048L, 3072L, 3500L), progressUpdates)
        assertArrayEquals(payload, assembled.toByteArray())
        assertEquals(true, completed)
        assertEquals(List(authHeaders.size) { "Bearer tok_secret" }, authHeaders)
        assertEquals(List(deviceHeaders.size) { "android" }, deviceHeaders)
    }

    @Test
    fun recoversFromTransient503AndConflictOffsetMismatch() = runTest {
        val payload = ByteArray(2500) { i -> (i % 199).toByte() }
        val assembled = ByteArrayOutputStream()
        val patchAttempts = AtomicInteger(0)

        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                return when {
                    request.method == "POST" && request.path == "/api/v1/uploads" ->
                        MockResponse().setResponseCode(201).setBody(
                            """{"id":"upl_retry","received_bytes":0,"status":"open"}"""
                        )
                    request.method == "GET" && request.path == "/api/v1/uploads/upl_retry" ->
                        MockResponse().setResponseCode(200).setBody(
                            """{"id":"upl_retry","received_bytes":${assembled.size()},"status":"open"}"""
                        )
                    request.method == "PATCH" && request.path == "/api/v1/uploads/upl_retry" -> {
                        val attempt = patchAttempts.incrementAndGet()
                        val off = request.getHeader("X-Upload-Offset")!!.toLong()
                        val bytes = request.body.readByteArray()
                        if (attempt == 1) {
                            return MockResponse().setResponseCode(503).setBody("""{"error":"temporary"}""")
                        }
                        if (attempt == 3 && off == 1024L) {
                            // Simulate server having persisted only 512 bytes before a crash/resync.
                            val snapshot = assembled.toByteArray().copyOf(512)
                            assembled.reset()
                            assembled.write(snapshot)
                            return MockResponse().setResponseCode(409).setBody(
                                """{"error":"offset mismatch","received_bytes":512}"""
                            )
                        }
                        assertEquals(assembled.size().toLong(), off)
                        assembled.write(bytes)
                        MockResponse().setResponseCode(200).setBody(
                            """{"id":"upl_retry","received_bytes":${assembled.size()},"status":"open"}"""
                        )
                    }
                    request.method == "POST" && request.path == "/api/v1/uploads/upl_retry/complete" ->
                        MockResponse().setResponseCode(200).setBody(
                            """{"id":"upl_retry","received_bytes":${assembled.size()},"status":"complete"}"""
                        )
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }

        val id = uploader.upload(
            hubUrl = server.url("/").toString(),
            token = null,
            source = trickleByteSource("movie.mov", "video/quicktime", payload, maxRead = 512)
        )

        assertEquals("upl_retry", id)
        assertArrayEquals(payload, assembled.toByteArray())
    }

    @Test
    fun handlesZeroByteFileCleanly() = runTest {
        var patchCalls = 0
        var completeCalls = 0

        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                return when {
                    request.method == "POST" && request.path == "/api/v1/uploads" ->
                        MockResponse().setResponseCode(201).setBody("""{"id":"upl_empty","received_bytes":0,"status":"open"}""")
                    request.method == "PATCH" -> {
                        patchCalls++
                        MockResponse().setResponseCode(200)
                    }
                    request.method == "POST" && request.path == "/api/v1/uploads/upl_empty/complete" -> {
                        completeCalls++
                        MockResponse().setResponseCode(200).setBody("""{"id":"upl_empty","received_bytes":0,"status":"complete"}""")
                    }
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }

        val id = uploader.upload(
            hubUrl = server.url("/").toString(),
            token = null,
            source = trickleByteSource("empty.txt", "text/plain", ByteArray(0), maxRead = 64)
        )
        assertEquals("upl_empty", id)
        assertEquals(0, patchCalls)
        assertEquals(1, completeCalls)
    }

    @Test
    fun failsImmediatelyOnUnauthorized() = runTest {
        server.enqueue(MockResponse().setResponseCode(401).setBody("""{"error":"unauthorized"}"""))
        try {
            uploader.upload(
                hubUrl = server.url("/").toString(),
                token = "bad_token",
                source = trickleByteSource("a.bin", "application/octet-stream", ByteArray(32), maxRead = 32)
            )
            fail("Expected ApiException")
        } catch (e: ApiException) {
            assertEquals(401, e.statusCode)
            assertEquals("unauthorized", e.message)
        }
    }

    private fun trickleByteSource(
        filename: String,
        mimeType: String,
        data: ByteArray,
        maxRead: Int
    ): ByteSource = object : ByteSource {
        override val filename: String = filename
        override val mimeType: String = mimeType
        override val sizeBytes: Long = data.size.toLong()

        override fun openStream(skipBytes: Long): InputStream {
            val base = ByteArrayInputStream(data)
            val stream = object : InputStream() {
                override fun read(): Int = base.read()
                override fun read(b: ByteArray, off: Int, len: Int): Int {
                    return base.read(b, off, minOf(len, maxRead))
                }
            }
            if (skipBytes > 0L) {
                ChunkedUploader.skipFully(stream, skipBytes)
            }
            return stream
        }
    }
}
