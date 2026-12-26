package io.wzyrm.android

import org.json.JSONObject
import java.io.IOException

internal data class HubConnection(val url: String, val token: String?) {
    val origin = HubUrl.origin(url)
    val deviceToken = token?.takeIf(DEVICE_TOKEN::matches)

    fun needsNavigation(loaded: HubConnection?, cookies: String?): Boolean =
        this != loaded || (deviceToken != null && sessionCookie(cookies) == null)

    fun acceptsSession(source: String, page: String, mainFrame: Boolean): Boolean =
        mainFrame && HubUrl.isSameOrigin(url, source) && HubUrl.isSameOrigin(url, page)

    fun cookie(): String {
        val age = if (deviceToken != null) 31536000 else 0
        val secure = if (url.startsWith("https://", ignoreCase = true)) "; Secure" else ""
        return "wzyrm_session=${deviceToken.orEmpty()}; Path=/; Max-Age=$age; HttpOnly; SameSite=Lax$secure"
    }

    // Older builds could finish a claim in the WebView without updating the Share Sheet.
    suspend fun recoverSession(config: HubConfig, api: WzyrmApiClient, cookies: String?): HubConnection {
        val existing = sessionCookie(cookies) ?: return this
        if (existing == token || config.needsWebUpdate() || (token != null && deviceToken == null)) return this
        val status = try {
            api.testConnection(url, existing)
        } catch (e: ApiException) {
            if (e.statusCode == 401 && e.message == "invalid_device_session") return this
            throw e
        }
        if (!config.saveWebSession(this, existing, status.libraryId)) throw IOException("Couldn’t save the connection")
        return copy(token = existing)
    }

    fun storageScript(reload: Boolean): String {
        val apiToken = token?.takeUnless { it.startsWith("wzyrm_dev_") }
        val desired = apiToken?.let(JSONObject::quote) ?: "null"
        return """
            (function() {
              if (window !== window.top || location.origin !== ${JSONObject.quote(origin)}) return;
              try {
                var desired = $desired;
                var changed = localStorage.getItem('wzyrm_token') !== desired || !!localStorage.getItem('wzyrm_hub_url');
                localStorage.removeItem('wzyrm_hub_url');
                if (desired) localStorage.setItem('wzyrm_token', desired);
                else localStorage.removeItem('wzyrm_token');
                sessionStorage.removeItem('wzyrm_android_tok_fp');
                if ($reload && changed) location.reload();
              } catch (e) {}
            })();
        """.trimIndent()
    }

    companion object {
        private val DEVICE_TOKEN = Regex("wzyrm_dev_[a-f0-9]{64}")

        fun sessionCookie(cookies: String?): String? = cookies.orEmpty().split(';')
            .map { it.trim() }
            .filter { it.startsWith("wzyrm_session=") }
            .singleOrNull()?.substringAfter('=')?.takeIf(DEVICE_TOKEN::matches)
    }
}
