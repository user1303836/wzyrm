package io.wzyrm.android

import android.content.Context
import org.json.JSONArray
import org.json.JSONObject

class HubConfig(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    fun getHubUrl(): String {
        return HubUrl.normalize(prefs.getString(KEY_HUB_URL, "").orEmpty())
    }

    fun getAuthToken(): String? {
        val raw = prefs.getString(KEY_AUTH_TOKEN, null)?.trim()
        return if (raw.isNullOrEmpty()) null else raw
    }

    fun isConfigured(): Boolean = HubUrl.isValid(getHubUrl())

    fun save(hubUrl: String, authToken: String?) {
        val normalized = HubUrl.normalize(hubUrl)
        val cleanedToken = authToken?.trim().orEmpty()
        prefs.edit()
            .putString(KEY_HUB_URL, normalized)
            .apply {
                if (cleanedToken.isEmpty()) remove(KEY_AUTH_TOKEN) else putString(KEY_AUTH_TOKEN, cleanedToken)
            }
            .apply()
    }

    fun getCachedChannels(): List<ChannelSummary> {
        val raw = prefs.getString(KEY_CACHED_CHANNELS, null) ?: return defaultChannels()
        return try {
            val arr = JSONArray(raw)
            val list = ArrayList<ChannelSummary>(arr.length())
            for (i in 0 until arr.length()) {
                val obj = arr.optJSONObject(i) ?: continue
                val slug = obj.optString("slug", "").trim()
                if (slug.isEmpty()) continue
                list.add(
                    ChannelSummary(
                        id = obj.optString("id", slug),
                        slug = slug,
                        name = obj.optString("name", slug),
                        kind = obj.optString("kind", "stream")
                    )
                )
            }
            if (list.isEmpty()) defaultChannels() else list
        } catch (_: Exception) {
            defaultChannels()
        }
    }

    fun saveCachedChannels(channels: List<ChannelSummary>) {
        val arr = JSONArray()
        channels.forEach { ch ->
            arr.put(
                JSONObject()
                    .put("id", ch.id)
                    .put("slug", ch.slug)
                    .put("name", ch.name)
                    .put("kind", ch.kind)
            )
        }
        prefs.edit().putString(KEY_CACHED_CHANNELS, arr.toString()).apply()
    }

    companion object {
        private const val PREFS_NAME = "wzyrm_hub_config"
        private const val KEY_HUB_URL = "hub_url"
        private const val KEY_AUTH_TOKEN = "auth_token"
        private const val KEY_CACHED_CHANNELS = "cached_channels"

        fun defaultChannels(): List<ChannelSummary> = listOf(
            ChannelSummary(id = "_", slug = "_", name = "_", kind = "scratchpad")
        )
    }
}
