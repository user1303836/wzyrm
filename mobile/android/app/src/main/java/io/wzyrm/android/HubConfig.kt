package io.wzyrm.android

import android.content.Context
import android.content.SharedPreferences
import org.json.JSONArray
import org.json.JSONObject

class HubConfig internal constructor(private val prefs: SharedPreferences) {
    constructor(context: Context) : this(
        context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    )

    var quickSaveOnShare: Boolean
        get() = prefs.getBoolean(KEY_QUICK_SAVE, false)
        set(enabled) = prefs.edit().putBoolean(KEY_QUICK_SAVE, enabled).apply()

    fun recentChannels(): List<String> {
        val raw = prefs.getString(KEY_RECENT_CHANNELS, null) ?: return emptyList()
        return try {
            val names = JSONArray(raw)
            (0 until names.length()).map { names.optString(it).trim() }
                .filter { it.isNotEmpty() }.distinct().take(RECENT_LIMIT)
        } catch (_: org.json.JSONException) {
            emptyList()
        }
    }

    fun rememberChannel(slug: String) {
        val name = slug.trim()
        if (name.isEmpty()) return
        val recent = (listOf(name) + recentChannels()).distinct().take(RECENT_LIMIT)
        prefs.edit().putString(KEY_RECENT_CHANNELS, JSONArray(recent).toString()).apply()
    }

    fun shareDestination(channels: List<ChannelSummary>): String {
        return recentChannels().firstOrNull { slug -> channels.any { it.slug == slug && !it.temporary } }
            ?: pickDefaultChannelSlug(channels)
    }

    fun getHubUrl(): String {
        return HubUrl.normalize(prefs.getString(KEY_HUB_URL, "").orEmpty())
    }

    fun getAuthToken(): String? {
        val raw = prefs.getString(KEY_AUTH_TOKEN, null)?.trim()
        return if (raw.isNullOrEmpty()) null else raw
    }

    fun getLibraryId(): String? {
        val raw = prefs.getString(KEY_LIBRARY_ID, null)?.trim()
        return if (raw.isNullOrEmpty()) null else raw
    }

    fun isConfigured(): Boolean = HubUrl.isValid(getHubUrl())

    @Synchronized
    internal fun connection() = HubConnection(getHubUrl(), getAuthToken())

    internal fun needsWebUpdate() = prefs.getBoolean(KEY_WEB_UPDATE, false)

    @Synchronized
    internal fun webUpdated(expected: HubConnection) {
        if (connection() == expected && needsWebUpdate()) prefs.edit().remove(KEY_WEB_UPDATE).apply()
    }

    fun tokenForHub(hubUrl: String, input: String?): String? {
        val token = input?.trim()?.takeIf { it.isNotEmpty() } ?: return null
        if (token == getAuthToken() && !HubUrl.isSameOrigin(getHubUrl(), HubUrl.normalize(hubUrl))) return null
        return token
    }

    @Synchronized
    internal fun saveWebSession(expected: HubConnection, token: String, libraryId: String?): Boolean {
        val current = connection()
        // A failed commit can still publish its value to in-process readers. Allow that same write to retry.
        if (current != expected && !(needsWebUpdate() && current == expected.copy(token = token))) return false
        return save(expected.url, token, libraryId)
    }

    @Synchronized
    fun save(hubUrl: String, authToken: String?, libraryId: String? = null): Boolean {
        val previousUrl = getHubUrl()
        val previousLibraryId = getLibraryId()
        val normalized = HubUrl.normalize(hubUrl)
        val cleanedToken = tokenForHub(normalized, authToken).orEmpty()
        val cleanedLibraryId = libraryId?.trim().orEmpty()
        return prefs.edit()
            .putString(KEY_HUB_URL, normalized)
            .putBoolean(KEY_WEB_UPDATE, true)
            .apply {
                val sameLibrary = cleanedLibraryId.isNotEmpty() && cleanedLibraryId == previousLibraryId
                if (!sameLibrary && (normalized != previousUrl ||
                        (previousLibraryId != null && cleanedLibraryId.isNotEmpty()))) {
                    remove(KEY_CACHED_CHANNELS)
                    remove(KEY_RECENT_CHANNELS)
                }
                if (cleanedToken.isEmpty()) remove(KEY_AUTH_TOKEN) else putString(KEY_AUTH_TOKEN, cleanedToken)
                when {
                    cleanedLibraryId.isNotEmpty() -> putString(KEY_LIBRARY_ID, cleanedLibraryId)
                    normalized != previousUrl -> remove(KEY_LIBRARY_ID)
                }
            }
            .commit()
    }

    fun setLibraryId(libraryId: String?) {
        val cleaned = libraryId?.trim().orEmpty()
        val previous = getLibraryId()
        prefs.edit().apply {
            if (previous != null && previous != cleaned) {
                remove(KEY_CACHED_CHANNELS)
                remove(KEY_RECENT_CHANNELS)
            }
            if (cleaned.isEmpty()) remove(KEY_LIBRARY_ID) else putString(KEY_LIBRARY_ID, cleaned)
        }.apply()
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
                        kind = obj.optString("kind", "stream"),
                        defaultTtlSec = obj.optLong("default_ttl_sec", 0)
                    )
                )
            }
            if (list.isEmpty()) defaultChannels() else list
        } catch (_: Exception) {
            defaultChannels()
        }
    }

    fun saveCachedChannels(channels: List<ChannelSummary>) {
        val previous = getCachedChannels().associateBy { it.slug }
        val current = channels.associateBy { it.id }
        val recent = recentChannels().mapNotNull { slug ->
            val old = previous[slug]
            if (old == null || old.id == old.slug) channels.firstOrNull { it.slug == slug }?.slug
            else current[old.id]?.slug
        }.distinct()
        val arr = JSONArray()
        channels.forEach { ch ->
            arr.put(
                JSONObject()
                    .put("id", ch.id)
                    .put("slug", ch.slug)
                    .put("name", ch.name)
                    .put("kind", ch.kind)
                    .put("default_ttl_sec", ch.defaultTtlSec)
            )
        }
        prefs.edit().putString(KEY_CACHED_CHANNELS, arr.toString())
            .putString(KEY_RECENT_CHANNELS, JSONArray(recent).toString()).apply()
    }

    companion object {
        const val DEFAULT_CHANNEL_SLUG = "general"
        private const val SCRATCHPAD_SLUG = "_"
        private const val PREFS_NAME = "wzyrm_hub_config"
        private const val KEY_HUB_URL = "hub_url"
        private const val KEY_AUTH_TOKEN = "auth_token"
        private const val KEY_WEB_UPDATE = "web_update"
        private const val KEY_LIBRARY_ID = "library_id"
        private const val RECENT_LIMIT = 4
        private const val KEY_RECENT_CHANNELS = "recent_share_channels"
        private const val KEY_QUICK_SAVE = "quick_save_on_share"
        private const val KEY_CACHED_CHANNELS = "cached_channels"

        fun defaultChannels(): List<ChannelSummary> = listOf(
            ChannelSummary(id = DEFAULT_CHANNEL_SLUG, slug = DEFAULT_CHANNEL_SLUG, name = DEFAULT_CHANNEL_SLUG, kind = "stream"),
            ChannelSummary(id = SCRATCHPAD_SLUG, slug = SCRATCHPAD_SLUG, name = SCRATCHPAD_SLUG, kind = "scratchpad")
        )

        fun pickDefaultChannelSlug(channels: List<ChannelSummary>): String {
            channels.firstOrNull { it.slug == DEFAULT_CHANNEL_SLUG && !it.temporary }?.let { return it.slug }
            channels.firstOrNull { !it.temporary }?.let { return it.slug }
            return channels.firstOrNull()?.slug ?: DEFAULT_CHANNEL_SLUG
        }

        fun orderChannelsForShare(
            channels: List<ChannelSummary>,
            recent: List<String> = emptyList()
        ): List<ChannelSummary> {
            val bySlug = channels.associateBy { it.slug }
            val first = recent.distinct().mapNotNull(bySlug::get).take(RECENT_LIMIT)
            val remaining = bySlug.values.filter { it !in first }
            return first + remaining.sortedBy {
                when {
                    it.slug == DEFAULT_CHANNEL_SLUG -> 0
                    it.temporary -> 2
                    else -> 1
                }
            }
        }
    }
}
