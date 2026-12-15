package io.wzyrm.android

import java.net.URI
import java.net.URLDecoder
import java.util.Locale

data class PairingLink(
    val hubUrl: String,
    val pairToken: String
)

object HubUrl {
    private val EXPLICIT_SCHEME_REGEX = Regex("^[a-zA-Z][a-zA-Z0-9+.-]*://")
    private val NON_PORT_SCHEME_REGEX = Regex("^[a-zA-Z][a-zA-Z0-9+.-]*:(?!\\d+(/|$))")
    private val IPV4_172_REGEX = Regex("^172\\.(\\d+)\\.")
    private val IPV4_100_REGEX = Regex("^100\\.(\\d+)\\.")

    fun normalize(raw: String): String = withScheme(raw.substringBefore('#').substringBefore('?'))

    private fun withScheme(raw: String): String {
        val trimmed = raw.trim().trimEnd('/')
        if (trimmed.isEmpty()) return ""
        if (EXPLICIT_SCHEME_REGEX.containsMatchIn(trimmed) || NON_PORT_SCHEME_REGEX.containsMatchIn(trimmed)) {
            return trimmed
        }
        val scheme = if (isLocalOrTailnetIpHost(trimmed)) "http" else "https"
        return "$scheme://$trimmed"
    }

    fun isValid(raw: String): Boolean {
        val normalized = normalize(raw)
        if (normalized.isEmpty()) return false
        return try {
            val uri = URI(normalized)
            val scheme = uri.scheme?.lowercase(Locale.US) ?: return false
            if (scheme != "http" && scheme != "https") return false
            !uri.host.isNullOrBlank() && uri.rawUserInfo == null && (uri.port == -1 || uri.port in 1..65535)
        } catch (_: Exception) {
            false
        }
    }

    fun isSameOrigin(hubUrl: String, targetUrl: String): Boolean {
        return try {
            val a = URI(normalize(hubUrl))
            val b = URI(targetUrl.trim())
            val schemeA = a.scheme?.lowercase(Locale.US) ?: return false
            val schemeB = b.scheme?.lowercase(Locale.US) ?: return false
            val hostA = a.host?.lowercase(Locale.US) ?: return false
            val hostB = b.host?.lowercase(Locale.US) ?: return false
            schemeA == schemeB && hostA == hostB && effectivePort(schemeA, a.port) == effectivePort(schemeB, b.port)
        } catch (_: Exception) {
            false
        }
    }

    fun parsePairingLink(raw: String): PairingLink? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return null

        return try {
            val normalizedInput = if (EXPLICIT_SCHEME_REGEX.containsMatchIn(trimmed) || NON_PORT_SCHEME_REGEX.containsMatchIn(trimmed)) {
                trimmed
            } else if (trimmed.contains("/pair", ignoreCase = true) && trimmed.contains("?")) {
                withScheme(trimmed)
            } else {
                return null
            }

            val uri = URI(normalizedInput)
            val scheme = uri.scheme?.lowercase(Locale.US) ?: return null
            val params = parseQueryParams(uri.rawQuery)
            val pairToken = (params["p"] ?: params["pair_token"])?.trim().orEmpty()
            if (pairToken.isEmpty() || pairToken.any(Char::isWhitespace)) return null

            if (scheme == "wzyrm") {
                val host = uri.host?.lowercase(Locale.US).orEmpty()
                val path = uri.path?.trim('/').orEmpty().lowercase(Locale.US)
                if (host != "pair" && path != "pair") return null
                val targetRaw = (params["url"] ?: params["hub"])?.trim().orEmpty()
                if (targetRaw.isEmpty()) return null
                val targetHub = normalize(targetRaw)
                if (!isValid(targetHub)) return null
                return PairingLink(hubUrl = extractOrigin(URI(targetHub)) ?: return null, pairToken = pairToken)
            }

            if (scheme == "http" || scheme == "https") {
                val path = uri.path?.trimEnd('/')?.lowercase(Locale.US).orEmpty()
                if (path != "/pair") return null
                val origin = extractOrigin(uri) ?: return null
                return PairingLink(hubUrl = origin, pairToken = pairToken)
            }

            null
        } catch (_: Exception) {
            null
        }
    }

    private fun extractOrigin(uri: URI): String? {
        val scheme = uri.scheme?.lowercase(Locale.US) ?: return null
        if (scheme != "http" && scheme != "https") return null
        val host = uri.host?.takeIf { it.isNotBlank() } ?: return null
        val port = uri.port
        val defaultPort = if (scheme == "https") 443 else 80
        return if (port > 0 && port != defaultPort) {
            "$scheme://$host:$port"
        } else {
            "$scheme://$host"
        }
    }

    private fun parseQueryParams(rawQuery: String?): Map<String, String> {
        if (rawQuery.isNullOrBlank()) return emptyMap()
        val out = LinkedHashMap<String, String>()
        rawQuery.split('&').forEach { pair ->
            if (pair.isEmpty()) return@forEach
            val idx = pair.indexOf('=')
            val key = decodeQueryComponent(if (idx >= 0) pair.substring(0, idx) else pair)
            val value = if (idx >= 0) decodeQueryComponent(pair.substring(idx + 1)) else ""
            if (key.isNotEmpty() && !out.containsKey(key)) {
                out[key] = value
            }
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

    private fun effectivePort(scheme: String, port: Int): Int {
        if (port > 0) return port
        return if (scheme == "https") 443 else 80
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
