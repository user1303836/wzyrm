package io.wzyrm.android

import kotlinx.coroutines.test.runTest
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.SocketPolicy
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File
import java.util.concurrent.CompletableFuture
import java.util.concurrent.TimeUnit

class PendingShareTest {
    @get:Rule val temp = TemporaryFolder()

    private fun source(size: Long) = object : ByteSource {
        override val filename = "clip.wav"
        override val mimeType = "audio/wav"
        override val sizeBytes = size
        override fun openStream(skipBytes: Long) = "audio".byteInputStream().apply { skip(skipBytes) }
    }

    private fun staged(body: String): UploadTask {
        val hub = "https://desk.test"
        val share = PendingShare("music", body, listOf("work"), true, listOf(source(5)), "ch", "desk")
        val id = share.stage(temp.root, hub)
        return UploadTask(temp.root, hub, null, id, share.channel)
    }

    @Test
    fun cancellingOneShareLeavesOtherUploadsAndIgnoresAStaleCancel() {
        val queue = UploadQueue()
        val first = staged("first")
        val second = staged("second")
        val third = staged("third")
        listOf(first, second, third, second).forEach(queue::enqueue)
        assertTrue(queue.cancel(third.id))
        assertFalse(third.dir.exists())
        assertEquals(first, queue.current)
        assertTrue(queue.cancel(first.id))
        assertFalse(first.dir.exists())
        assertFalse(queue.cancel(first.id))
        assertEquals(second, queue.current)
        assertEquals("second", PendingShare.read(second.dir).body)
        queue.finish(second, saved = true)
        assertFalse(second.dir.exists())
        assertEquals(null, queue.current)
    }

    @Test
    fun cancelInterruptsOnlyTheSelectedBlockingHttpCall() {
        val queue = UploadQueue()
        val client = WzyrmApiClient.defaultHttpClient()
        val first = staged("first")
        val second = staged("second")
        queue.enqueue(first)
        queue.enqueue(second)
        MockWebServer().use { server ->
            val calls = listOf(first, second).map { task ->
                server.enqueue(MockResponse().setSocketPolicy(SocketPolicy.NO_RESPONSE))
                task.client(client).newCall(Request.Builder().url(server.url("/${task.id}")).build())
            }
            val results = calls.map { call ->
                CompletableFuture.supplyAsync { runCatching { call.execute().close() }.isFailure }
            }
            try {
                repeat(2) { assertNotNull(server.takeRequest(5, TimeUnit.SECONDS)) }
                queue.cancel(first.id)
                assertTrue(results.first().get(5, TimeUnit.SECONDS))
                assertTrue(calls.first().isCanceled())
                assertFalse(calls.last().isCanceled())
                queue.pause()
                assertTrue(results.last().get(5, TimeUnit.SECONDS))
                assertTrue(calls.last().isCanceled())
                assertTrue(second.dir.exists())
            } finally {
                calls.forEach { it.cancel() }
            }
        }
    }

    @Test
    fun timeoutLeavesActiveAndWaitingSharesOnDiskForTheOriginalLibrary() {
        val queue = UploadQueue()
        val active = staged("active")
        val waiting = staged("waiting")
        queue.enqueue(active)
        queue.enqueue(waiting)
        queue.pause()
        assertEquals(null, queue.current)
        queue.finish(active, saved = true)
        assertFalse(queue.cancel(active.id))
        assertTrue(PendingShare.pendingIds(temp.root, active.hubUrl, "different").isEmpty())
        val ids = PendingShare.pendingIds(temp.root, active.hubUrl, "desk")
        assertEquals(setOf(active.id, waiting.id), ids.toSet())
        val restarted = UploadQueue()
        for (id in ids) {
            val task = UploadTask(temp.root, active.hubUrl, null, id, "music")
            restarted.enqueue(task)
            val share = PendingShare.read(task.dir)
            assertEquals(if (id == active.id) "active" else "waiting", share.body)
            assertEquals("ch", share.channelId)
            assertEquals("audio", share.files.single().openStream().bufferedReader().use { it.readText() })
            assertEquals(id, restarted.current?.id)
            restarted.finish(task, saved = false)
        }
        assertEquals(ids, PendingShare.pendingIds(temp.root, active.hubUrl, "desk"))
    }

    @Test
    fun failedShareRoundTripsOnlyForTheOriginalHub() {
        val root = PendingShare.root(temp.root, "https://first.test")
        assertNotEquals(root, PendingShare.root(temp.root, "https://second.test"))
        val dir = File(root, "capture")
        val share = PendingShare("music", "keep this", listOf("work"), true, listOf(source(5), source(-1)))
        share.retain(dir)
        share.retain(dir)
        val restored = PendingShare.read(dir)
        assertEquals(share.copy(files = emptyList()), restored.copy(files = emptyList()))
        assertEquals(listOf("clip.wav", "clip.wav"), restored.files.map { it.filename })
        assertEquals("dio", restored.files.first().openStream(2).bufferedReader().use { it.readText() })
        assertEquals(5L, restored.files.last().sizeBytes)
    }

    @Test
    fun retryRetainsLibraryIdentityAcrossAHubReplacement() = runTest {
        val dir = temp.newFolder("original-library")
        File(dir, "share.json").writeText(
            """{"channel":"general","library_id":"desk","body":"note","tags":[],"clipboard":false,"files":[]}"""
        )
        val retry = File(temp.root, "retry")
        PendingShare.read(dir).retain(retry)
        val data = org.json.JSONObject(File(retry, "share.json").readText())
        assertEquals("desk", data.optString("library_id"))
        val saved = PendingShare.read(retry)
        MockWebServer().use { server ->
            val client = WzyrmApiClient()
            val url = server.url("/").toString()
            server.enqueue(MockResponse().setBody("""{"library_id":"other"}"""))
            val failure = runCatching { saved.verifyRetryLibrary(client, url) }.exceptionOrNull()
            assertEquals("Reconnect to the original library to retry this share.", failure?.message)
            val request = server.takeRequest()
            assertEquals("/api/v1/health", request.path)
            assertEquals(null, request.getHeader("Authorization"))
            server.enqueue(MockResponse().setBody("""{"library_id":"desk"}"""))
            saved.verifyRetryLibrary(client, url)
        }
    }

    @Test
    fun retryPreservesTheDestinationIdEvenIfTheOldSlugIsReused() {
        val dir = temp.newFolder("old")
        File(dir, "share.json").writeText(
            """{"channel":"music","channel_id":"channel-a","body":"song","tags":[],"clipboard":false,"files":[]}"""
        )
        val retry = File(temp.root, "retry")
        PendingShare.read(dir).retain(retry)
        val data = org.json.JSONObject(File(retry, "share.json").readText())
        assertEquals("channel-a", data.optString("channel_id"))
    }

    @Test
    fun partialCopiesAreNotPresentedAsRecoverable() {
        val dir = File(temp.root, "truncated")
        assertThrows(IllegalStateException::class.java) {
            PendingShare("general", "note", emptyList(), false, listOf(source(80))).retain(dir)
        }
        assertFalse(dir.exists())
    }
}
