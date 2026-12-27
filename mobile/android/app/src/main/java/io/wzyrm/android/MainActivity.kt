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
import android.provider.Settings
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
import androidx.core.content.FileProvider
import androidx.core.graphics.Insets
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import com.google.android.material.snackbar.Snackbar
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.util.Locale

class MainActivity : AppCompatActivity() {
    private lateinit var mainRoot: View
    private lateinit var webView: WebView
    private lateinit var loadingBar: ProgressBar
    private lateinit var offlineContainer: View
    private lateinit var offlineUrlText: TextView
    private lateinit var offlineErrorDetail: TextView

    private lateinit var session: WebViewSession
    private lateinit var appUpdater: AppUpdater
    private var loaded: HubConnection? = null
    private var loadJob: Job? = null
    private var retryJob: Job? = null
    private var updateJob: Job? = null
    private var retryDelay = 1000L
    private var filePathCallback: ValueCallback<Array<Uri>>? = null
    private var pendingMicrophone: PermissionRequest? = null
    private var pageIsDark: Boolean? = null
    private var pendingVerifiedUpdate: PendingInstall? = null
    private var awaitingInstallerReturn = false
    private var installerPauseObserved = false
    private var installerFocusLost = false
    private var activeInstallVersion: String? = null

    private data class PendingInstall(
        val version: String,
        val apkPath: String,
        val sha256: String
    )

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

    private val unknownSourcesLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) {
        val pending = pendingVerifiedUpdate ?: return@registerForActivityResult
        pendingVerifiedUpdate = null
        resumePendingInstallAfterPermission(pending)
    }

    private fun isTrustedHubPage(): Boolean {
        val hub = (application as WzyrmApp).hubConfig.getHubUrl()
        return !isFinishing && !isDestroyed && hub.isNotEmpty() &&
            HubUrl.isSameOrigin(hub, webView.url.orEmpty())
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

        val app = application as WzyrmApp
        appUpdater = AppUpdater(
            httpClient = app.httpClient,
            updatesDir = File(cacheDir, AppUpdater.UPDATES_DIR_NAME),
            userAgent = "wzyrm-android/${BuildConfig.VERSION_NAME}"
        )
        pendingVerifiedUpdate = restorePendingInstall(savedInstanceState)
        if (pendingVerifiedUpdate == null) {
            lifecycleScope.launch(Dispatchers.IO) {
                appUpdater.cleanupStaleUpdates()
            }
        }

        session = WebViewSession(app, webView) { loaded = it }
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
        webView.onResume()
        maybeCompleteInstallerReturn(fromResume = true)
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
        if (awaitingInstallerReturn) {
            installerPauseObserved = true
        }
        webView.onPause()
        retryJob?.cancel()
        super.onPause()
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (awaitingInstallerReturn) {
            if (!hasFocus) {
                installerFocusLost = true
            } else if (installerFocusLost) {
                maybeCompleteInstallerReturn(fromResume = false)
            }
        }
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        val pending = pendingVerifiedUpdate
        if (pending != null) {
            outState.putString(STATE_PENDING_UPDATE_VERSION, pending.version)
            outState.putString(STATE_PENDING_UPDATE_PATH, pending.apkPath)
            outState.putString(STATE_PENDING_UPDATE_SHA256, pending.sha256)
        }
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
        updateJob?.cancel()
        pendingVerifiedUpdate = null
        awaitingInstallerReturn = false
        installerPauseObserved = false
        installerFocusLost = false
        activeInstallVersion = null
        session.detach()
        webView.removeJavascriptInterface(JS_BRIDGE_NAME)
        webView.destroy()
        super.onDestroy()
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
                offlineContainer.visibility = View.GONE
                loadingBar.visibility = View.VISIBLE
                loadingBar.progress = 15
            }

            override fun onPageFinished(view: WebView?, url: String?) {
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

    private fun restorePendingInstall(savedInstanceState: Bundle?): PendingInstall? {
        if (savedInstanceState == null) return null
        val version = savedInstanceState.getString(STATE_PENDING_UPDATE_VERSION)?.takeIf { it.isNotBlank() } ?: return null
        val path = savedInstanceState.getString(STATE_PENDING_UPDATE_PATH)?.takeIf { it.isNotBlank() } ?: return null
        val sha256 = savedInstanceState.getString(STATE_PENDING_UPDATE_SHA256)?.takeIf { it.isNotBlank() } ?: return null
        return PendingInstall(version = version, apkPath = path, sha256 = sha256)
    }

    private fun emitUpdateEvent(event: UpdateEvent) {
        if (!isTrustedHubPage()) return
        webView.evaluateJavascript(AppUpdater.buildUpdateEventScript(event), null)
    }

    private fun startVerifiedUpdate(request: UpdateRequest) {
        if (!isTrustedHubPage()) return
        if (updateJob?.isActive == true || appUpdater.activeVersion() != null) return

        pendingVerifiedUpdate = null
        awaitingInstallerReturn = false
        installerPauseObserved = false
        installerFocusLost = false
        activeInstallVersion = null

        updateJob = lifecycleScope.launch {
            try {
                val outcome = appUpdater.downloadAndVerify(request) { event ->
                    withContext(Dispatchers.Main) {
                        emitUpdateEvent(event)
                    }
                }
                if (isFinishing || isDestroyed) return@launch
                when (outcome) {
                    is UpdateDownloadResult.AlreadyInProgress -> Unit
                    is UpdateDownloadResult.Verified -> handOffVerifiedUpdate(outcome.update)
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: UpdateException) {
                if (!isFinishing && !isDestroyed) {
                    emitUpdateEvent(
                        UpdateEvent.Error(
                            version = request.version,
                            message = e.message ?: getString(R.string.update_error_generic)
                        )
                    )
                }
            } catch (_: Exception) {
                if (!isFinishing && !isDestroyed) {
                    emitUpdateEvent(
                        UpdateEvent.Error(
                            version = request.version,
                            message = getString(R.string.update_error_generic)
                        )
                    )
                }
            }
        }
    }

    private fun handOffVerifiedUpdate(verified: VerifiedUpdate) {
        if (isFinishing || isDestroyed) return
        if (packageManager.canRequestPackageInstalls()) {
            launchApkInstaller(verified)
            return
        }
        pendingVerifiedUpdate = PendingInstall(
            version = verified.version,
            apkPath = verified.apkFile.absolutePath,
            sha256 = verified.sha256
        )
        emitUpdateEvent(
            UpdateEvent.PermissionRequired(
                version = verified.version,
                message = getString(R.string.update_permission_required)
            )
        )
        try {
            val intent = Intent(
                Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                Uri.parse("package:$packageName")
            )
            unknownSourcesLauncher.launch(intent)
        } catch (_: ActivityNotFoundException) {
            pendingVerifiedUpdate = null
            emitUpdateEvent(
                UpdateEvent.Error(
                    version = verified.version,
                    message = getString(R.string.update_permission_settings_unavailable)
                )
            )
        }
    }

    private fun resumePendingInstallAfterPermission(pending: PendingInstall) {
        if (isFinishing || isDestroyed) return
        if (!packageManager.canRequestPackageInstalls()) {
            emitUpdateEvent(
                UpdateEvent.Error(
                    version = pending.version,
                    message = getString(R.string.update_permission_denied)
                )
            )
            return
        }
        updateJob?.cancel()
        updateJob = lifecycleScope.launch {
            emitUpdateEvent(UpdateEvent.Verifying(pending.version))
            val apkFile = File(pending.apkPath)
            val valid = try {
                appUpdater.verifyCachedApk(apkFile, pending.sha256)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                false
            }
            if (isFinishing || isDestroyed) return@launch
            if (!valid) {
                emitUpdateEvent(
                    UpdateEvent.Error(
                        version = pending.version,
                        message = getString(R.string.update_file_missing)
                    )
                )
                return@launch
            }
            launchApkInstaller(VerifiedUpdate(pending.version, apkFile, pending.sha256))
        }
    }

    private fun launchApkInstaller(verified: VerifiedUpdate) {
        if (isFinishing || isDestroyed) return
        if (!packageManager.canRequestPackageInstalls()) {
            emitUpdateEvent(
                UpdateEvent.Error(
                    version = verified.version,
                    message = getString(R.string.update_permission_denied)
                )
            )
            return
        }
        try {
            val apkUri = FileProvider.getUriForFile(
                this,
                "$packageName.fileprovider",
                verified.apkFile
            )
            val installIntent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(apkUri, AppUpdater.APK_MIME_TYPE)
                addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            activeInstallVersion = verified.version
            awaitingInstallerReturn = true
            installerPauseObserved = false
            installerFocusLost = false
            emitUpdateEvent(UpdateEvent.Installing(verified.version))
            startActivity(installIntent)
        } catch (_: Exception) {
            activeInstallVersion = null
            awaitingInstallerReturn = false
            installerPauseObserved = false
            installerFocusLost = false
            emitUpdateEvent(
                UpdateEvent.Error(
                    version = verified.version,
                    message = getString(R.string.update_installer_unavailable)
                )
            )
        }
    }

    private fun maybeCompleteInstallerReturn(fromResume: Boolean) {
        if (!awaitingInstallerReturn) return
        val returned = if (fromResume) installerPauseObserved else installerFocusLost
        if (!returned) return
        val version = activeInstallVersion.orEmpty()
        awaitingInstallerReturn = false
        installerPauseObserved = false
        installerFocusLost = false
        activeInstallVersion = null
        emitUpdateEvent(UpdateEvent.Idle(version))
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
        fun openHubSettings() {
            runOnUiThread { openSetup() }
        }

        @JavascriptInterface
        fun getAppVersion(): String = BuildConfig.VERSION_NAME

        @JavascriptInterface
        fun installUpdate(url: String?, version: String?, sha256: String?): Boolean {
            if (isFinishing || isDestroyed) return false
            val request = AppUpdater.validateRequest(url, version, sha256)
            if (request == null) {
                val safeVersion = AppUpdater.normalizeVersion(version).orEmpty()
                runOnUiThread {
                    emitUpdateEvent(
                        UpdateEvent.Error(
                            version = safeVersion,
                            message = getString(R.string.update_error_invalid_request)
                        )
                    )
                }
                return false
            }
            if (appUpdater.activeVersion() != null) {
                return true
            }
            runOnUiThread {
                startVerifiedUpdate(request)
            }
            return true
        }
    }

    companion object {
        private const val JS_BRIDGE_NAME = "WzyrmAndroid"
        private const val STATE_PENDING_UPDATE_VERSION = "pending_update_version"
        private const val STATE_PENDING_UPDATE_PATH = "pending_update_path"
        private const val STATE_PENDING_UPDATE_SHA256 = "pending_update_sha256"
    }
}
