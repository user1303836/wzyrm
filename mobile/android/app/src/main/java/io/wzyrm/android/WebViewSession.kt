package io.wzyrm.android

import android.webkit.CookieManager
import android.webkit.WebView
import androidx.webkit.ScriptHandler
import androidx.webkit.WebMessageCompat
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.IOException
import java.util.concurrent.TimeUnit

internal class WebViewSession(
    private val app: WzyrmApp,
    private val view: WebView,
    private val onSaved: (HubConnection) -> Unit
) {
    private val config = app.hubConfig
    private val cookies = CookieManager.getInstance()
    private val verifier = WzyrmApiClient(app.httpClient.newBuilder()
        .callTimeout(5, TimeUnit.SECONDS).followRedirects(false).build())
    private var script: ScriptHandler? = null
    private var listening = false
    private var active: HubConnection? = null

    suspend fun prepare(hub: HubConnection, previous: HubConnection?): HubConnection? = withContext(Dispatchers.IO) {
        val existing = cookies.getCookie(hub.url)
        if (!hub.needsNavigation(previous, existing)) return@withContext null
        val connection = hub.recoverSession(config, verifier, existing)
        if (config.connection() != connection) return@withContext null
        if (connection.deviceToken != null || config.needsWebUpdate()) {
            cookies.setCookie(connection.url, connection.cookie())
            cookies.flush()
            if (HubConnection.sessionCookie(cookies.getCookie(connection.url)) != connection.deviceToken) {
                throw IOException("Couldn’t save the connection in Android WebView")
            }
            config.webUpdated(connection)
        }
        connection
    }

    fun attach(connection: HubConnection) {
        if (active == connection) return
        detach()
        val origin = connection.origin ?: return
        active = connection
        installScript(connection)
        if (WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) {
            WebViewCompat.addWebMessageListener(view, BRIDGE, setOf(origin)) { web, message, source, mainFrame, reply ->
                val expected = active ?: return@addWebMessageListener
                if (!expected.acceptsSession(source.toString(), web.url.orEmpty(), mainFrame)) return@addWebMessageListener
                if (message.type != WebMessageCompat.TYPE_STRING) return@addWebMessageListener
                val libraryId = message.data?.trim()?.takeIf { it.length <= 128 } ?: return@addWebMessageListener
                // Only the hub's HttpOnly cookie supplies a credential. The page cannot set or read one here.
                app.appScope.launch {
                    val saved = runCatching {
                        cookies.flush()
                        val token = HubConnection.sessionCookie(cookies.getCookie(expected.url))
                        if (token == null || !config.saveWebSession(expected, token, libraryId)) null
                        else expected.copy(token = token).also(config::webUpdated)
                    }.getOrNull()
                    withContext(Dispatchers.Main) {
                        if (active !== expected) return@withContext
                        val ok = saved != null && acceptSaved(saved)
                        reply.postMessage(if (ok) "saved" else "failed")
                    }
                }
            }
            listening = true
        }
    }

    private fun acceptSaved(saved: HubConnection): Boolean {
        if (config.connection() != saved) return false
        active = saved
        installScript(saved)
        onSaved(saved)
        return true
    }

    private fun installScript(connection: HubConnection) {
        if (WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) {
            script?.remove()
            script = WebViewCompat.addDocumentStartJavaScript(
                view, connection.storageScript(reload = false), setOf(requireNotNull(connection.origin))
            )
        }
    }

    fun pageFinished() {
        val connection = active ?: return
        if (script == null) view.evaluateJavascript(connection.storageScript(reload = true), null)
        if (!listening) flush()
    }

    fun flush() {
        val expected = active
        app.appScope.launch {
            cookies.flush()
            // Older hub pages and WebView providers cannot send a claim notification.
            if (expected == null || expected != config.connection()) return@launch
            val recovered = runCatching {
                expected.recoverSession(config, verifier, cookies.getCookie(expected.url))
            }.getOrNull() ?: return@launch
            if (recovered != expected) {
                config.webUpdated(recovered)
                withContext(Dispatchers.Main) {
                    if (active === expected) acceptSaved(recovered)
                }
            }
        }
    }

    fun detach() {
        active = null
        if (WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) script?.remove()
        script = null
        if (listening && WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) {
            WebViewCompat.removeWebMessageListener(view, BRIDGE)
        }
        listening = false
    }

    private companion object {
        const val BRIDGE = "WzyrmSession"
    }
}
