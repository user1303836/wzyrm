package io.wzyrm.android

import kotlinx.coroutines.test.runTest
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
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
    fun testConnectionParsesStatusSummaryAndLibraryId() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """
                {
                  "tailscale": {"connected": true},
                  "hub": {"version": "0.1.0", "library_id": "01JLIBTEST0000000000000001", "channel_count": 7, "item_count": 42}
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
        assertEquals("01JLIBTEST0000000000000001", summary.libraryId)
        assertEquals(7, summary.channelCount)
        assertEquals(42, summary.itemCount)
        assertTrue(summary.tailscaleConnected)
    }

    @Test
    fun fetchHealthLibraryIdParsesIdAndHandlesMissing() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"ok":true,"version":"0.1.0","library_id":"01JHEALTH00000000000000002"}"""
            )
        )
        assertEquals(
            "01JHEALTH00000000000000002",
            client.fetchHealthLibraryId(server.url("/").toString(), null)
        )
        assertEquals("/api/v1/health", server.takeRequest().path)

        server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true,"version":"0.1.0"}"""))
        assertNull(client.fetchHealthLibraryId(server.url("/").toString(), null))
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
        assertFalse(body.has("metadata"))
        assertEquals("inspo", body.getJSONArray("tags").getString(0))
        assertEquals("upl_2", body.getJSONArray("upload_ids").getString(1))
        assertEquals("itm_9", created.id)
        assertEquals("_", created.channelSlug)
    }

    @Test
    fun clipboardHandoffIsAnExplicitBooleanForTextLinksAndUploads() = runTest {
        for ((text, uploads) in listOf(
            "a short note" to emptyList(),
            "https://example.org/article" to emptyList(),
            "" to listOf("upl_a", "upl_b")
        )) {
            server.enqueue(MockResponse().setResponseCode(201).setBody("""{"id":"new"}"""))
            client.createItem(
                server.url("/").toString(), "paired", "general", text,
                uploadIds = uploads, sendToClipboard = true
            )
            val request = server.takeRequest()
            assertEquals("Bearer paired", request.getHeader("Authorization"))
            val payload = JSONObject(request.body.readUtf8())
            assertEquals(text, payload.getString("body"))
            assertEquals(true, payload.getJSONObject("metadata").get("send_to_clipboard"))
            assertEquals(uploads.size, payload.optJSONArray("upload_ids")?.length() ?: 0)
        }
    }

    @Test
    fun createItemPropagatesApiErrorMessage() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(403).setBody("""{"error":"missing required scope: items:write:_"}""")
        )
        try {
            client.createItem(server.url("/").toString(), "tok_ro", "general", "hello")
            fail("Expected ApiException")
        } catch (e: ApiException) {
            assertEquals(403, e.statusCode)
            assertEquals("missing required scope: items:write:_", e.message)
        }
    }

    @Test
    fun pickDefaultChannelPrefersGeneralThenFirstPermanentChannel() {
        val scratch = ChannelSummary("c0", "_", "_", "scratchpad")
        val general = ChannelSummary("c1", "general", "General", "stream")
        val inspo = ChannelSummary("c2", "inspo", "Inspo", "stream")
        val music = ChannelSummary("c3", "music", "Music", "stream")

        assertEquals("general", HubConfig.pickDefaultChannelSlug(listOf(scratch, inspo, general, music)))
        assertEquals("inspo", HubConfig.pickDefaultChannelSlug(listOf(scratch, inspo, music)))
        assertEquals("_", HubConfig.pickDefaultChannelSlug(listOf(scratch)))
        assertEquals("general", HubConfig.pickDefaultChannelSlug(emptyList()))

        val ordered = HubConfig.orderChannelsForShare(listOf(scratch, inspo, general, music))
        assertEquals(listOf("general", "inspo", "music", "_"), ordered.map { it.slug })
    }

    @Test
    fun pairDeviceCompletesRequestPollAndClaimLifecycle() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """
                {
                  "id": "pair_1",
                  "verify_code": "482 193",
                  "status": "requested",
                  "library_id": "01JLIBPAIR000000000000001",
                  "hub_name": "Mac Mini",
                  "expires_at": "2026-12-14T05:00:00Z"
                }
                """.trimIndent()
            )
        )
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"id":"pair_1","status":"requested","verify_code":"482 193","device_name":"Galaxy S25","device_kind":"android"}"""
            )
        )
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"id":"pair_1","status":"approved","verify_code":"482 193","device_name":"Galaxy S25","device_kind":"android"}"""
            )
        )
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """
                {
                  "device": {"id": "dev_9", "name": "Galaxy S25", "kind": "android"},
                  "session_token": "wzyrm_dev_abcdef0123456789",
                  "library_id": "01JLIBPAIR000000000000001"
                }
                """.trimIndent()
            )
        )

        var shownCode = ""
        val link = requireNotNull(HubUrl.parsePairingLink(server.url("/#pair=pair_1&token=ptok_secret").toString()))
        val claimed = client.pairDevice(
            link = link,
            deviceName = "Galaxy S25",
            deviceKind = "android",
            devicePlatform = "Android 15",
            pollIntervalMs = 5L,
            onCodeReady = { req -> shownCode = req.verifyCode }
        )

        assertEquals("482 193", shownCode)
        assertEquals("wzyrm_dev_abcdef0123456789", claimed.sessionToken)
        assertEquals("01JLIBPAIR000000000000001", claimed.libraryId)
        assertEquals("dev_9", claimed.deviceId)

        val req1 = server.takeRequest()
        assertEquals("POST", req1.method)
        assertEquals("/api/v1/pairing/request", req1.path)
        assertNull(req1.getHeader("Authorization"))
        val req1Body = JSONObject(req1.body.readUtf8())
        assertEquals("pair_1", req1Body.getString("id"))
        assertEquals("ptok_secret", req1Body.getString("pair_token"))
        assertEquals("Galaxy S25", req1Body.getString("device_name"))
        assertEquals("android", req1Body.getString("device_kind"))
        assertEquals("Android 15", req1Body.getString("device_platform"))

        val req2 = server.takeRequest()
        assertEquals("GET", req2.method)
        assertEquals("/api/v1/pairing/poll?id=pair_1&pair_token=ptok_secret", req2.path)

        val req3 = server.takeRequest()
        assertEquals("GET", req3.method)
        assertEquals("/api/v1/pairing/poll?id=pair_1&pair_token=ptok_secret", req3.path)

        val req4 = server.takeRequest()
        assertEquals("POST", req4.method)
        assertEquals("/api/v1/pairing/claim", req4.path)
        val req4Body = JSONObject(req4.body.readUtf8())
        assertEquals("pair_1", req4Body.getString("id"))
        assertEquals("ptok_secret", req4Body.getString("pair_token"))
    }

    @Test
    fun pairDeviceThrowsRejectedOnDeniedAndExpired() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"id":"pair_denied","verify_code":"111 222","status":"requested"}"""
            )
        )
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"id":"pair_denied","status":"denied","verify_code":"111 222"}"""
            )
        )
        try {
            client.pairDevice(
                link = PairingLink(server.url("/").toString(), "ptok_1"),
                deviceName = "Pixel",
                pollIntervalMs = 5L
            )
            fail("Expected PairingRejectedException")
        } catch (e: PairingRejectedException) {
            assertEquals("denied", e.reason)
        }

        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"id":"pair_exp","verify_code":"333 444","status":"requested"}"""
            )
        )
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"id":"pair_exp","status":"expired","verify_code":"333 444"}"""
            )
        )
        try {
            client.pairDevice(
                link = PairingLink(server.url("/").toString(), "ptok_2"),
                deviceName = "Pixel",
                pollIntervalMs = 5L
            )
            fail("Expected PairingRejectedException")
        } catch (e: PairingRejectedException) {
            assertEquals("expired", e.reason)
        }

        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"id":"pair_410","verify_code":"555 666","status":"requested"}"""
            )
        )
        server.enqueue(
            MockResponse().setResponseCode(410).setBody("""{"error":"pairing_expired"}""")
        )
        try {
            client.pairDevice(
                link = PairingLink(server.url("/").toString(), "ptok_3"),
                deviceName = "Pixel",
                pollIntervalMs = 5L
            )
            fail("Expected PairingRejectedException")
        } catch (e: PairingRejectedException) {
            assertEquals("expired", e.reason)
        }
    }

    @Test
    fun pairNearbyDeviceCompletesNearbyRequestPollAndClaim() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """
                {
                  "id": "pair_lan_1",
                  "pair_token": "ptok_lan_secret",
                  "verify_code": "739 204",
                  "status": "requested",
                  "library_id": "01JNASLIB0000000000000001",
                  "hub_name": "Home NAS",
                  "expires_at": "2026-12-14T05:10:00Z"
                }
                """.trimIndent()
            )
        )
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """{"id":"pair_lan_1","status":"approved","verify_code":"739 204","device_name":"Galaxy S25","device_kind":"android"}"""
            )
        )
        server.enqueue(
            MockResponse().setResponseCode(200).setBody(
                """
                {
                  "device": {"id": "dev_lan_4", "name": "Galaxy S25", "kind": "android"},
                  "session_token": "wzyrm_dev_lan9876543210",
                  "library_id": "01JNASLIB0000000000000001"
                }
                """.trimIndent()
            )
        )

        var shownCode = ""
        var shownHub = ""
        val claimed = client.pairNearbyDevice(
            hubUrl = server.url("/").toString(),
            deviceName = "Galaxy S25",
            deviceKind = "android",
            devicePlatform = "Android 15",
            pollIntervalMs = 5L,
            onCodeReady = { req ->
                shownCode = req.verifyCode
                shownHub = req.hubName.orEmpty()
            }
        )

        assertEquals("739 204", shownCode)
        assertEquals("Home NAS", shownHub)
        assertEquals("wzyrm_dev_lan9876543210", claimed.sessionToken)
        assertEquals("01JNASLIB0000000000000001", claimed.libraryId)

        val req1 = server.takeRequest()
        assertEquals("POST", req1.method)
        assertEquals("/api/v1/pairing/nearby-request", req1.path)
        assertNull(req1.getHeader("Authorization"))
        val body1 = JSONObject(req1.body.readUtf8())
        assertEquals("Galaxy S25", body1.getString("device_name"))
        assertEquals("android", body1.getString("device_kind"))
        assertEquals("Android 15", body1.getString("device_platform"))

        val req2 = server.takeRequest()
        assertEquals("GET", req2.method)
        assertEquals("/api/v1/pairing/poll?id=pair_lan_1&pair_token=ptok_lan_secret", req2.path)

        val req3 = server.takeRequest()
        assertEquals("POST", req3.method)
        assertEquals("/api/v1/pairing/claim", req3.path)
        val body3 = JSONObject(req3.body.readUtf8())
        assertEquals("pair_lan_1", body3.getString("id"))
        assertEquals("ptok_lan_secret", body3.getString("pair_token"))
    }

    @Test
    fun requestNearbyPairingPropagatesForbiddenWhenDisabled() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(403).setBody("""{"error":"lan_discovery_disabled"}""")
        )
        try {
            client.requestNearbyPairing(server.url("/").toString(), "Galaxy S25")
            fail("Expected ApiException")
        } catch (e: ApiException) {
            assertEquals(403, e.statusCode)
            assertEquals("lan_discovery_disabled", e.message)
        }
    }

    @Test
    fun nearbyHubParsesMdnsTxtRecordsAndEndpointUrls() {
        val nas = NearbyHub.fromServiceRecords(
            serviceName = "wzyrm-home",
            host = "192.168.1.50",
            port = 7433,
            attributes = mapOf(
                "v" to "1".toByteArray(),
                "id" to "01JNASLIB0000000000000001".toByteArray(),
                "name" to "Home NAS".toByteArray(),
                "role" to "nas".toByteArray(),
                "pair" to "1".toByteArray()
            )
        )
        assertEquals("Home NAS", nas?.name)
        assertEquals("http://192.168.1.50:7433", nas?.url)
        assertEquals("01JNASLIB0000000000000001", nas?.libraryId)
        assertEquals("nas", nas?.role)
        assertTrue(nas?.pairEnabled == true)

        val ipv6 = NearbyHub.fromServiceRecords(
            serviceName = "Mac Mini",
            host = "fe80::1%wlan0",
            port = 7433,
            attributes = mapOf("pair" to "0".toByteArray())
        )
        assertEquals("http://[fe80::1]:7433", ipv6?.url)
        assertEquals("desktop", ipv6?.role)
        assertEquals(false, ipv6?.pairEnabled)

        assertNull(NearbyHub.fromServiceRecords("bad", "", 7433, emptyMap()))
        assertNull(NearbyHub.fromServiceRecords("bad", "192.168.1.50", 0, emptyMap()))
    }
}
