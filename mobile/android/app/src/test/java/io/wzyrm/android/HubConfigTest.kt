package io.wzyrm.android

import android.content.SharedPreferences
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.lang.reflect.Proxy

class HubConfigTest {
    private val values = mutableMapOf<String, Any?>()
    private var committed = emptyMap<String, Any?>()
    private var writable = true
    private val editor = proxy<SharedPreferences.Editor> { self, method, args ->
        when (method) {
            "putString", "putBoolean" -> self.also { values[args[0] as String] = args[1] }
            "remove" -> self.also { values.remove(args[0] as String) }
            "apply" -> null
            "commit" -> writable.also { if (it) committed = values.toMap() }
            else -> error(method)
        }
    }
    private val prefs = proxy<SharedPreferences> { _, method, args ->
        when (method) {
            "edit" -> editor
            "getBoolean", "getString" -> values[args[0] as String] ?: args[1]
            else -> error(method)
        }
    }
    private val config = HubConfig(prefs)
    private val channels = listOf("_", "music", "general", "inbox", "ideas", "clips", "photos").map {
        ChannelSummary(it, it, it, if (it == "_") "scratchpad" else "stream")
    }

    @Test
    fun pairedLoginIsDurableBeforeOpeningAndReportsFailedWrites() {
        val token = "wzyrm_dev_" + "a".repeat(64)
        assertTrue(config.save("https://desk.ts.net/pair?p=one", token, "lib"))
        values.clear()
        values.putAll(committed)
        val reopened = HubConfig(prefs)
        assertTrue(reopened.isConfigured())
        assertEquals("https://desk.ts.net", reopened.getHubUrl())
        assertEquals(token, reopened.getAuthToken())
        assertEquals("lib", reopened.getLibraryId())
        writable = false
        assertFalse(reopened.save("https://desk.ts.net", "different", "lib"))
        assertEquals(token, committed["auth_token"])
    }

    @Test
    fun retryingAFailedWebSaveCanCommitTheSameInMemoryValue() {
        val token = "wzyrm_dev_" + "f".repeat(64)
        config.save("https://desk.ts.net", null)
        val before = config.connection()
        writable = false
        assertFalse(config.saveWebSession(before, token, "lib"))
        assertNull(committed["auth_token"])
        writable = true
        assertTrue(config.saveWebSession(before, token, "lib"))
        assertEquals(token, committed["auth_token"])
    }

    @Test
    fun webClaimCanReplaceOnlyTheCurrentlyLoadedSession() {
        val url = "http://192.168.1.8:8123"
        val token = "wzyrm_dev_" + "a".repeat(64)
        val second = "wzyrm_dev_" + "b".repeat(64)
        config.save(url, null)
        val before = config.connection()
        assertTrue(config.saveWebSession(before, token, "lib"))
        val current = config.connection()
        assertTrue(current != before)
        assertEquals(token, HubConfig(prefs).getAuthToken())
        assertEquals("lib", HubConfig(prefs).getLibraryId())
        assertFalse(config.saveWebSession(before, second, "lib"))
        assertTrue(config.saveWebSession(current, second, "lib"))
        assertEquals(second, HubConfig(prefs).getAuthToken())
        config.save("https://desk.ts.net", null)
        assertFalse(config.saveWebSession(current, token, "lib"))
        assertNull(config.getAuthToken())
    }

    @Test
    fun olderWebViewCookieIsRecoveredOnlyAfterVerificationAndNeverOverridesNewSetup() = runTest {
        MockWebServer().use { server ->
            val url = HubUrl.normalize(server.url("/").toString())
            val token = "wzyrm_dev_" + "e".repeat(64)
            val old = "wzyrm_dev_" + "d".repeat(64)
            val cookies = "other=value; wzyrm_session=$token"
            values["hub_url"] = "$url/pair"
            values["auth_token"] = old
            val client = WzyrmApiClient()
            val prior = config.connection()
            server.enqueue(MockResponse().setResponseCode(503))
            val failed = runCatching { prior.recoverSession(config, client, cookies) }
            assertEquals(503, (failed.exceptionOrNull() as ApiException).statusCode)
            assertEquals(old, config.getAuthToken())
            server.enqueue(MockResponse().setResponseCode(401).setBody("""{"error":"invalid_device_session"}"""))
            assertEquals(prior, prior.recoverSession(config, client, cookies))
            server.enqueue(MockResponse().setBody("""{"hub":{"library_id":"verified"}}"""))
            assertEquals(token, prior.recoverSession(config, client, cookies).token)
            assertEquals("verified", HubConfig(prefs).getLibraryId())
            assertEquals(token, config.getAuthToken())
            assertEquals("Bearer $token", server.takeRequest().getHeader("Authorization"))
            config.save(url, old)
            val replacement = config.connection()
            assertEquals(replacement, replacement.recoverSession(config, client, cookies))
            config.save(url, null)
            config.webUpdated(replacement)
            assertTrue(config.needsWebUpdate())
            assertNull(config.connection().recoverSession(config, client, cookies).token)
            config.webUpdated(config.connection())
            assertFalse(config.needsWebUpdate())
            assertEquals(3, server.requestCount)
        }
    }

    @Test
    fun reopenedShareSheetUsesTheClaimedBearerThroughAnOutageAndRevocation() = runTest {
        MockWebServer().use { server ->
            val token = "wzyrm_dev_" + "c".repeat(64)
            server.enqueue(MockResponse().setBody("""{"id":"qr","status":"requested","verify_code":"123456"}"""))
            server.enqueue(MockResponse().setBody("""{"id":"qr","status":"approved","verify_code":"123456"}"""))
            server.enqueue(MockResponse().setBody("""{"session_token":"$token","library_id":"lib","device":{"id":"phone"}}"""))
            val link = requireNotNull(HubUrl.parsePairingLink(server.url("/pair?p=invite").toString()))
            val client = WzyrmApiClient()
            val claim = client.pairDevice(link, "Pixel", pollIntervalMs = 1)
            assertTrue(config.save(link.hubUrl, claim.sessionToken, claim.libraryId))
            repeat(3) { assertNull(server.takeRequest().getHeader("Authorization")) }
            for (status in listOf(503, 200, 401)) {
                values.clear()
                values.putAll(committed)
                val phone = HubConfig(prefs)
                server.enqueue(MockResponse().setResponseCode(status).setBody(if (status == 200) "[]" else "{}"))
                val result = runCatching { client.listChannels(phone.getHubUrl(), phone.getAuthToken()) }
                if (status == 200) assertTrue(result.isSuccess)
                else assertEquals(status, (result.exceptionOrNull() as ApiException).statusCode)
                val request = server.takeRequest()
                assertEquals("Bearer $token", request.getHeader("Authorization"))
                assertFalse(request.path.orEmpty().contains("invite"))
                assertEquals(token, phone.getAuthToken())
            }
        }
    }

    @Test
    fun changingHubDoesNotForwardThePrefilledToken() {
        config.save("https://first.test", "private")
        config.save("https://FIRST.test:443/#/music", config.getAuthToken())
        assertEquals("private", config.getAuthToken())
        assertEquals(null, config.tokenForHub("http://first.test", "private"))
        assertEquals(null, config.tokenForHub("https://first.test:8443", " private "))
        assertEquals("replacement", config.tokenForHub("second.test", "replacement"))
        config.save("https://second.test", config.getAuthToken())
        assertEquals(null, config.getAuthToken())
        config.save("https://first.test", "private")
        config.save("https://second.test", "replacement")
        assertEquals("replacement", config.getAuthToken())
    }

    @Test
    fun latestFourDistinctChannelsComeFirstAndGeneralStaysAccessible() {
        assertEquals("general", config.shareDestination(channels))
        listOf("inbox", "photos", "ideas", "music", "clips", " music ", "").forEach(config::rememberChannel)
        val reopened = HubConfig(prefs)
        assertEquals(listOf("music", "clips", "ideas", "photos"), reopened.recentChannels())
        assertEquals("music", reopened.shareDestination(channels))
        assertEquals(
            listOf("music", "clips", "ideas", "photos", "general", "inbox", "_"),
            HubConfig.orderChannelsForShare(channels, reopened.recentChannels()).map { it.slug }
        )
    }

    @Test
    fun quickSaveSkipsExpiringChannelsAfterRefreshAndReopen() = runTest {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""
                [{"id":"a","slug":"music","default_ttl_sec":600},
                 {"id":"b","slug":"general","default_ttl_sec":60},
                 {"id":"c","slug":"ideas"}]
            """.trimIndent()))
            val channels = WzyrmApiClient().listChannels(server.url("/").toString(), null)
            assertEquals("ideas", HubConfig.pickDefaultChannelSlug(channels))
            config.rememberChannel("music")
            config.saveCachedChannels(channels)
            val reopened = HubConfig(prefs)
            assertEquals("ideas", reopened.shareDestination(reopened.getCachedChannels()))
        }
    }

    @Test
    fun quickSaveFollowsTheOriginalChannelWhenAnotherTakesItsName() {
        val old = ChannelSummary("channel-a", "music", "Music", "stream")
        val other = ChannelSummary("channel-b", "films", "Films", "stream")
        config.saveCachedChannels(listOf(old, other))
        config.rememberChannel("music")
        config.saveCachedChannels(listOf(other.copy(slug = "music"), old.copy(slug = "loops")))
        val reopened = HubConfig(prefs)
        assertEquals("loops", reopened.shareDestination(reopened.getCachedChannels()))
        assertEquals(listOf("loops"), reopened.recentChannels())
    }

    @Test
    fun temporaryShareDoesNotReplaceTheLastPermanentDestination() {
        config.rememberChannel("music")
        config.rememberChannel("_")
        assertEquals("music", config.shareDestination(channels))
    }

    @Test
    fun scratchpadMustBePickedForEachTemporaryShare() {
        config.rememberChannel("_")
        assertEquals("general", config.shareDestination(channels))
    }

    @Test
    fun missingDestinationFallsBackToGeneralWithoutRestoringRemovedChips() {
        config.rememberChannel("general")
        config.rememberChannel("removed")
        assertEquals("general", config.shareDestination(channels))
        val ordered = HubConfig.orderChannelsForShare(channels, config.recentChannels())
        assertEquals(1, ordered.count { it.slug == "general" })
        assertFalse(ordered.any { it.slug == "removed" })
        assertEquals("_", ordered.last().slug)
    }

    @Test
    fun quickSaveIsOptInAndSurvivesReopening() {
        assertFalse(config.quickSaveOnShare)
        config.quickSaveOnShare = true
        assertTrue(HubConfig(prefs).quickSaveOnShare)
        HubConfig(prefs).quickSaveOnShare = false
        assertFalse(config.quickSaveOnShare)
    }

    @Test
    fun channelStateFollowsTheLibraryAcrossHubMoves() {
        config.save("https://desk.example", null, "library-a")
        config.saveCachedChannels(channels)
        config.rememberChannel("music")
        config.save("https://studio.example", null, "library-a")
        assertEquals("music", config.shareDestination(config.getCachedChannels()))
        config.save("https://studio.example", null, "library-b")
        assertEquals(HubConfig.defaultChannels(), config.getCachedChannels())
        assertTrue(config.recentChannels().isEmpty())
        assertEquals("general", config.shareDestination(config.getCachedChannels()))
    }

    private inline fun <reified T> proxy(crossinline call: (Any, String, Array<out Any?>) -> Any?): T =
        Proxy.newProxyInstance(javaClass.classLoader, arrayOf(T::class.java)) { self, method, args ->
            call(self, method.name, args ?: emptyArray())
        } as T
}
