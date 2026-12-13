package io.wzyrm.android

import android.Manifest
import android.annotation.SuppressLint
import android.app.DownloadManager
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.view.View
import android.webkit.CookieManager
import android.webkit.JavascriptInterface
import android.webkit.URLUtil
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.ProgressBar
import android.widget.TextView
import android.widget.Toast
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.swiperefreshlayout.widget.SwipeRefreshLayout
import org.json.JSONObject
import java.security.MessageDigest
import java.util.Locale

class MainActivity : AppCompatActivity() {
    private lateinit var mainRoot: View
    private lateinit var swipeRefresh: SwipeRefreshLayout
    private lateinit var webView: WebView
    private lateinit var loadingBar: ProgressBar
    private lateinit var offlineContainer: View
    private lateinit var offlineUrlText: TextView
    private lateinit var offlineErrorDetail: TextView

    private var loadedHubUrl: String = ""
    private var clearWebTokenOnNextLoad: Boolean = false
    private var filePathCallback: ValueCallback<Array<Uri>>? = null

    @Volatile
    private var isPageAtTop: Boolean = true

    private val setupLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        if (result.data?.getBooleanExtra(SetupActivity.EXTRA_TOKEN_CLEARED, false) == true) {
            clearWebTokenOnNextLoad = true
        }
        val config = (application as WzyrmApp).hubConfig
        if (config.isConfigured()) {
            loadHub(force = true)
        } else if (loadedHubUrl.isEmpty()) {
            finish()
        }
    }

    private val fileChooserLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        val callback = filePathCallback
        filePathCallback = null
        if (callback == null) return@registerForActivityResult

        val uris = if (result.resultCode == RESULT_OK && result.data != null) {
            extractChosenUris(result.data!!)
        } else {
            null
        }
        callback.onReceiveValue(uris)
    }

    private val notificationPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)

        mainRoot = findViewById(R.id.mainRoot)
        swipeRefresh = findViewById(R.id.swipeRefresh)
        webView = findViewById(R.id.webView)
        loadingBar = findViewById(R.id.loadingBar)
        offlineContainer = findViewById(R.id.offlineContainer)
        offlineUrlText = findViewById(R.id.offlineUrlText)
        offlineErrorDetail = findViewById(R.id.offlineErrorDetail)

        applySystemBarAppearance(isSystemDarkMode())

        ViewCompat.setOnApplyWindowInsetsListener(mainRoot) { v, insets ->
            val bars = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or
                    WindowInsetsCompat.Type.displayCutout() or
                    WindowInsetsCompat.Type.ime()
            )
            v.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            insets
        }

        findViewById<View>(R.id.retryButton).setOnClickListener {
            loadHub(force = true)
        }
        findViewById<View>(R.id.changeHubButton).setOnClickListener {
            openSetup()
        }

        configurePullToRefresh()
        configureWebView()
        configureBackNavigation()
        requestNotificationPermissionIfNeeded()

        val config = (application as WzyrmApp).hubConfig
        if (!config.isConfigured()) {
            openSetup()
        } else {
            loadHub(force = true)
        }
    }

    override fun onResume() {
        super.onResume()
        val currentConfigured = (application as WzyrmApp).hubConfig.getHubUrl()
        if (currentConfigured.isNotEmpty() && currentConfigured != loadedHubUrl) {
            loadHub(force = true)
        }
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        applySystemBarAppearance(isSystemDarkMode())
    }

    override fun onDestroy() {
        filePathCallback?.onReceiveValue(null)
        filePathCallback = null
        webView.removeJavascriptInterface(JS_BRIDGE_NAME)
        webView.destroy()
        super.onDestroy()
    }

    private fun configurePullToRefresh() {
        swipeRefresh.setColorSchemeColors(ContextCompat.getColor(this, R.color.accent))
        swipeRefresh.setProgressBackgroundColorSchemeColor(ContextCompat.getColor(this, R.color.bg_elevated))
        swipeRefresh.setOnChildScrollUpCallback { _, _ ->
            offlineContainer.visibility == View.VISIBLE || !isPageAtTop || webView.scrollY > 0
        }
        swipeRefresh.setOnRefreshListener {
            if (loadedHubUrl.isNotEmpty()) {
                webView.reload()
            } else {
                swipeRefresh.isRefreshing = false
            }
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun configureWebView() {
        CookieManager.getInstance().setAcceptCookie(true)
        CookieManager.getInstance().setAcceptThirdPartyCookies(webView, false)

        webView.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            databaseEnabled = true
            mediaPlaybackRequiresUserGesture = false
            allowContentAccess = true
            allowFileAccess = false
            useWideViewPort = true
            loadWithOverviewMode = true
            setSupportMultipleWindows(false)
            mixedContentMode = WebSettings.MIXED_CONTENT_COMPATIBILITY_MODE
            userAgentString = "$userAgentString wzyrm-android/${BuildConfig.VERSION_NAME}"
        }

        webView.addJavascriptInterface(WebAppBridge(), JS_BRIDGE_NAME)

        webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                val uri = request?.url ?: return false
                val target = uri.toString()
                val scheme = uri.scheme?.lowercase().orEmpty()
                if (scheme == "http" || scheme == "https") {
                    val hub = (application as WzyrmApp).hubConfig.getHubUrl()
                    if (hub.isNotEmpty() && HubUrl.isSameOrigin(hub, target)) {
                        return false
                    }
                    openExternalUri(uri)
                    return true
                }
                if (scheme == "mailto" || scheme == "tel") {
                    openExternalUri(uri)
                    return true
                }
                return true
            }

            override fun onPageStarted(view: WebView?, url: String?, favicon: Bitmap?) {
                offlineContainer.visibility = View.GONE
                loadingBar.visibility = View.VISIBLE
                loadingBar.progress = 15
            }

            override fun onPageFinished(view: WebView?, url: String?) {
                swipeRefresh.isRefreshing = false
                loadingBar.visibility = View.GONE
                val hub = (application as WzyrmApp).hubConfig.getHubUrl()
                if (view != null && url != null && hub.isNotEmpty() && HubUrl.isSameOrigin(hub, url)) {
                    syncTokenAndHooks(view)
                }
            }

            override fun onReceivedError(
                view: WebView?,
                request: WebResourceRequest?,
                error: WebResourceError?
            ) {
                if (request?.isForMainFrame != true) return
                swipeRefresh.isRefreshing = false
                loadingBar.visibility = View.GONE
                showOfflineState(error?.description?.toString())
            }
        }

        webView.webChromeClient = object : WebChromeClient() {
            override fun onProgressChanged(view: WebView?, newProgress: Int) {
                if (newProgress >= 100) {
                    loadingBar.visibility = View.GONE
                } else {
                    loadingBar.visibility = View.VISIBLE
                    loadingBar.progress = newProgress
                }
            }

            override fun onShowFileChooser(
                webView: WebView?,
                filePathCallback: ValueCallback<Array<Uri>>?,
                fileChooserParams: FileChooserParams?
            ): Boolean {
                if (filePathCallback == null || fileChooserParams == null) return false
                this@MainActivity.filePathCallback?.onReceiveValue(null)
                this@MainActivity.filePathCallback = filePathCallback

                val allowMultiple = fileChooserParams.mode == FileChooserParams.MODE_OPEN_MULTIPLE
                val acceptTypes = fileChooserParams.acceptTypes
                    ?.mapNotNull { it?.trim()?.takeIf(String::isNotEmpty) }
                    .orEmpty()

                val intent = Intent(Intent.ACTION_GET_CONTENT).apply {
                    addCategory(Intent.CATEGORY_OPENABLE)
                    putExtra(Intent.EXTRA_ALLOW_MULTIPLE, allowMultiple)
                    if (acceptTypes.size == 1 && acceptTypes.first().contains('/')) {
                        type = acceptTypes.first()
                    } else {
                        type = "*/*"
                        val validMimes = acceptTypes.filter { it.contains('/') }
                        if (validMimes.isNotEmpty()) {
                            putExtra(Intent.EXTRA_MIME_TYPES, validMimes.toTypedArray())
                        }
                    }
                }

                return try {
                    fileChooserLauncher.launch(Intent.createChooser(intent, null))
                    true
                } catch (_: ActivityNotFoundException) {
                    this@MainActivity.filePathCallback = null
                    filePathCallback.onReceiveValue(null)
                    false
                }
            }
        }

        webView.setDownloadListener { url, userAgent, contentDisposition, mimeType, _ ->
            if (!url.isNullOrBlank()) {
                enqueueDownload(url, userAgent, contentDisposition, mimeType)
            }
        }
    }

    private fun configureBackNavigation() {
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (offlineContainer.visibility != View.VISIBLE && webView.canGoBack()) {
                    webView.goBack()
                } else {
                    isEnabled = false
                    onBackPressedDispatcher.onBackPressed()
                    isEnabled = true
                }
            }
        })
    }

    private fun loadHub(force: Boolean) {
        val hubUrl = (application as WzyrmApp).hubConfig.getHubUrl()
        if (!HubUrl.isValid(hubUrl)) {
            openSetup()
            return
        }
        if (!force && hubUrl == loadedHubUrl) return
        loadedHubUrl = hubUrl
        offlineContainer.visibility = View.GONE
        webView.loadUrl(hubUrl)
    }

    private fun showOfflineState(detail: String?) {
        offlineUrlText.text = loadedHubUrl
        if (!detail.isNullOrBlank()) {
            offlineErrorDetail.text = detail
            offlineErrorDetail.visibility = View.VISIBLE
        } else {
            offlineErrorDetail.visibility = View.GONE
        }
        offlineContainer.visibility = View.VISIBLE
    }

    private fun openSetup() {
        setupLauncher.launch(Intent(this, SetupActivity::class.java))
    }

    private fun openExternalUri(uri: Uri) {
        try {
            val intent = Intent(Intent.ACTION_VIEW, uri).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            startActivity(intent)
        } catch (_: ActivityNotFoundException) {
        }
    }

    private fun enqueueDownload(
        url: String,
        userAgent: String?,
        contentDisposition: String?,
        mimeType: String?
    ) {
        val uri = Uri.parse(url)
        val scheme = uri.scheme?.lowercase().orEmpty()
        if (scheme != "http" && scheme != "https") {
            Toast.makeText(this, R.string.download_failed, Toast.LENGTH_SHORT).show()
            return
        }
        val filename = URLUtil.guessFileName(url, contentDisposition, mimeType)
        try {
            val request = DownloadManager.Request(uri).apply {
                setTitle(filename)
                if (!mimeType.isNullOrBlank()) {
                    setMimeType(mimeType)
                }
                CookieManager.getInstance().getCookie(url)?.takeIf { it.isNotEmpty() }?.let {
                    addRequestHeader("Cookie", it)
                }
                if (!userAgent.isNullOrBlank()) {
                    addRequestHeader("User-Agent", userAgent)
                }
                val config = (application as WzyrmApp).hubConfig
                val token = config.getAuthToken()
                if (!token.isNullOrEmpty() && HubUrl.isSameOrigin(config.getHubUrl(), url)) {
                    addRequestHeader("Authorization", "Bearer $token")
                }
                setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
                setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, filename)
            }
            val dm = getSystemService(DownloadManager::class.java)
            dm?.enqueue(request)
            Toast.makeText(this, getString(R.string.download_started, filename), Toast.LENGTH_SHORT).show()
        } catch (_: Exception) {
            Toast.makeText(this, R.string.download_failed, Toast.LENGTH_SHORT).show()
        }
    }

    private fun syncTokenAndHooks(view: WebView) {
        val token = (application as WzyrmApp).hubConfig.getAuthToken()
        val clearToken = clearWebTokenOnNextLoad && token == null
        clearWebTokenOnNextLoad = false
        val tokenExpr = if (token != null) JSONObject.quote(token) else "null"
        val tokenFpExpr = if (token != null) JSONObject.quote(tokenFingerprint(token)) else "null"
        val script = """
            (function() {
              try {
                var desired = $tokenExpr;
                var desiredFp = $tokenFpExpr;
                var shouldClear = $clearToken;
                var current = localStorage.getItem('wzyrm_token');
                if (shouldClear && current !== null) {
                  localStorage.removeItem('wzyrm_token');
                  sessionStorage.removeItem('wzyrm_android_tok_fp');
                  location.reload();
                  return;
                }
                if (desired && current !== desired) {
                  localStorage.setItem('wzyrm_token', desired);
                  if (sessionStorage.getItem('wzyrm_android_tok_fp') !== desiredFp) {
                    sessionStorage.setItem('wzyrm_android_tok_fp', desiredFp);
                    location.reload();
                    return;
                  }
                } else if (desired && sessionStorage.getItem('wzyrm_android_tok_fp') !== desiredFp) {
                  sessionStorage.setItem('wzyrm_android_tok_fp', desiredFp);
                }
                var reportTheme = function() {
                  var meta = document.querySelector('meta[name="theme-color"]');
                  var bg = (meta && meta.getAttribute('content')) || '';
                  var dark = document.documentElement.classList.contains('dark') ||
                    document.documentElement.dataset.theme === 'dark' ||
                    document.documentElement.dataset.theme === 'charcoal';
                  if (window.$JS_BRIDGE_NAME) window.$JS_BRIDGE_NAME.onThemeChanged(bg, !!dark);
                };
                reportTheme();
                if (!window.__wzyrmAndroidHooks) {
                  window.__wzyrmAndroidHooks = true;
                  var obs = new MutationObserver(reportTheme);
                  obs.observe(document.documentElement, { attributes: true, attributeFilter: ['class', 'data-theme'] });
                  document.addEventListener('touchstart', function(ev) {
                    var el = ev.target;
                    var atTop = window.scrollY <= 0;
                    while (el && el !== document.body && el !== document.documentElement) {
                      if (el.scrollTop > 0) { atTop = false; break; }
                      el = el.parentElement;
                    }
                    if (window.$JS_BRIDGE_NAME) window.$JS_BRIDGE_NAME.setAtTop(atTop);
                  }, { passive: true });
                }
              } catch (e) {}
            })();
        """.trimIndent()
        view.evaluateJavascript(script, null)
    }

    private fun tokenFingerprint(token: String): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(token.toByteArray(Charsets.UTF_8))
        return digest.take(8).joinToString("") { String.format(Locale.US, "%02x", it) }
    }

    private fun extractChosenUris(data: Intent): Array<Uri>? {
        val clip = data.clipData
        if (clip != null && clip.itemCount > 0) {
            val out = ArrayList<Uri>(clip.itemCount)
            for (i in 0 until clip.itemCount) {
                clip.getItemAt(i)?.uri?.let(out::add)
            }
            if (out.isNotEmpty()) return out.toTypedArray()
        }
        val single = data.data
        return if (single != null) arrayOf(single) else null
    }

    private fun isSystemDarkMode(): Boolean {
        return (resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES
    }

    private fun applySystemBarAppearance(isDark: Boolean) {
        WindowInsetsControllerCompat(window, window.decorView).apply {
            isAppearanceLightStatusBars = !isDark
            isAppearanceLightNavigationBars = !isDark
        }
    }

    private fun requestNotificationPermissionIfNeeded() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return
        if (ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) {
            return
        }
        notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
    }

    inner class WebAppBridge {
        @JavascriptInterface
        fun onThemeChanged(bgHex: String?, isDark: Boolean) {
            runOnUiThread {
                applySystemBarAppearance(isDark)
                if (!bgHex.isNullOrBlank()) {
                    try {
                        mainRoot.setBackgroundColor(Color.parseColor(bgHex.trim()))
                    } catch (_: IllegalArgumentException) {
                    }
                }
            }
        }

        @JavascriptInterface
        fun setAtTop(atTop: Boolean) {
            isPageAtTop = atTop
        }

        @JavascriptInterface
        fun openHubSettings() {
            runOnUiThread { openSetup() }
        }
    }

    companion object {
        private const val JS_BRIDGE_NAME = "WzyrmAndroid"
    }
}
