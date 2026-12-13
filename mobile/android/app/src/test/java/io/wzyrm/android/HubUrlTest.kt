package io.wzyrm.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HubUrlTest {
    @Test
    fun normalizeDefaultsTailscaleDomainToHttps() {
        assertEquals("https://mac-mini.tail1234.ts.net", HubUrl.normalize("mac-mini.tail1234.ts.net/"))
        assertEquals("https://hub.example.com", HubUrl.normalize("  https://hub.example.com///  "))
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
}
