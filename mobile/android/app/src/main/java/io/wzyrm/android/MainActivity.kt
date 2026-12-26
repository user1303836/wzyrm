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
import android.webkit.MimeTypeMap
import android.webkit.PermissionRequest
import android.webkit.URLUtil
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.ProgressBar
import android.widget.TextView
import android.widget.Toast
import androidx.activity.OnBackPressedCallback
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.result.contract.ActivityResultContracts.PickVisualMedia
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import androidx.core.graphics.Insets
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.swiperefreshlayout.widget.SwipeRefreshLayout
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import com.google.android.material.snackbar.Snackbar
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.Locale

class MainActivity : AppCompatActivity() {
    private lateinit var mainRoot: View
    private lateinit var swipeRefresh: SwipeRefreshLayout
    private lateinit var webView: WebView
    private lateinit var loadingBar: ProgressBar
    private lateinit var offlineContainer: View
    private lateinit var offlineUrlText: TextView
    private lateinit var offlineErrorDetail: TextView

    private lateinit var session: WebViewSession
    private var loaded: HubConnection? = null
    private var loadJob: Job? = null
    private var retryJob: Job? = null
    private var retryDelay = 1000L
    private var filePathCallback: ValueCallback<Array<Uri>>? = null
    private var pendingMicrophone: PermissionRequest? = null
    private var pageIsDark: Boolean? = null

    @Volatile
    private var isPageAtTop: Boolean = false

    private val setupLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        val config = (application as WzyrmApp).hubConfig
        if (config.isConfigured()) {
            loadHub(force = result.resultCode == RESULT_OK && config.needsWebUpdate())
        } else if (loaded == null) {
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

    private val microphonePermissionLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { granted ->
        val request = pendingMicrophone ?: return@registerForActivityResult
        pendingMicrophone = null
        if (granted && isTrustedMicrophoneRequest(request)) {
            request.grant(arrayOf(PermissionRequest.RESOURCE_AUDIO_CAPTURE))
        } else {
            request.deny()
        }
    }

    private fun isTrustedMicrophoneRequest(request: PermissionRequest): Boolean {
        val hub = (application as WzyrmApp).hubConfig.getHubUrl()
        return !isFinishing && !isDestroyed && hub.isNotEmpty() &&
            request.resources.singleOrNull() == PermissionRequest.RESOURCE_AUDIO_CAPTURE &&
            HubUrl.isSameOrigin(hub, request.origin.toString()) &&
            HubUrl.isSameOrigin(hub, webView.url.orEmpty())
    }

    private fun cancelPendingMicrophone() {
        pendingMicrophone?.deny()
        pendingMicrophone = null
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)

        mainRoot = requireViewById(R.id.mainRoot)
        swipeRefresh = requireViewById(R.id.swipeRefresh)
        webView = requireViewById(R.id.webView)
        loadingBar = requireViewById(R.id.loadingBar)
        offlineContainer = requireViewById(R.id.offlineContainer)
        offlineUrlText = requireViewById(R.id.offlineUrlText)
        offlineErrorDetail = requireViewById(R.id.offlineErrorDetail)

        applySystemBarAppearance(isSystemDarkMode())

        ViewCompat.setOnApplyWindowInsetsListener(mainRoot) { v, insets ->
            val system = WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout()
            val handled = system or WindowInsetsCompat.Type.ime()
            val bars = insets.getInsets(handled)
            v.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            // WebView would otherwise forward the same occlusion to CSS and the visual viewport.
            WindowInsetsCompat.Builder(insets)
                .setInsets(handled, Insets.NONE)
                .setInsetsIgnoringVisibility(system, Insets.NONE)
                .setDisplayCutout(null)
                .build()
        }

        requireViewById<View>(R.id.retryButton).setOnClickListener {
            loadHub(force = true)
        }
        requireViewById<View>(R.id.changeHubButton).setOnClickListener {
            openSetup()
        }

        configurePullToRefresh()
        session = WebViewSession(application as WzyrmApp, webView) { loaded = it }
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

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        if ((application as WzyrmApp).hubConfig.isConfigured()) loadHub(force = false)
    }

    override fun onResume() {
        super.onResume()
        val config = (application as WzyrmApp).hubConfig
        val currentConfigured = config.getHubUrl()
        if (config.isConfigured()) loadHub(force = false)
        lifecycleScope.launch {
            val ids = withContext(Dispatchers.IO) {
                PendingShare.pendingIds(noBackupFilesDir, currentConfigured, config.getLibraryId())
            }.filterNot(UploadService::isUploading)
            if (ids.isEmpty() || currentConfigured != config.getHubUrl()) return@launch
            Snackbar.make(mainRoot, R.string.waiting_to_sync, Snackbar.LENGTH_LONG)
                .setAction(if (ids.size > 1) R.string.retry_all else R.string.offline_retry) {
                    if (currentConfigured != config.getHubUrl()) return@setAction
                    for (id in ids) {
                        try {
                            ContextCompat.startForegroundService(this@MainActivity, UploadService.retryIntent(this@MainActivity, id))
                        } catch (_: RuntimeException) {
                            Toast.makeText(this@MainActivity, R.string.share_retry_later, Toast.LENGTH_LONG).show()
                            break
                        }
                    }
                }.show()
        }
    }

    override fun onPause() {
        retryJob?.cancel()
        super.onPause()
    }

    override fun onStop() {
        session.flush()
        super.onStop()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        applySystemBarAppearance(pageIsDark ?: isSystemDarkMode())
    }

    override fun onDestroy() {
        cancelPendingMicrophone()
        filePathCallback?.onReceiveValue(null)
        filePathCallback = null
        loadJob?.cancel()
        session.detach()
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
            if (loaded != null) {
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
                cancelPendingMicrophone()
                isPageAtTop = false
                offlineContainer.visibility = View.GONE
                loadingBar.visibility = View.VISIBLE
                loadingBar.progress = 15
            }

            override fun onPageFinished(view: WebView?, url: String?) {
                swipeRefresh.isRefreshing = false
                loadingBar.visibility = View.GONE
                val hub = (application as WzyrmApp).hubConfig.getHubUrl()
                if (view != null && url != null && hub.isNotEmpty() && HubUrl.isSameOrigin(hub, url)) {
                    if (offlineContainer.visibility != View.VISIBLE) retryDelay = 1000L
                    session.pageFinished()
                    installPageHooks(view)
                }
            }

            override fun onReceivedHttpError(view: WebView?, request: WebResourceRequest?, response: WebResourceResponse?) {
                if (request?.isForMainFrame == true && response != null && response.statusCode in 500..599) {
                    showOfflineState(response.reasonPhrase)
                }
            }

            override fun onReceivedError(
                view: WebView?,
                request: WebResourceRequest?,
                error: WebResourceError?
            ) {
                if (request?.isForMainFrame != true) return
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

            override fun onPermissionRequest(request: PermissionRequest) {
                when {
                    pendingMicrophone != null || !isTrustedMicrophoneRequest(request) -> request.deny()
                    ContextCompat.checkSelfPermission(this@MainActivity, Manifest.permission.RECORD_AUDIO) ==
                        PackageManager.PERMISSION_GRANTED -> request.grant(arrayOf(PermissionRequest.RESOURCE_AUDIO_CAPTURE))
                    else -> {
                        pendingMicrophone = request
                        microphonePermissionLauncher.launch(Manifest.permission.RECORD_AUDIO)
                    }
                }
            }

            override fun onPermissionRequestCanceled(request: PermissionRequest) {
                if (pendingMicrophone === request) pendingMicrophone = null
            }

            override fun onShowFileChooser(
                webView: WebView?,
                filePathCallback: ValueCallback<Array<Uri>>?,
                fileChooserParams: FileChooserParams?
            ): Boolean {
                if (filePathCallback == null || fileChooserParams == null) return false
                this@MainActivity.filePathCallback?.onReceiveValue(null)
                this@MainActivity.filePathCallback = filePathCallback

                try {
                    fileChooserLauncher.launch(filePickerIntent(fileChooserParams))
                } catch (_: ActivityNotFoundException) {
                    this@MainActivity.filePathCallback = null
                    filePathCallback.onReceiveValue(null)
                }
                return true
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
        val config = (application as WzyrmApp).hubConfig
        val hub = config.connection()
        if (hub.origin == null) {
            openSetup()
            return
        }
        val previous = if (force || offlineContainer.visibility == View.VISIBLE) null else loaded
        if (previous == hub && (hub.deviceToken == null || loadJob?.isActive == true)) return
        retryJob?.cancel()
        loadJob?.cancel()
        loaded = hub
        offlineContainer.visibility = View.GONE
        loadJob = lifecycleScope.launch {
            try {
                val ready = session.prepare(hub, previous) ?: return@launch
                if (config.connection() != ready) return@launch
                loaded = ready
                session.attach(ready)
                webView.loadUrl(ready.url)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                showOfflineState(e.message)
            }
        }
    }

    private fun showOfflineState(detail: String?) {
        swipeRefresh.isRefreshing = false
        loadingBar.visibility = View.GONE
        offlineUrlText.text = loaded?.url
        if (!detail.isNullOrBlank()) {
            offlineErrorDetail.text = detail
            offlineErrorDetail.visibility = View.VISIBLE
        } else {
            offlineErrorDetail.visibility = View.GONE
        }
        offlineContainer.visibility = View.VISIBLE
        retryJob?.cancel()
        if (lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) {
            retryJob = lifecycleScope.launch {
                delay(retryDelay)
                retryDelay = (retryDelay * 2).coerceAtMost(30000L)
                if (offlineContainer.visibility == View.VISIBLE) loadHub(force = true)
            }
        }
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
                val hub = (application as WzyrmApp).hubConfig.connection()
                if (hub.token != null && HubUrl.isSameOrigin(hub.url, url)) {
                    addRequestHeader("Authorization", "Bearer ${hub.token}")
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

    private fun installPageHooks(view: WebView) {
        val script = """
            (function() {
              try {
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
                  var panels = '[data-wzyrm-part="inspector-drawer"], [data-wzyrm-part="pinned-drawer"], ' +
                    '[data-wzyrm-part="thread-drawer"], [data-wzyrm-part="semantic-grid"]';
                  var controls = 'input, textarea, [contenteditable], [role="slider"], audio, video, canvas, ' +
                    '[data-wzyrm-part="video-player"], [data-wzyrm-part="composer"]';
                  var target = null, blocked = false, last;
                  function syncRefresh(force) {
                    var el = target || document.querySelector('[data-wzyrm-part="feed"]');
                    var atTop = !blocked && window.scrollY <= 0 && window.getSelection()?.isCollapsed !== false &&
                      !document.querySelector('dialog[open], [aria-modal="true"], [role="menu"], [role="listbox"]') &&
                      (target ? target.isConnected && !target.closest(panels + ', ' + controls) : !document.querySelector(panels));
                    while (el && atTop) {
                      if (el.scrollTop > 0) atTop = false;
                      el = el.parentElement;
                    }
                    // Reaching the top during an existing scroll must not turn it into a refresh.
                    if (target && !atTop) blocked = true;
                    if ((force === true || last !== atTop) && window.$JS_BRIDGE_NAME) {
                      window.$JS_BRIDGE_NAME.setAtTop(atTop);
                      last = atTop;
                    }
                  }
                  function release(ev) {
                    if (ev.touches.length) return;
                    target = null;
                    blocked = false;
                    syncRefresh();
                  }
                  var capture = { passive: true, capture: true };
                  document.addEventListener('touchstart', function(ev) {
                    target = ev.target;
                    blocked = ev.touches.length !== 1;
                    syncRefresh(true);
                  }, capture);
                  document.addEventListener('touchend', release, capture);
                  document.addEventListener('touchcancel', release, capture);
                  document.addEventListener('scroll', syncRefresh, capture);
                  document.addEventListener('selectionchange', syncRefresh);
                  new MutationObserver(syncRefresh).observe(document.body, {
                    subtree: true, childList: true, attributes: true, attributeFilter: ['open', 'role', 'aria-modal', 'inert']
                  });
                  syncRefresh();
                }
              } catch (e) {}
            })();
        """.trimIndent()
        view.evaluateJavascript(script, null)
    }

    private fun pickerMimeType(value: String): String? {
        val type = value.trim().lowercase(Locale.ROOT)
        if ('/' in type) return type
        if (!type.startsWith('.')) return null
        return when (val extension = type.drop(1)) {
            "pdf" -> "application/pdf"
            "doc" -> "application/msword"
            "docx" -> "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
            "txt" -> "text/plain"
            "md" -> "text/markdown"
            "rtf" -> "application/rtf"
            "csv" -> "text/csv"
            "xls" -> "application/vnd.ms-excel"
            "xlsx" -> "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
            "ppt" -> "application/vnd.ms-powerpoint"
            "pptx" -> "application/vnd.openxmlformats-officedocument.presentationml.presentation"
            "epub" -> "application/epub+zip"
            "pages" -> "application/vnd.apple.pages"
            "numbers" -> "application/vnd.apple.numbers"
            "key" -> "application/vnd.apple.keynote"
            else -> MimeTypeMap.getSingleton().getMimeTypeFromExtension(extension)
        }
    }

    private fun filePickerIntent(params: WebChromeClient.FileChooserParams): Intent {
        val multiple = params.mode == WebChromeClient.FileChooserParams.MODE_OPEN_MULTIPLE
        val types = params.acceptTypes.orEmpty().flatMap { it.orEmpty().split(',') }
            .mapNotNull(::pickerMimeType).distinct()
        val visual = when (types.singleOrNull()) {
            "image/*" -> PickVisualMedia.ImageOnly
            "video/*" -> PickVisualMedia.VideoOnly
            else -> null
        }
        if (visual != null) {
            val request = PickVisualMediaRequest(visual)
            return if (multiple) {
                ActivityResultContracts.PickMultipleVisualMedia().createIntent(this, request)
            } else {
                PickVisualMedia().createIntent(this, request)
            }
        }
        return Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE)
            putExtra(Intent.EXTRA_ALLOW_MULTIPLE, multiple)
            type = types.singleOrNull() ?: "*/*"
            if (types.size > 1 && "*/*" !in types) putExtra(Intent.EXTRA_MIME_TYPES, types.toTypedArray())
        }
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
                pageIsDark = isDark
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
