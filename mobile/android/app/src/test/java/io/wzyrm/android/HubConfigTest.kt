package io.wzyrm.android

import android.content.SharedPreferences
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.lang.reflect.Proxy

class HubConfigTest {
    private val values = mutableMapOf<String, Any?>()
    private val editor = proxy<SharedPreferences.Editor> { self, method, args ->
        when (method) {
            "putString", "putBoolean" -> self.also { values[args[0] as String] = args[1] }
            "remove" -> self.also { values.remove(args[0] as String) }
            "apply" -> null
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
