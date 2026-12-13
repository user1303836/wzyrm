package io.wzyrm.android

import kotlinx.coroutines.test.runTest
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test

class WzyrmApiClientTest {
    private lateinit var server: MockWebServer
    private lateinit var client: WzyrmApiClient

    @Before
    fun setUp() {
        server = MockWebServer()
        server.start()
        client = WzyrmApiClient(OkHttpClient())
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    @Test
    fun testConnectionParsesStatusSummary() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """
                {
                  "tailscale": {"connected": true},
                  "hub": {"version": "0.1.0", "channel_count": 7, "item_count": 42}
                }
                """.trimIndent()
            )
        )

        val summary = client.testConnection(server.url("/").toString(), "tok_123")
        val req = server.takeRequest()
        assertEquals("GET", req.method)
        assertEquals("/api/v1/status", req.path)
        assertEquals("android", req.getHeader("X-Device-Name"))
        assertEquals("Bearer tok_123", req.getHeader("Authorization"))
        assertEquals("0.1.0", summary.version)
        assertEquals(7, summary.channelCount)
        assertEquals(42, summary.itemCount)
        assertTrue(summary.tailscaleConnected)
    }

    @Test
    fun listChannelsParsesChannelArray() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """
                [
                  {"id":"ch_1","slug":"_","name":"_","kind":"scratchpad"},
                  {"id":"ch_2","slug":"inspo","name":"Inspo","kind":"stream"}
                ]
                """.trimIndent()
            )
        )

        val channels = client.listChannels(server.url("/").toString(), null)
        val req = server.takeRequest()
        assertEquals("/api/v1/channels", req.path)
        assertEquals(null, req.getHeader("Authorization"))
        assertEquals(2, channels.size)
        assertEquals("_", channels[0].slug)
        assertEquals("inspo", channels[1].slug)
    }

    @Test
    fun createItemPostsUploadsTagsAndAndroidDevice() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(201).setBody(
                """{"id":"itm_9","channel_id":"ch_1","channel_slug":"_"}"""
            )
        )

        val created = client.createItem(
            hubUrl = server.url("/").toString(),
            token = "tok_abc",
            channelSlug = "_",
            body = "https://example.com/demo",
            tags = listOf("inspo", "mobile"),
            uploadIds = listOf("upl_1", "upl_2")
        )

        val req = server.takeRequest()
        assertEquals("POST", req.method)
        assertEquals("/api/v1/channels/_/items", req.path)
        assertEquals("android", req.getHeader("X-Device-Name"))
        assertEquals("Bearer tok_abc", req.getHeader("Authorization"))

        val body = JSONObject(req.body.readUtf8())
        assertEquals("https://example.com/demo", body.getString("body"))
        assertEquals("android", body.getString("source_device"))
        assertEquals("inspo", body.getJSONArray("tags").getString(0))
        assertEquals("upl_2", body.getJSONArray("upload_ids").getString(1))
        assertEquals("itm_9", created.id)
        assertEquals("_", created.channelSlug)
    }

    @Test
    fun createItemPropagatesApiErrorMessage() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(403).setBody("""{"error":"missing required scope: items:write:_"}""")
        )
        try {
            client.createItem(server.url("/").toString(), "tok_ro", "_", "hello")
            fail("Expected ApiException")
        } catch (e: ApiException) {
            assertEquals(403, e.statusCode)
            assertEquals("missing required scope: items:write:_", e.message)
        }
    }
}
