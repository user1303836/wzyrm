package io.wzyrm.android

import android.content.Intent
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HubUrlTest {
    @Test
    fun savedPairingAddressesAlwaysReopenAtTheHub() {
        for (origin in listOf("http://192.168.1.5:8111", "https://desk.tail1234.ts.net")) {
            for (path in listOf("/pair", "/pair/", "/pair?p=old", "/pair#token=old", "/#pair=old")) {
                assertEquals(origin, HubUrl.normalize(origin + path))
            }
            for (path in listOf("/pair/?p=abc", "/pair#token=abc", "/#pair=abc", "/#/pair?pair_token=abc")) {
                assertEquals(PairingLink(origin, "abc"), HubUrl.parsePairingLink(origin + path))
            }
            assertEquals("$origin/base/pair", HubUrl.normalize("$origin/base/pair"))
            assertNull(HubUrl.parsePairingLink("$origin/pair?p=abc&p=def"))
            assertNull(HubUrl.parsePairingLink("$origin/pair?p=abc#token=def"))
            assertNull(HubUrl.parsePairingLink("$origin/#channel?p=abc"))
        }
        assertNull(HubUrl.parsePairingLink("https://a@hub.test/pair?p=abc"))
        assertNull(HubUrl.parsePairingLink("https://hub.test:99999/pair?p=abc"))
        assertNull(HubUrl.parsePairingLink("wzyrm://pair?url=desk.ts.net&hub=other.ts.net&p=abc"))
        assertNull(HubUrl.parsePairingLink("wzyrm://pair?url=desk.ts.net&p=abc&token=def"))
        assertEquals(PairingLink("https://desk.ts.net", "one+two", "qr_1"),
            HubUrl.parsePairingLink("wzyrm://pair?url=https%3A%2F%2Fdesk.ts.net&p=one%2Btwo&id=qr_1"))
    }

    @Test
    fun aHistoryLaunchOrRestoredActivityNeverReplaysAnInvite() {
        val uri = "wzyrm://pair?url=https%3A%2F%2Fdesk.ts.net&p=one"
        assertEquals(PairingLink("https://desk.ts.net", "one"), HubUrl.incomingPairing(uri, 0, false))
        assertNull(HubUrl.incomingPairing(uri, Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY or Intent.FLAG_ACTIVITY_NEW_TASK, false))
        assertNull(HubUrl.incomingPairing(uri, 0, true))
        assertNull(HubUrl.incomingPairing(null, 0, false))
    }

    @Test
    fun normalizeDefaultsTailscaleDomainToHttps() {
        assertEquals("https://mac-mini.tail1234.ts.net", HubUrl.normalize("mac-mini.tail1234.ts.net/"))
        assertEquals("https://hub.example.com", HubUrl.normalize("  https://hub.example.com///  "))
    }

    @Test
    fun pastedChannelLinksYieldUsableHubBasesAndRetainPairingTokensOnlyDuringPairing() {
        assertEquals("https://hub.test/base", HubUrl.normalize("https://hub.test/base/?token=abc#channel/notes"))
        assertEquals("http://desk.local:7433", HubUrl.normalize("desk.local:7433/#channel/music"))
        assertFalse(HubUrl.isValid("https://user:secret@hub.test"))
        assertFalse(HubUrl.isValid("http://localhost:65536"))
        assertFalse(HubUrl.isValid("http://localhost:0"))
        assertEquals(PairingLink("http://desk.local:7433", "abc"), HubUrl.parsePairingLink("desk.local:7433/pair?p=abc"))
    }

    @Test
    fun normalizeDefaultsLocalAndLanSpecsToHttp() {
        assertEquals("http://127.0.0.1:7433", HubUrl.normalize("127.0.0.1:7433"))
        assertEquals("http://localhost:7433", HubUrl.normalize("localhost:7433/"))
        assertEquals("http://192.168.1.42:7433", HubUrl.normalize("192.168.1.42:7433"))
        assertEquals("http://10.0.0.5:7433", HubUrl.normalize("10.0.0.5:7433"))
        assertEquals("http://172.20.0.8:7433", HubUrl.normalize("172.20.0.8:7433"))
        assertEquals("http://100.100.10.5:7433", HubUrl.normalize("100.100.10.5:7433"))
        assertEquals("http://mac-mini.local:7433", HubUrl.normalize("mac-mini.local:7433"))
    }

    @Test
    fun isValidRejectsBlankAndUnsupportedSchemes() {
        assertTrue(HubUrl.isValid("mac-mini.tail1234.ts.net"))
        assertTrue(HubUrl.isValid("mac-mini.tail1234.ts.net:8443"))
        assertTrue(HubUrl.isValid("http://192.168.1.10:7433"))
        assertFalse(HubUrl.isValid(""))
        assertFalse(HubUrl.isValid("   "))
        assertFalse(HubUrl.isValid("ftp://example.com"))
        assertFalse(HubUrl.isValid("file:///etc/passwd"))
        assertFalse(HubUrl.isValid("javascript:alert(1)"))
        assertFalse(HubUrl.isValid("http://"))
    }

    @Test
    fun isSameOriginHandlesDefaultAndExplicitPorts() {
        assertTrue(HubUrl.isSameOrigin("https://hub.ts.net", "https://hub.ts.net:443/api/v1/items"))
        assertTrue(HubUrl.isSameOrigin("http://192.168.1.10:80", "http://192.168.1.10/channels/_"))
        assertFalse(HubUrl.isSameOrigin("https://hub.ts.net", "http://hub.ts.net/"))
        assertFalse(HubUrl.isSameOrigin("https://hub.ts.net", "https://x.com/post/123"))
        assertFalse(HubUrl.isSameOrigin("http://192.168.1.10:7433", "http://192.168.1.10:8080/"))
    }

    @Test
    fun parseTagsTrimsHashesSplitsAndDeduplicates() {
        assertEquals(
            listOf("inspo", "4k", "s25"),
            HubUrl.parseTags("#inspo, 4k  #s25, inspo")
        )
        assertEquals(emptyList<String>(), HubUrl.parseTags("  , #  "))
    }

    @Test
    fun formatBytesProducesReadableUnits() {
        assertEquals("0 B", HubUrl.formatBytes(0))
        assertEquals("512 B", HubUrl.formatBytes(512))
        assertEquals("1.5 KB", HubUrl.formatBytes(1536))
        assertEquals("4.0 MB", HubUrl.formatBytes(4L * 1024 * 1024))
        assertEquals("2.00 GB", HubUrl.formatBytes(2L * 1024 * 1024 * 1024))
    }

    @Test
    fun parsePairingLinkSupportsDeepLinkAndHttpUrls() {
        assertEquals(
            PairingLink("https://mac-mini.tail1234.ts.net", "ptok_abc123"),
            HubUrl.parsePairingLink("wzyrm://pair?url=https%3A%2F%2Fmac-mini.tail1234.ts.net&p=ptok_abc123")
        )
        assertEquals(
            PairingLink("http://192.168.1.42:7433", "ptok_lan"),
            HubUrl.parsePairingLink("wzyrm://pair?url=192.168.1.42%3A7433&p=ptok_lan")
        )
        assertEquals(
            PairingLink("https://mac-mini.tail1234.ts.net", "ptok_https"),
            HubUrl.parsePairingLink("https://mac-mini.tail1234.ts.net/pair?p=ptok_https")
        )
        assertEquals(
            PairingLink("http://192.168.1.42:7433", "ptok_port"),
            HubUrl.parsePairingLink("http://192.168.1.42:7433/pair?p=ptok_port")
        )
        assertEquals(
            PairingLink("https://mac-mini.tail1234.ts.net", "ptok_bare"),
            HubUrl.parsePairingLink("mac-mini.tail1234.ts.net/pair?p=ptok_bare")
        )

        assertNull(HubUrl.parsePairingLink("https://mac-mini.tail1234.ts.net"))
        assertNull(HubUrl.parsePairingLink("https://mac-mini.tail1234.ts.net/pair"))
        assertNull(HubUrl.parsePairingLink("wzyrm://pair?url=javascript:alert(1)&p=tok"))
        assertNull(HubUrl.parsePairingLink("ftp://example.com/pair?p=tok"))
        assertNull(HubUrl.parsePairingLink(""))
    }
}
