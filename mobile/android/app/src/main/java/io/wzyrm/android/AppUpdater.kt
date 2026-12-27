package io.wzyrm.android

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import okhttp3.CookieJar
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.security.MessageDigest
import java.util.Locale
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

data class UpdateRequest(
    val url: String,
    val version: String,
    val filename: String,
    val checksumsUrl: String,
    val expectedSha256: String?
)

data class VerifiedUpdate(
    val version: String,
    val apkFile: File,
    val sha256: String
)

sealed class UpdateDownloadResult {
    data class Verified(val update: VerifiedUpdate) : UpdateDownloadResult()
    data class AlreadyInProgress(val activeVersion: String) : UpdateDownloadResult()
}

class UpdateException(message: String, cause: Throwable? = null) : IOException(message, cause)

sealed class UpdateEvent {
    abstract val version: String

    data class Downloading(
        override val version: String,
        val downloadedBytes: Long,
        val totalBytes: Long?,
        val percent: Int?
    ) : UpdateEvent()

    data class Verifying(override val version: String) : UpdateEvent()

    data class PermissionRequired(
        override val version: String,
        val message: String
    ) : UpdateEvent()

    data class Installing(override val version: String) : UpdateEvent()

    data class Idle(override val version: String) : UpdateEvent()

    data class Error(
        override val version: String,
        val message: String
    ) : UpdateEvent()

    fun toJsonString(): String {
        val obj = JSONObject()
        obj.put("version", version)
        when (this) {
            is Downloading -> {
                obj.put("stage", "downloading")
                obj.put("downloaded_bytes", downloadedBytes)
                obj.put("total_bytes", totalBytes ?: JSONObject.NULL)
                obj.put("percent", percent ?: JSONObject.NULL)
            }
            is Verifying -> {
                obj.put("stage", "verifying")
            }
            is PermissionRequired -> {
                obj.put("stage", "permission_required")
                obj.put("message", message)
            }
            is Installing -> {
                obj.put("stage", "installing")
            }
            is Idle -> {
                obj.put("stage", "idle")
            }
            is Error -> {
                obj.put("stage", "error")
                obj.put("message", message)
            }
        }
        return obj.toString()
    }
}

class AppUpdater internal constructor(
    httpClient: OkHttpClient,
    private val updatesDir: File,
    private val releaseDownloadBase: String,
    private val requireHttps: Boolean,
    private val maxApkBytes: Long,
    private val maxChecksumsBytes: Long,
    private val progressIntervalMs: Long,
    private val userAgent: String,
    private val clockMs: () -> Long
) {
    constructor(
        httpClient: OkHttpClient,
        updatesDir: File,
        userAgent: String = DEFAULT_USER_AGENT
    ) : this(
        httpClient = httpClient,
        updatesDir = updatesDir,
        releaseDownloadBase = DEFAULT_RELEASE_DOWNLOAD_BASE,
        requireHttps = true,
        maxApkBytes = DEFAULT_MAX_APK_BYTES,
        maxChecksumsBytes = MAX_CHECKSUMS_BYTES,
        progressIntervalMs = DEFAULT_PROGRESS_INTERVAL_MS,
        userAgent = userAgent,
        clockMs = System::currentTimeMillis
    )

    private val client: OkHttpClient = httpClient.newBuilder()
        .followRedirects(false)
        .followSslRedirects(false)
        .cookieJar(CookieJar.NO_COOKIES)
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .build()

    private val activeVersion = AtomicReference<String?>(null)

    fun activeVersion(): String? = activeVersion.get()

    fun cleanupStaleUpdates(): Int {
        if (activeVersion.get() != null) return 0
        return deleteChildren(updatesDir)
    }

    suspend fun downloadAndVerify(
        request: UpdateRequest,
        onEvent: suspend (UpdateEvent) -> Unit = {}
    ): UpdateDownloadResult {
        val validated = validateRequestForBase(
            rawUrl = request.url,
            rawVersion = request.version,
            rawSha256 = request.expectedSha256,
            releaseDownloadBase = releaseDownloadBase,
            requireHttps = requireHttps
        ) ?: throw UpdateException("Invalid update link.")

        if (!activeVersion.compareAndSet(null, validated.version)) {
            return UpdateDownloadResult.AlreadyInProgress(activeVersion.get() ?: validated.version)
        }

        try {
            return withContext(Dispatchers.IO) {
                prepareUpdatesDir()
                val canonicalDir = updatesDir.canonicalFile
                val partFile = File(canonicalDir, "${validated.filename}.part")
                val finalFile = File(canonicalDir, validated.filename)
                if (partFile.canonicalFile.parentFile != canonicalDir ||
                    finalFile.canonicalFile.parentFile != canonicalDir
                ) {
                    throw UpdateException("Invalid update file path.")
                }

                try {
                    onEvent(
                        UpdateEvent.Downloading(
                            version = validated.version,
                            downloadedBytes = 0L,
                            totalBytes = null,
                            percent = null
                        )
                    )

                    val expectedSha256 = validated.expectedSha256
                        ?: fetchExpectedSha256(validated)

                    val actualSha256 = streamDownloadAndHash(validated, partFile, onEvent)

                    onEvent(UpdateEvent.Verifying(validated.version))
                    if (!constantTimeEqualsAscii(actualSha256, expectedSha256)) {
                        partFile.delete()
                        finalFile.delete()
                        throw UpdateException("Downloaded update failed SHA-256 integrity check.")
                    }

                    promoteVerifiedFile(partFile, finalFile)
                    UpdateDownloadResult.Verified(
                        VerifiedUpdate(
                            version = validated.version,
                            apkFile = finalFile,
                            sha256 = expectedSha256
                        )
                    )
                } catch (e: CancellationException) {
                    partFile.delete()
                    finalFile.delete()
                    throw e
                } catch (e: UpdateException) {
                    partFile.delete()
                    finalFile.delete()
                    throw e
                } catch (e: IOException) {
                    partFile.delete()
                    finalFile.delete()
                    throw UpdateException(e.message?.takeIf { it.isNotBlank() } ?: "Couldn't download the update.", e)
                } catch (e: Exception) {
                    partFile.delete()
                    finalFile.delete()
                    throw UpdateException("Couldn't download the update.", e)
                }
            }
        } finally {
            activeVersion.set(null)
        }
    }

    suspend fun verifyCachedApk(apkFile: File, expectedSha256: String): Boolean = withContext(Dispatchers.IO) {
        val normalizedHash = expectedSha256.trim()
        if (!SHA256_LOWER_HEX_REGEX.matches(normalizedHash)) return@withContext false

        val canonicalDir = runCatching { updatesDir.canonicalFile }.getOrNull() ?: return@withContext false
        val canonicalApk = runCatching { apkFile.canonicalFile }.getOrNull() ?: return@withContext false
        if (canonicalApk.parentFile != canonicalDir) return@withContext false
        if (!canonicalApk.isFile) return@withContext false

        val size = canonicalApk.length()
        if (size <= 0L || size > maxApkBytes) {
            canonicalApk.delete()
            return@withContext false
        }

        var oversized = false
        val actualHash = try {
            val digest = MessageDigest.getInstance("SHA-256")
            val buffer = ByteArray(STREAM_BUFFER_BYTES)
            var total = 0L
            FileInputStream(canonicalApk).use { input ->
                while (true) {
                    currentCoroutineContext().ensureActive()
                    val read = input.read(buffer)
                    if (read == -1) break
                    total += read
                    if (total > maxApkBytes) {
                        oversized = true
                        break
                    }
                    digest.update(buffer, 0, read)
                }
            }
            if (oversized) {
                canonicalApk.delete()
                return@withContext false
            }
            if (total <= 0L) return@withContext false
            toLowerHex(digest.digest())
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            return@withContext false
        }

        val matches = constantTimeEqualsAscii(actualHash, normalizedHash)
        if (!matches) {
            canonicalApk.delete()
        }
        matches
    }

    private fun prepareUpdatesDir() {
        if (updatesDir.exists() && !updatesDir.isDirectory) {
            updatesDir.delete()
        }
        if (!updatesDir.exists() && !updatesDir.mkdirs()) {
            throw UpdateException("Couldn't prepare update storage.")
        }
        deleteChildren(updatesDir)
    }

    private suspend fun fetchExpectedSha256(request: UpdateRequest): String {
        return withValidatedResponse(request.checksumsUrl) { resp ->
            if (!resp.isSuccessful) {
                throw UpdateException("Couldn't verify update checksums (HTTP ${resp.code}).")
            }
            val body = resp.body ?: throw UpdateException("Update checksums response was empty.")
            val contentLength = body.contentLength()
            if (contentLength > maxChecksumsBytes) {
                throw UpdateException("Update checksums file is unexpectedly large.")
            }
            val bytes = ByteArrayOutputStream()
            val buffer = ByteArray(4096)
            var total = 0L
            body.byteStream().use { input ->
                while (true) {
                    currentCoroutineContext().ensureActive()
                    val read = input.read(buffer)
                    if (read == -1) break
                    total += read
                    if (total > maxChecksumsBytes) {
                        throw UpdateException("Update checksums file is unexpectedly large.")
                    }
                    bytes.write(buffer, 0, read)
                }
            }
            val text = bytes.toString(Charsets.UTF_8.name())
            parseSha256Sums(text, request.filename)
                ?: throw UpdateException("Couldn't find SHA-256 checksum for v${request.version}.")
        }
    }

    private suspend fun streamDownloadAndHash(
        request: UpdateRequest,
        partFile: File,
        onEvent: suspend (UpdateEvent) -> Unit
    ): String {
        return withValidatedResponse(request.url) { resp ->
            if (!resp.isSuccessful) {
                throw UpdateException("Update download failed (HTTP ${resp.code}).")
            }
            val body = resp.body ?: throw UpdateException("Update download returned an empty body.")
            val contentLength = body.contentLength()
            if (contentLength > maxApkBytes) {
                throw UpdateException("Update package exceeds the maximum allowed size.")
            }
            val totalBytes = contentLength.takeIf { it > 0L }
            onEvent(
                UpdateEvent.Downloading(
                    version = request.version,
                    downloadedBytes = 0L,
                    totalBytes = totalBytes,
                    percent = if (totalBytes != null) 0 else null
                )
            )

            val digest = MessageDigest.getInstance("SHA-256")
            val buffer = ByteArray(STREAM_BUFFER_BYTES)
            var downloaded = 0L
            var lastEmitMs = clockMs()

            body.byteStream().use { input ->
                FileOutputStream(partFile).use { output ->
                    while (true) {
                        currentCoroutineContext().ensureActive()
                        val read = input.read(buffer)
                        if (read == -1) break
                        downloaded += read
                        if (downloaded > maxApkBytes) {
                            throw UpdateException("Update package exceeds the maximum allowed size.")
                        }
                        output.write(buffer, 0, read)
                        digest.update(buffer, 0, read)

                        val now = clockMs()
                        if (now - lastEmitMs >= progressIntervalMs) {
                            lastEmitMs = now
                            onEvent(
                                UpdateEvent.Downloading(
                                    version = request.version,
                                    downloadedBytes = downloaded,
                                    totalBytes = totalBytes,
                                    percent = computePercent(downloaded, totalBytes)
                                )
                            )
                        }
                    }
                    output.flush()
                }
            }

            if (downloaded <= 0L) {
                throw UpdateException("Downloaded update package was empty.")
            }
            if (contentLength >= 0L && downloaded != contentLength) {
                throw UpdateException("Update download ended before completion.")
            }

            onEvent(
                UpdateEvent.Downloading(
                    version = request.version,
                    downloadedBytes = downloaded,
                    totalBytes = totalBytes,
                    percent = if (totalBytes != null) 100 else null
                )
            )
            toLowerHex(digest.digest())
        }
    }

    private suspend fun <T> withValidatedResponse(
        initialUrl: String,
        block: suspend (Response) -> T
    ): T {
        var currentUrl = initialUrl.toHttpUrlOrNull()
            ?: throw UpdateException("Invalid update URL.")
        enforceAllowedScheme(currentUrl, requireHttps)

        for (hop in 0..MAX_REDIRECTS) {
            currentCoroutineContext().ensureActive()
            val req = Request.Builder()
                .url(currentUrl)
                .header("User-Agent", userAgent)
                .get()
                .build()
            val call = client.newCall(req)
            val cancelHandle = currentCoroutineContext()[Job]?.invokeOnCompletion { cause ->
                if (cause != null) call.cancel()
            }
            try {
                val resp = try {
                    call.execute()
                } catch (e: IOException) {
                    currentCoroutineContext().ensureActive()
                    throw e
                }
                if (resp.code in REDIRECT_CODES) {
                    val location = resp.header("Location")
                    resp.close()
                    if (location.isNullOrBlank()) {
                        throw UpdateException("Update server returned an invalid redirect.")
                    }
                    if (hop == MAX_REDIRECTS) {
                        throw UpdateException("Too many redirects while downloading update.")
                    }
                    currentUrl = resolveValidatedRedirect(currentUrl, location, requireHttps)
                        ?: throw UpdateException("Blocked insecure redirect while downloading update.")
                    continue
                }
                return resp.use { response ->
                    block(response)
                }
            } finally {
                cancelHandle?.dispose()
            }
        }
        throw UpdateException("Too many redirects while downloading update.")
    }

    private fun promoteVerifiedFile(partFile: File, finalFile: File) {
        if (finalFile.exists()) {
            finalFile.delete()
        }
        if (partFile.renameTo(finalFile)) return

        partFile.inputStream().use { input ->
            FileOutputStream(finalFile).use { output ->
                input.copyTo(output, STREAM_BUFFER_BYTES)
                output.flush()
            }
        }
        partFile.delete()
    }

    private fun deleteChildren(dir: File): Int {
        val children = dir.listFiles() ?: return 0
        var deleted = 0
        for (child in children) {
            if (child.deleteRecursively()) {
                deleted++
            }
        }
        return deleted
    }

    companion object {
        const val UPDATES_DIR_NAME = "updates"
        const val APK_MIME_TYPE = "application/vnd.android.package-archive"
        const val UPDATE_EVENT_NAME = "wzyrm:android-update"
        const val DEFAULT_RELEASE_DOWNLOAD_BASE = "https://github.com/user1303836/wzyrm/releases/download"
        const val DEFAULT_MAX_APK_BYTES = 100L * 1024L * 1024L
        const val MAX_CHECKSUMS_BYTES = 256L * 1024L
        const val DEFAULT_PROGRESS_INTERVAL_MS = 200L
        const val DEFAULT_USER_AGENT = "wzyrm-android-updater"

        private const val GITHUB_HOST = "github.com"
        private const val MAX_VERSION_LENGTH = 64
        private const val MAX_REDIRECTS = 5
        private const val STREAM_BUFFER_BYTES = 16 * 1024
        private val REDIRECT_CODES = setOf(301, 302, 303, 307, 308)

        private val SEMVER_REGEX = Regex(
            "^(0|[1-9]\\d*)\\.(0|[1-9]\\d*)\\.(0|[1-9]\\d*)(?:-([0-9A-Za-z-]+(?:\\.[0-9A-Za-z-]+)*))?$"
        )
        private val LEADING_ZERO_NUMERIC_REGEX = Regex("^0\\d+$")
        private val SHA256_LOWER_HEX_REGEX = Regex("^[0-9a-f]{64}$")
        private val SHA256SUM_LINE_REGEX = Regex("^([0-9a-fA-F]{64})[ \\t]+\\*?(.+)$")
        private val HEX_CHARS = "0123456789abcdef".toCharArray()

        fun normalizeVersion(rawVersion: String?): String? {
            val trimmed = rawVersion?.trim()?.removePrefix("v") ?: return null
            if (trimmed.isEmpty() || trimmed.length > MAX_VERSION_LENGTH) return null
            val match = SEMVER_REGEX.matchEntire(trimmed) ?: return null
            val prerelease = match.groupValues[4]
            if (prerelease.isNotEmpty()) {
                val identifiers = prerelease.split('.')
                if (identifiers.any { LEADING_ZERO_NUMERIC_REGEX.matches(it) }) {
                    return null
                }
            }
            return trimmed
        }

        fun validateRequest(
            rawUrl: String?,
            rawVersion: String?,
            rawSha256: String?
        ): UpdateRequest? = validateRequestForBase(
            rawUrl = rawUrl,
            rawVersion = rawVersion,
            rawSha256 = rawSha256,
            releaseDownloadBase = DEFAULT_RELEASE_DOWNLOAD_BASE,
            requireHttps = true
        )

        internal fun validateRequestForBase(
            rawUrl: String?,
            rawVersion: String?,
            rawSha256: String?,
            releaseDownloadBase: String,
            requireHttps: Boolean
        ): UpdateRequest? {
            val version = normalizeVersion(rawVersion) ?: return null
            val sha256 = parseOptionalSha256(rawSha256) ?: return null
            val trimmedUrl = rawUrl?.trim() ?: return null
            if (trimmedUrl.isEmpty() || '?' in trimmedUrl || '#' in trimmedUrl || '\\' in trimmedUrl) {
                return null
            }

            val base = releaseDownloadBase.trimEnd('/')
            val baseParsed = base.toHttpUrlOrNull() ?: return null
            val filename = "wzyrm-android-v$version.apk"
            val expectedUrl = "$base/v$version/$filename"
            val expectedChecksumsUrl = "$base/v$version/SHA256SUMS.txt"

            if (trimmedUrl != expectedUrl) return null

            val parsed = trimmedUrl.toHttpUrlOrNull() ?: return null
            if (parsed.username.isNotEmpty() || parsed.password.isNotEmpty()) return null
            if (parsed.encodedQuery != null || parsed.fragment != null) return null

            if (requireHttps) {
                if (parsed.scheme != "https" || parsed.host != GITHUB_HOST || parsed.port != 443) {
                    return null
                }
                if (parsed.pathSegments != listOf(
                        "user1303836",
                        "wzyrm",
                        "releases",
                        "download",
                        "v$version",
                        filename
                    )
                ) {
                    return null
                }
            } else {
                if (parsed.scheme != "http" && parsed.scheme != "https") return null
                if (parsed.scheme != baseParsed.scheme ||
                    parsed.host != baseParsed.host ||
                    parsed.port != baseParsed.port
                ) {
                    return null
                }
                val expectedEncodedPath = "${baseParsed.encodedPath.trimEnd('/')}/v$version/$filename"
                if (parsed.encodedPath != expectedEncodedPath) return null
            }

            if (expectedChecksumsUrl.toHttpUrlOrNull() == null) return null

            return UpdateRequest(
                url = expectedUrl,
                version = version,
                filename = filename,
                checksumsUrl = expectedChecksumsUrl,
                expectedSha256 = sha256.value
            )
        }

        fun parseSha256Sums(content: String, targetFilename: String): String? {
            val expectedName = targetFilename.trim()
            if (expectedName.isEmpty() || '/' in expectedName || '\\' in expectedName) return null

            var matched: String? = null
            for (rawLine in content.lineSequence()) {
                val line = rawLine.trim()
                if (line.isEmpty() || line.startsWith("#")) continue
                val match = SHA256SUM_LINE_REGEX.matchEntire(line) ?: continue
                val hash = match.groupValues[1].lowercase(Locale.US)
                val filename = match.groupValues[2].trim().removePrefix("./")
                if (filename == expectedName) {
                    if (matched != null && matched != hash) {
                        return null
                    }
                    matched = hash
                }
            }
            return matched
        }

        internal fun resolveValidatedRedirect(
            currentUrl: HttpUrl,
            location: String,
            requireHttps: Boolean
        ): HttpUrl? {
            val trimmed = location.trim()
            if (trimmed.isEmpty()) return null
            val resolved = currentUrl.resolve(trimmed) ?: return null
            if (resolved.username.isNotEmpty() || resolved.password.isNotEmpty()) return null
            if (requireHttps) {
                if (resolved.scheme != "https") return null
            } else {
                if (resolved.scheme != "http" && resolved.scheme != "https") return null
            }
            return resolved
        }

        fun buildUpdateEventScript(event: UpdateEvent): String {
            val escapedJson = event.toJsonString()
                .replace("\u2028", "\\u2028")
                .replace("\u2029", "\\u2029")
            return "window.dispatchEvent(new CustomEvent('$UPDATE_EVENT_NAME',{detail:$escapedJson}));"
        }

        fun sha256Hex(bytes: ByteArray): String {
            val digest = MessageDigest.getInstance("SHA-256").digest(bytes)
            return toLowerHex(digest)
        }

        private data class OptionalSha256(val value: String?)

        private fun parseOptionalSha256(raw: String?): OptionalSha256? {
            val trimmed = raw?.trim()
            if (trimmed.isNullOrEmpty() ||
                trimmed.equals("null", ignoreCase = true) ||
                trimmed.equals("undefined", ignoreCase = true)
            ) {
                return OptionalSha256(null)
            }
            if (!SHA256_LOWER_HEX_REGEX.matches(trimmed)) {
                return null
            }
            return OptionalSha256(trimmed)
        }

        private fun enforceAllowedScheme(url: HttpUrl, requireHttps: Boolean) {
            if (requireHttps && url.scheme != "https") {
                throw UpdateException("Update URL must use HTTPS.")
            }
            if (!requireHttps && url.scheme != "http" && url.scheme != "https") {
                throw UpdateException("Unsupported update URL scheme.")
            }
        }

        private fun computePercent(downloaded: Long, totalBytes: Long?): Int? {
            if (totalBytes == null || totalBytes <= 0L) return null
            return ((downloaded * 100L) / totalBytes).toInt().coerceIn(0, 100)
        }

        private fun constantTimeEqualsAscii(a: String, b: String): Boolean {
            return MessageDigest.isEqual(
                a.toByteArray(Charsets.US_ASCII),
                b.toByteArray(Charsets.US_ASCII)
            )
        }

        private fun toLowerHex(bytes: ByteArray): String {
            val out = CharArray(bytes.size * 2)
            for (i in bytes.indices) {
                val v = bytes[i].toInt() and 0xFF
                out[i * 2] = HEX_CHARS[v ushr 4]
                out[i * 2 + 1] = HEX_CHARS[v and 0x0F]
            }
            return String(out)
        }
    }
}
