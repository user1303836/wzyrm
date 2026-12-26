package io.wzyrm.android

import android.content.Intent
import java.net.URI
import java.net.URLDecoder
import java.util.Locale

data class PairingLink(
    val hubUrl: String,
    val pairToken: String,
    val id: String? = null
)

object HubUrl {
    private val EXPLICIT_SCHEME_REGEX = Regex("^[a-zA-Z][a-zA-Z0-9+.-]*://")
    private val NON_PORT_SCHEME_REGEX = Regex("^[a-zA-Z][a-zA-Z0-9+.-]*:(?!\\d+(/|$))")
    private val IPV4_172_REGEX = Regex("^172\\.(\\d+)\\.")
    private val IPV4_100_REGEX = Regex("^100\\.(\\d+)\\.")

    fun normalize(raw: String): String {
        val base = withScheme(raw.substringBefore('#').substringBefore('?'))
        val uri = runCatching { URI(base) }.getOrNull() ?: return base
        return if (uri.path.equals("/pair", ignoreCase = true)) extractOrigin(uri) ?: base else base
    }

    fun origin(url: String): String? = runCatching { extractOrigin(URI(url)) }.getOrNull()

    fun incomingPairing(data: String?, flags: Int, restored: Boolean): PairingLink? {
        if (restored || flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY != 0) return null
        return parsePairingLink(data.orEmpty())
    }

    private fun withScheme(raw: String): String {
        val trimmed = raw.trim().trimEnd('/')
        if (trimmed.isEmpty()) return ""
        if (EXPLICIT_SCHEME_REGEX.containsMatchIn(trimmed) || NON_PORT_SCHEME_REGEX.containsMatchIn(trimmed)) {
            return trimmed
        }
        val scheme = if (isLocalOrTailnetIpHost(trimmed)) "http" else "https"
        return "$scheme://$trimmed"
    }

    fun isValid(raw: String): Boolean = origin(normalize(raw)) != null

    fun isSameOrigin(hubUrl: String, targetUrl: String): Boolean {
        val hub = origin(normalize(hubUrl)) ?: return false
        return hub == origin(targetUrl.trim())
    }

    fun parsePairingLink(raw: String): PairingLink? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return null

        return try {
            val normalizedInput = if (EXPLICIT_SCHEME_REGEX.containsMatchIn(trimmed) || NON_PORT_SCHEME_REGEX.containsMatchIn(trimmed)) {
                trimmed
            } else if (trimmed.contains("/pair", ignoreCase = true) || trimmed.contains("#pair")) {
                withScheme(trimmed)
            } else {
                return null
            }

            val uri = URI(normalizedInput)
            val scheme = uri.scheme?.lowercase(Locale.US) ?: return null
            val fragment = uri.rawFragment.orEmpty().removePrefix("/")
            val pairHash = Regex("^pair[?&=/]").containsMatchIn(fragment)
            val path = uri.path.orEmpty().trimEnd('/')
            val params = parseQueryParams(uri.rawQuery)
            val hub = when (scheme) {
                "wzyrm" -> {
                    if (!uri.host.equals("pair", ignoreCase = true) || path.isNotEmpty() ||
                        uri.port != -1 || uri.rawUserInfo != null || fragment.isNotEmpty()) return null
                    val target = listOfNotNull(params["url"], params["hub"]).singleOrNull() ?: return null
                    origin(normalize(target)) ?: return null
                }
                "http", "https" -> {
                    if (!path.equals("/pair", ignoreCase = true) && !(path.isEmpty() && pairHash)) return null
                    if (fragment.startsWith("pair/")) {
                        val parts = fragment.drop(5).split('/')
                        if (parts.size > 2) return null
                        if (parts.size == 2) require(params.put("id", parts.first()) == null)
                        require(params.put("p", parts.last()) == null)
                    } else {
                        val fields = parseQueryParams(if (pairHash && !fragment.startsWith("pair=")) fragment.drop(5) else fragment)
                        val pairKey = if (fields.keys.any { it in TOKEN_KEYS }) "id" else "p"
                        for ((key, value) in fields) {
                            require(params.put(if (key == "pair") pairKey else key, value) == null)
                        }
                    }
                    extractOrigin(uri) ?: return null
                }
                else -> return null
            }
            val pairToken = TOKEN_KEYS.mapNotNull { params[it] }.singleOrNull() ?: return null
            if (!Regex("[A-Za-z0-9._~+/-]{1,512}={0,2}").matches(pairToken)) return null
            val id = params["id"]
            if (id != null && !Regex("[A-Za-z0-9_-]{1,128}").matches(id)) return null
            PairingLink(hub, pairToken, id)
        } catch (_: Exception) {
            null
        }
    }

    private fun extractOrigin(uri: URI): String? {
        val scheme = uri.scheme?.lowercase(Locale.US) ?: return null
        if (scheme != "http" && scheme != "https") return null
        val host = uri.host?.takeIf { it.isNotBlank() }?.lowercase(Locale.US) ?: return null
        val port = uri.port
        if (uri.rawUserInfo != null || (port != -1 && port !in 1..65535)) return null
        val defaultPort = if (scheme == "https") 443 else 80
        return if (port > 0 && port != defaultPort) {
            "$scheme://$host:$port"
        } else {
            "$scheme://$host"
        }
    }

    private val TOKEN_KEYS = listOf("p", "pair_token", "token")

    private fun parseQueryParams(rawQuery: String?): MutableMap<String, String> {
        val out = LinkedHashMap<String, String>()
        rawQuery.orEmpty().split('&').forEach { pair ->
            if (pair.isEmpty()) return@forEach
            val idx = pair.indexOf('=')
            val key = decodeQueryComponent(if (idx >= 0) pair.substring(0, idx) else pair)
            val value = if (idx >= 0) decodeQueryComponent(pair.substring(idx + 1)) else ""
            if (key.isNotEmpty()) require(out.put(key, value) == null)
        }
        return out
    }

    private fun decodeQueryComponent(raw: String): String {
        return try {
            URLDecoder.decode(raw, "UTF-8")
        } catch (_: Exception) {
            raw
        }
    }

    fun parseTags(raw: String): List<String> {
        if (raw.isBlank()) return emptyList()
        val seen = LinkedHashSet<String>()
        raw.split(',', ' ', '\n', '\t').forEach { part ->
            val cleaned = part.trim().trimStart('#').trim()
            if (cleaned.isNotEmpty()) {
                seen.add(cleaned)
            }
        }
        return seen.toList()
    }

    fun formatBytes(bytes: Long): String {
        if (bytes < 0L) return ""
        if (bytes < 1024L) return "$bytes B"
        val kb = bytes / 1024.0
        if (kb < 1024.0) return String.format(Locale.US, "%.1f KB", kb)
        val mb = kb / 1024.0
        if (mb < 1024.0) return String.format(Locale.US, "%.1f MB", mb)
        val gb = mb / 1024.0
        return String.format(Locale.US, "%.2f GB", gb)
    }

    private fun isLocalOrTailnetIpHost(hostSpec: String): Boolean {
        val hostPort = hostSpec.substringBefore('/').lowercase(Locale.US)
        if (hostPort.startsWith("[::1]") || hostPort.startsWith("::1")) return true
        val bare = hostPort.substringBefore(':')
        if (
            bare == "localhost" ||
            bare == "127.0.0.1" ||
            bare == "0.0.0.0" ||
            bare.endsWith(".local") ||
            bare.endsWith(".lan") ||
            bare.startsWith("192.168.") ||
            bare.startsWith("10.")
        ) {
            return true
        }
        IPV4_172_REGEX.find(bare)?.groupValues?.getOrNull(1)?.toIntOrNull()?.let { second ->
            if (second in 16..31) return true
        }
        IPV4_100_REGEX.find(bare)?.groupValues?.getOrNull(1)?.toIntOrNull()?.let { second ->
            if (second in 64..127) return true
        }
        return false
    }
}
