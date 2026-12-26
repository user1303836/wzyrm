package io.wzyrm.android

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.net.URLEncoder
import java.util.concurrent.TimeUnit

data class ChannelSummary(
    val id: String,
    val slug: String,
    val name: String,
    val kind: String,
    val defaultTtlSec: Long = 0
) {
    val temporary: Boolean get() = kind == "scratchpad" || slug == "_" || defaultTtlSec > 0
}

data class HubStatusSummary(
    val version: String,
    val channelCount: Int,
    val itemCount: Int,
    val tailscaleConnected: Boolean,
    val libraryId: String? = null
)

data class CreatedItem(
    val id: String,
    val channelId: String,
    val channelSlug: String
)

data class PairingRequestResult(
    val id: String,
    val verifyCode: String,
    val status: String,
    val libraryId: String?,
    val hubName: String?,
    val expiresAt: String?
)

data class NearbyPairingRequestResult(
    val id: String,
    val pairToken: String,
    val verifyCode: String,
    val status: String,
    val libraryId: String?,
    val hubName: String?,
    val expiresAt: String?
)

data class PairingPollResult(
    val id: String,
    val status: String,
    val verifyCode: String,
    val deviceName: String?,
    val deviceKind: String?,
    val expiresAt: String?
)

data class PairingClaimResult(
    val sessionToken: String,
    val libraryId: String?,
    val deviceId: String?,
    val deviceName: String?
)

class ApiException(val statusCode: Int, message: String) : IOException(message)

class PairingRejectedException(val reason: String, message: String) : IOException(message)

class WzyrmApiClient(
    private val httpClient: OkHttpClient = defaultHttpClient()
) {
    suspend fun testConnection(hubUrl: String, token: String?): HubStatusSummary = withContext(Dispatchers.IO) {
        val base = HubUrl.normalize(hubUrl)
        val req = requestBuilder("$base/api/v1/status", token)
            .get()
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            val root = JSONObject(raw)
            val hub = root.optJSONObject("hub")
            val ts = root.optJSONObject("tailscale")
            val libraryId = hub.optNonNullString("library_id", "")
                .ifBlank { root.optNonNullString("library_id", "") }
                .trim()
                .ifEmpty { null }
            HubStatusSummary(
                version = hub.optNonNullString("version", "0.1.0"),
                channelCount = hub?.optInt("channel_count", 0) ?: 0,
                itemCount = hub?.optInt("item_count", 0) ?: 0,
                tailscaleConnected = ts?.optBoolean("connected", false) ?: false,
                libraryId = libraryId
            )
        }
    }

    suspend fun fetchHealthLibraryId(hubUrl: String, token: String?): String? = withContext(Dispatchers.IO) {
        val base = HubUrl.normalize(hubUrl)
        val req = requestBuilder("$base/api/v1/health", token)
            .get()
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            val root = JSONObject(raw)
            root.optNonNullString("library_id", "").trim().ifEmpty { null }
        }
    }

    suspend fun requestPairing(
        hubUrl: String,
        pairToken: String,
        deviceName: String,
        deviceKind: String = "android",
        devicePlatform: String = "Android",
        pairingId: String? = null
    ): PairingRequestResult = withContext(Dispatchers.IO) {
        val base = HubUrl.normalize(hubUrl)
        val payload = JSONObject()
            .put("id", pairingId)
            .put("pair_token", pairToken)
            .put("device_name", deviceName.trim().ifEmpty { "Android" })
            .put("device_kind", deviceKind)
            .put("device_platform", devicePlatform.trim().ifEmpty { "Android" })

        val req = requestBuilder("$base/api/v1/pairing/request", null)
            .post(payload.toString().toRequestBody(JSON_MEDIA_TYPE))
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            val obj = JSONObject(raw)
            val id = obj.optNonNullString("id", "").trim()
            if (id.isEmpty()) throw IOException("Pairing response missing id")
            if (pairingId != null && id != pairingId) throw IOException("Pairing link does not match this code")
            PairingRequestResult(
                id = id,
                verifyCode = obj.optNonNullString("verify_code", "").trim(),
                status = obj.optNonNullString("status", "requested").trim(),
                libraryId = obj.optNonNullString("library_id", "").trim().ifEmpty { null },
                hubName = obj.optNonNullString("hub_name", "").trim().ifEmpty { null },
                expiresAt = obj.optNonNullString("expires_at", "").trim().ifEmpty { null }
            )
        }
    }

    suspend fun pollPairing(
        hubUrl: String,
        pairingId: String,
        pairToken: String
    ): PairingPollResult = withContext(Dispatchers.IO) {
        val base = HubUrl.normalize(hubUrl)
        val encodedId = URLEncoder.encode(pairingId, "UTF-8")
        val encodedToken = URLEncoder.encode(pairToken, "UTF-8")
        val req = requestBuilder("$base/api/v1/pairing/poll?id=$encodedId&pair_token=$encodedToken", null)
            .get()
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            val obj = JSONObject(raw)
            PairingPollResult(
                id = obj.optNonNullString("id", pairingId),
                status = obj.optNonNullString("status", "").trim(),
                verifyCode = obj.optNonNullString("verify_code", "").trim(),
                deviceName = obj.optNonNullString("device_name", "").trim().ifEmpty { null },
                deviceKind = obj.optNonNullString("device_kind", "").trim().ifEmpty { null },
                expiresAt = obj.optNonNullString("expires_at", "").trim().ifEmpty { null }
            )
        }
    }

    suspend fun claimPairing(
        hubUrl: String,
        pairingId: String,
        pairToken: String
    ): PairingClaimResult = withContext(Dispatchers.IO) {
        val base = HubUrl.normalize(hubUrl)
        val payload = JSONObject()
            .put("id", pairingId)
            .put("pair_token", pairToken)

        val req = requestBuilder("$base/api/v1/pairing/claim", null)
            .post(payload.toString().toRequestBody(JSON_MEDIA_TYPE))
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            val obj = JSONObject(raw)
            val sessionToken = obj.optNonNullString("session_token", "").trim()
            if (sessionToken.isEmpty()) throw IOException("Pairing claim missing session_token")
            val device = obj.optJSONObject("device")
            PairingClaimResult(
                sessionToken = sessionToken,
                libraryId = obj.optNonNullString("library_id", "").trim().ifEmpty { null },
                deviceId = device.optNonNullString("id", "").trim().ifEmpty { null },
                deviceName = device.optNonNullString("name", "").trim().ifEmpty { null }
            )
        }
    }

    suspend fun requestNearbyPairing(
        hubUrl: String,
        deviceName: String,
        deviceKind: String = "android",
        devicePlatform: String = "Android"
    ): NearbyPairingRequestResult = withContext(Dispatchers.IO) {
        val base = HubUrl.normalize(hubUrl)
        val payload = JSONObject()
            .put("device_name", deviceName.trim().ifEmpty { "Android" })
            .put("device_kind", deviceKind)
            .put("device_platform", devicePlatform.trim().ifEmpty { "Android" })

        val req = requestBuilder("$base/api/v1/pairing/nearby-request", null)
            .post(payload.toString().toRequestBody(JSON_MEDIA_TYPE))
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            val obj = JSONObject(raw)
            val id = obj.optNonNullString("id", "").trim()
            val pairToken = obj.optNonNullString("pair_token", "").trim()
            if (id.isEmpty() || pairToken.isEmpty()) {
                throw IOException("Nearby pairing response missing id or pair_token")
            }
            NearbyPairingRequestResult(
                id = id,
                pairToken = pairToken,
                verifyCode = obj.optNonNullString("verify_code", "").trim(),
                status = obj.optNonNullString("status", "requested").trim(),
                libraryId = obj.optNonNullString("library_id", "").trim().ifEmpty { null },
                hubName = obj.optNonNullString("hub_name", "").trim().ifEmpty { null },
                expiresAt = obj.optNonNullString("expires_at", "").trim().ifEmpty { null }
            )
        }
    }

    suspend fun pairDevice(
        link: PairingLink,
        deviceName: String,
        deviceKind: String = "android",
        devicePlatform: String = "Android",
        pollIntervalMs: Long = DEFAULT_PAIR_POLL_INTERVAL_MS,
        onCodeReady: (PairingRequestResult) -> Unit = {}
    ): PairingClaimResult {
        val requested = requestPairing(
            hubUrl = link.hubUrl,
            pairToken = link.pairToken,
            pairingId = link.id,
            deviceName = deviceName,
            deviceKind = deviceKind,
            devicePlatform = devicePlatform
        )
        onCodeReady(requested)
        return pollAndClaimPairing(link.hubUrl, requested.id, link.pairToken, pollIntervalMs)
    }

    suspend fun pairNearbyDevice(
        hubUrl: String,
        deviceName: String,
        deviceKind: String = "android",
        devicePlatform: String = "Android",
        pollIntervalMs: Long = DEFAULT_PAIR_POLL_INTERVAL_MS,
        onCodeReady: (NearbyPairingRequestResult) -> Unit = {}
    ): PairingClaimResult {
        val requested = requestNearbyPairing(
            hubUrl = hubUrl,
            deviceName = deviceName,
            deviceKind = deviceKind,
            devicePlatform = devicePlatform
        )
        onCodeReady(requested)
        return pollAndClaimPairing(hubUrl, requested.id, requested.pairToken, pollIntervalMs)
    }

    private suspend fun pollAndClaimPairing(
        hubUrl: String,
        pairingId: String,
        pairToken: String,
        pollIntervalMs: Long
    ): PairingClaimResult {
        var transientFailures = 0
        while (true) {
            currentCoroutineContext().ensureActive()
            val poll = try {
                val res = pollPairing(hubUrl, pairingId, pairToken)
                transientFailures = 0
                res
            } catch (e: ApiException) {
                if (e.statusCode == 410) {
                    throw PairingRejectedException("expired", "Pairing code expired. Generate a new code on your hub.")
                }
                if (e.statusCode in 400..499 && e.statusCode != 408 && e.statusCode != 429) {
                    throw e
                }
                transientFailures++
                if (transientFailures > MAX_PAIR_POLL_RETRIES) throw e
                delay(pollIntervalMs)
                continue
            } catch (e: IOException) {
                transientFailures++
                if (transientFailures > MAX_PAIR_POLL_RETRIES) throw e
                delay(pollIntervalMs)
                continue
            }

            when (poll.status) {
                "approved" -> return claimPairing(hubUrl, pairingId, pairToken)
                "denied" -> throw PairingRejectedException("denied", "Pairing request was denied on your hub.")
                "expired" -> throw PairingRejectedException("expired", "Pairing code expired. Generate a new code on your hub.")
                "claimed" -> throw PairingRejectedException("claimed", "Pairing link was already used.")
                else -> delay(pollIntervalMs)
            }
        }
    }

    suspend fun listChannels(hubUrl: String, token: String?): List<ChannelSummary> = withContext(Dispatchers.IO) {
        val base = HubUrl.normalize(hubUrl)
        val req = requestBuilder("$base/api/v1/channels", token)
            .get()
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            val arr = JSONArray(raw)
            val channels = ArrayList<ChannelSummary>(arr.length())
            for (i in 0 until arr.length()) {
                val obj = arr.optJSONObject(i) ?: continue
                val slug = obj.optNonNullString("slug", "").trim()
                if (slug.isEmpty()) continue
                channels.add(
                    ChannelSummary(
                        id = obj.optNonNullString("id", slug),
                        slug = slug,
                        name = obj.optNonNullString("name", slug),
                        kind = obj.optNonNullString("kind", "stream"),
                        defaultTtlSec = obj.optLong("default_ttl_sec", 0)
                    )
                )
            }
            channels
        }
    }

    suspend fun createItem(
        hubUrl: String,
        token: String?,
        channelSlug: String,
        body: String,
        tags: List<String> = emptyList(),
        uploadIds: List<String> = emptyList(),
        sendToClipboard: Boolean = false,
        captureId: String? = null
    ): CreatedItem = withContext(Dispatchers.IO) {
        val base = HubUrl.normalize(hubUrl)
        val encodedSlug = encodePathSegment(channelSlug)
        val payload = JSONObject()
            .put("body", body)
            .put("source_device", DEVICE_NAME)
        if (captureId != null) payload.put("capture_id", captureId)
        if (sendToClipboard) {
            payload.put("metadata", JSONObject().put("send_to_clipboard", true))
        }
        if (tags.isNotEmpty()) {
            payload.put("tags", JSONArray(tags))
        }
        if (uploadIds.isNotEmpty()) {
            payload.put("upload_ids", JSONArray(uploadIds))
        }

        val req = requestBuilder("$base/api/v1/channels/$encodedSlug/items", token)
            .post(payload.toString().toRequestBody(JSON_MEDIA_TYPE))
            .build()

        httpClient.newCall(req).execute().use { resp ->
            val raw = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw ApiException(resp.code, parseErrorMessage(resp.code, raw))
            }
            val obj = JSONObject(raw)
            CreatedItem(
                id = obj.optNonNullString("id", ""),
                channelId = obj.optNonNullString("channel_id", ""),
                channelSlug = obj.optNonNullString("channel_slug", channelSlug)
            )
        }
    }

    companion object {
        const val DEVICE_NAME = "android"
        const val DEFAULT_PAIR_POLL_INTERVAL_MS = 1_500L
        private const val MAX_PAIR_POLL_RETRIES = 5
        internal val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()

        fun defaultHttpClient(): OkHttpClient = OkHttpClient.Builder()
            .connectTimeout(15, TimeUnit.SECONDS)
            .readTimeout(60, TimeUnit.SECONDS)
            .writeTimeout(120, TimeUnit.SECONDS)
            .retryOnConnectionFailure(true)
            .build()

        internal fun requestBuilder(url: String, token: String?): Request.Builder {
            val builder = Request.Builder()
                .url(url)
                .header("X-Device-Name", DEVICE_NAME)
            val cleaned = token?.trim()
            if (!cleaned.isNullOrEmpty()) {
                builder.header("Authorization", "Bearer $cleaned")
            }
            return builder
        }

        internal fun encodePathSegment(segment: String): String {
            return URLEncoder.encode(segment, "UTF-8").replace("+", "%20")
        }

        internal fun parseErrorMessage(statusCode: Int, rawBody: String): String {
            if (rawBody.isNotBlank()) {
                try {
                    val obj = JSONObject(rawBody)
                    val err = obj.optNonNullString("error", "")
                    if (err.isNotBlank()) return err
                } catch (_: Exception) {
                }
            }
            return "HTTP $statusCode"
        }

        internal fun JSONObject?.optNonNullString(key: String, fallback: String): String {
            if (this == null || !has(key) || isNull(key)) return fallback
            return optString(key, fallback)
        }
    }
}
