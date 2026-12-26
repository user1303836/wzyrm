package io.wzyrm.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HubConnectionTest {
    private val token = "wzyrm_dev_" + "a".repeat(64)

    @Test
    fun resumeKeepsAHealthyPageAndRepairsLostCookiesOrSameHubReplacements() {
        val hub = HubConnection("https://desk.ts.net", token)
        val saved = "wzyrm_session=$token"
        assertTrue(hub.needsNavigation(null, saved))
        assertFalse(hub.needsNavigation(hub.copy(), saved))
        assertTrue(hub.needsNavigation(hub, null))
        assertTrue(hub.needsNavigation(hub, "theme=light"))
        assertTrue(hub.needsNavigation(hub.copy(token = "previous"), saved))
        assertTrue(hub.needsNavigation(hub.copy(url = "https://other.ts.net"), saved))
        val manual = hub.copy(token = "wzyrm_api")
        assertFalse(manual.needsNavigation(manual, null))
    }

    @Test
    fun matchesTheClaimCookieOnLanAndTailscaleWithoutInjectingTheSecretIntoScripts() {
        for (url in listOf("http://192.168.1.4:8810", "https://desk.ts.net")) {
            val connection = HubConnection(url, token)
            val secure = if (url.startsWith("https:")) "; Secure" else ""
            assertEquals("wzyrm_session=$token; Path=/; Max-Age=31536000; HttpOnly; SameSite=Lax$secure", connection.cookie())
            val script = connection.storageScript(reload = false)
            assertFalse(script.contains(token))
            assertTrue(script.contains("removeItem('wzyrm_token')"))
            assertTrue(script.contains("removeItem('wzyrm_hub_url')"))
            assertTrue(script.contains("window !== window.top"))
        }
    }

    @Test
    fun manualApiTokensNeverBecomeDeviceCookiesAndExplicitClearExpiresTheSession() {
        val api = HubConnection("https://desk.ts.net", "wzyrm_api")
        assertTrue(api.storageScript(reload = true).contains("wzyrm_api"))
        for (connection in listOf(api, api.copy(token = null), api.copy(token = "$token; Domain=ts.net"))) {
            assertEquals("wzyrm_session=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax; Secure", connection.cookie())
        }
    }

    @Test
    fun onlyAnUnambiguousDeviceCookieFromTheActiveTopLevelOriginCanBeImported() {
        val url = "https://desk.ts.net"
        val hub = HubConnection(url, null)
        assertTrue(hub.acceptsSession("$url:443", "$url/pair", true))
        assertFalse(hub.acceptsSession(url, url, false))
        for (other in listOf("http://desk.ts.net", "$url:444", "https://other.ts.net", "about:blank")) {
            assertFalse(hub.acceptsSession(url, other, true))
            assertFalse(hub.acceptsSession(other, url, true))
        }
        assertEquals(token, HubConnection.sessionCookie("other=a; wzyrm_session=$token; theme=light"))
        for (value in listOf(null, "", "other=$token", "wzyrm_session=wzyrm_api", "wzyrm_session=$token; wzyrm_session=$token")) {
            assertNull(HubConnection.sessionCookie(value))
        }
    }
}
