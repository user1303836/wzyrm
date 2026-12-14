package io.wzyrm.android

import kotlinx.coroutines.Dispatchers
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
    val kind: String
)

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

class ApiException(val statusCode: Int, message: String) : IOException(message)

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
                        kind = obj.optNonNullString("kind", "stream")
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
        uploadIds: List<String> = emptyList()
    ): CreatedItem = withContext(Dispatchers.IO) {
        val base = HubUrl.normalize(hubUrl)
        val encodedSlug = encodePathSegment(channelSlug)
        val payload = JSONObject()
            .put("body", body)
            .put("source_device", DEVICE_NAME)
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
