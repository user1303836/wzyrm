package io.wzyrm.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertThrows
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

class PendingShareTest {
    @get:Rule val temp = TemporaryFolder()

    private fun source(size: Long) = object : ByteSource {
        override val filename = "clip.wav"
        override val mimeType = "audio/wav"
        override val sizeBytes = size
        override fun openStream(skipBytes: Long) = "audio".byteInputStream().apply { skip(skipBytes) }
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
