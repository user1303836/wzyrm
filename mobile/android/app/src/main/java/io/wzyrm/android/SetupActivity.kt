package io.wzyrm.android

import android.content.Intent
import android.content.res.Configuration
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Typeface
import android.os.Build
import android.os.Bundle
import android.text.SpannableString
import android.text.Spanned
import android.text.TextUtils
import android.text.style.ReplacementSpan
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.inputmethod.EditorInfo
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.TextView
import androidx.activity.enableEdgeToEdge
import androidx.appcompat.app.AppCompatActivity
import androidx.appcompat.widget.SwitchCompat
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlin.math.roundToInt

class SetupActivity : AppCompatActivity() {
    private lateinit var hubUrlInput: EditText
    private lateinit var tokenInput: EditText
    private lateinit var statusText: TextView
    private lateinit var nearbySection: View
    private lateinit var nearbyListContainer: LinearLayout
    private lateinit var pairingCard: View
    private lateinit var pairingTitle: TextView
    private lateinit var pairingCodeText: TextView
    private lateinit var pairingSubtitle: TextView
    private lateinit var cancelPairingButton: TextView
    private lateinit var testButton: TextView
    private lateinit var saveButton: TextView

    private lateinit var nearbyDiscovery: NearbyHubDiscovery

    private var testedHubUrl: String? = null
    private var testedLibraryId: String? = null
    private var pairingJob: Job? = null
    private var pairingGeneration: Int = 0
    private var launchedViaDeepLink: Boolean = false

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_setup)

        val isNight = (resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES
        WindowInsetsControllerCompat(window, window.decorView).apply {
            isAppearanceLightStatusBars = !isNight
            isAppearanceLightNavigationBars = !isNight
        }

        val root = requireViewById<View>(R.id.setupRoot)
        ViewCompat.setOnApplyWindowInsetsListener(root) { v, insets ->
            val bars = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or
                    WindowInsetsCompat.Type.displayCutout() or
                    WindowInsetsCompat.Type.ime()
            )
            v.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            insets
        }

        hubUrlInput = requireViewById(R.id.hubUrlInput)
        tokenInput = requireViewById(R.id.tokenInput)
        statusText = requireViewById(R.id.statusText)
        nearbySection = requireViewById(R.id.nearbySection)
        nearbyListContainer = requireViewById(R.id.nearbyListContainer)
        pairingCard = requireViewById(R.id.pairingCard)
        pairingTitle = requireViewById(R.id.pairingTitle)
        pairingCodeText = requireViewById(R.id.pairingCodeText)
        pairingSubtitle = requireViewById(R.id.pairingSubtitle)
        cancelPairingButton = requireViewById(R.id.cancelPairingButton)
        testButton = requireViewById(R.id.testButton)
        saveButton = requireViewById(R.id.saveButton)

        val config = (application as WzyrmApp).hubConfig
        requireViewById<SwitchCompat>(R.id.quickSaveOnShare).apply {
            isChecked = config.quickSaveOnShare
            setOnCheckedChangeListener { _, enabled -> config.quickSaveOnShare = enabled }
        }
        hubUrlInput.setText(config.getHubUrl())
        tokenInput.setText(config.getAuthToken().orEmpty())

        tokenInput.setOnEditorActionListener { _, actionId, _ ->
            if (actionId == EditorInfo.IME_ACTION_DONE) {
                saveAndConnect()
                true
            } else {
                false
            }
        }

        testButton.setOnClickListener { runConnectionTest() }
        saveButton.setOnClickListener { saveAndConnect() }
        cancelPairingButton.setOnClickListener { cancelPairing() }

        nearbyDiscovery = NearbyHubDiscovery(this) { hubs ->
            renderNearbyHubs(hubs)
        }

        handleIncomingPairingIntent(intent)
    }

    override fun onStart() {
        super.onStart()
        nearbyDiscovery.start()
    }

    override fun onStop() {
        nearbyDiscovery.stop()
        super.onStop()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleIncomingPairingIntent(intent)
    }

    override fun onDestroy() {
        pairingGeneration++
        pairingJob?.cancel()
        pairingJob = null
        super.onDestroy()
    }

    private fun handleIncomingPairingIntent(incoming: Intent?) {
        val rawUri = incoming?.dataString?.trim().orEmpty()
        if (rawUri.isEmpty()) return
        val link = HubUrl.parsePairingLink(rawUri) ?: return
        launchedViaDeepLink = true
        hubUrlInput.setText(rawUri)
        tokenInput.setText("")
        startPairing(link)
    }

    private fun renderNearbyHubs(hubs: List<NearbyHub>) {
        nearbyListContainer.removeAllViews()
        if (hubs.isEmpty()) {
            nearbySection.visibility = View.GONE
            return
        }
        nearbySection.visibility = View.VISIBLE

        val padH = dp(14)
        val padV = dp(11)
        val gap = dp(8)
        val primaryInk = ContextCompat.getColor(this, R.color.ink_primary)
        val mutedInk = ContextCompat.getColor(this, R.color.ink_muted)
        val accentInk = ContextCompat.getColor(this, R.color.accent)

        hubs.forEachIndexed { idx, hub ->
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                setBackgroundResource(R.drawable.bg_button_secondary)
                setPadding(padH, padV, padH, padV)
                isClickable = true
                isFocusable = true
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply {
                    if (idx > 0) topMargin = gap
                }
                setOnClickListener { startNearbyPairing(hub) }
            }

            val textCol = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            }

            val titleView = TextView(this).apply {
                text = hub.name
                setTextColor(primaryInk)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }

            val endpoint = if (hub.port == 80) hub.host else "${hub.host}:${hub.port}"
            val metaRes = if (hub.role == "nas") {
                R.string.setup_nearby_meta_nas
            } else {
                R.string.setup_nearby_meta_desktop
            }
            val subtitleView = TextView(this).apply {
                text = getString(metaRes, endpoint)
                setTextColor(mutedInk)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 11.5f)
                typeface = Typeface.MONOSPACE
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }

            textCol.addView(titleView)
            textCol.addView(subtitleView)

            val actionView = TextView(this).apply {
                text = getString(R.string.setup_nearby_pair_action)
                setTextColor(accentInk)
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
                typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
                setPadding(dp(12), 0, 0, 0)
            }

            row.addView(textCol)
            row.addView(actionView)
            nearbyListContainer.addView(row)
        }
    }

    private fun connectionToken(hubUrl: String): String? {
        val token = (application as WzyrmApp).hubConfig.tokenForHub(hubUrl, tokenInput.text.toString())
        if (token == null) tokenInput.text.clear()
        return token
    }

    private fun runConnectionTest() {
        val rawUrl = hubUrlInput.text.toString().trim()
        if (rawUrl.isEmpty()) {
            showStatus(getString(R.string.setup_error_empty_url), isError = true)
            return
        }
        HubUrl.parsePairingLink(rawUrl)?.let { link ->
            startPairing(link)
            return
        }
        val normalized = HubUrl.normalize(rawUrl)
        if (!HubUrl.isValid(normalized)) {
            showStatus(getString(R.string.setup_error_invalid_url), isError = true)
            return
        }
        val token = connectionToken(normalized)
        val app = application as WzyrmApp

        setBusy(true)
        showStatus(getString(R.string.setup_testing), isError = false, neutral = true)

        lifecycleScope.launch {
            try {
                val summary = app.apiClient.testConnection(normalized, token)
                testedHubUrl = normalized
                testedLibraryId = summary.libraryId
                if (normalized == app.hubConfig.getHubUrl() && summary.libraryId != null) {
                    app.hubConfig.setLibraryId(summary.libraryId)
                }
                hubUrlInput.setText(normalized)
                showStatus(
                    getString(R.string.setup_connected, summary.version, summary.channelCount),
                    isError = false
                )
            } catch (e: Exception) {
                showStatus(e.message ?: "Unable to reach hub", isError = true)
            } finally {
                setBusy(false)
            }
        }
    }

    private fun saveAndConnect() {
        val rawUrl = hubUrlInput.text.toString().trim()
        if (rawUrl.isEmpty()) {
            showStatus(getString(R.string.setup_error_empty_url), isError = true)
            return
        }
        HubUrl.parsePairingLink(rawUrl)?.let { link ->
            startPairing(link)
            return
        }
        val normalized = HubUrl.normalize(rawUrl)
        if (!HubUrl.isValid(normalized)) {
            showStatus(getString(R.string.setup_error_invalid_url), isError = true)
            return
        }

        val token = connectionToken(normalized)
        val app = application as WzyrmApp
        val hadToken = app.hubConfig.getAuthToken() != null
        val knownLibraryId = if (testedHubUrl == normalized) testedLibraryId else null
        app.hubConfig.save(normalized, token, knownLibraryId)

        // Warm channels and persist library_id on appScope so it completes after SetupActivity finishes.
        app.appScope.launch {
            try {
                val channels = app.apiClient.listChannels(normalized, token)
                if (channels.isNotEmpty() && app.hubConfig.getHubUrl() == normalized) {
                    app.hubConfig.saveCachedChannels(channels)
                }
            } catch (_: Exception) {
            }
            if (knownLibraryId == null) {
                val remoteLibraryId = try {
                    app.apiClient.testConnection(normalized, token).libraryId
                } catch (_: Exception) {
                    try {
                        app.apiClient.fetchHealthLibraryId(normalized, token)
                    } catch (_: Exception) {
                        null
                    }
                }
                if (!remoteLibraryId.isNullOrBlank() && app.hubConfig.getHubUrl() == normalized) {
                    app.hubConfig.setLibraryId(remoteLibraryId)
                }
            }
        }

        val resultIntent = Intent().putExtra(EXTRA_TOKEN_CLEARED, hadToken && token == null)
        setResult(RESULT_OK, resultIntent)
        if (isTaskRoot) {
            startActivity(Intent(this, MainActivity::class.java))
        }
        finish()
    }

    private fun startPairing(link: PairingLink) {
        val gen = ++pairingGeneration
        pairingJob?.cancel()
        val app = application as WzyrmApp
        val (deviceName, devicePlatform) = deviceIdentity()

        setBusy(true)
        pairingCard.visibility = View.GONE
        showStatus(getString(R.string.setup_pairing_starting), isError = false, neutral = true)

        pairingJob = lifecycleScope.launch {
            try {
                val claimed = app.apiClient.pairDevice(
                    link = link,
                    deviceName = deviceName,
                    deviceKind = "android",
                    devicePlatform = devicePlatform,
                    onCodeReady = { req ->
                        if (gen == pairingGeneration) {
                            showPairingCode(req.verifyCode, req.hubName)
                        }
                    }
                )
                if (gen != pairingGeneration) return@launch
                completePairedLogin(link.hubUrl, claimed, fallbackLibraryId = null)
            } catch (_: CancellationException) {
                if (gen == pairingGeneration) {
                    pairingCard.visibility = View.GONE
                    showStatus(getString(R.string.setup_pairing_cancelled), isError = false, neutral = true)
                }
            } catch (e: Exception) {
                if (gen == pairingGeneration) {
                    pairingCard.visibility = View.GONE
                    showStatus(e.message ?: "Pairing failed", isError = true)
                }
            } finally {
                if (gen == pairingGeneration) {
                    pairingJob = null
                    setBusy(false)
                }
            }
        }
    }

    private fun startNearbyPairing(hub: NearbyHub) {
        val gen = ++pairingGeneration
        pairingJob?.cancel()
        val app = application as WzyrmApp
        val (deviceName, devicePlatform) = deviceIdentity()

        hubUrlInput.setText(hub.url)
        tokenInput.setText("")
        setBusy(true)
        pairingCard.visibility = View.GONE
        showStatus(getString(R.string.setup_pairing_starting), isError = false, neutral = true)

        pairingJob = lifecycleScope.launch {
            try {
                val claimed = app.apiClient.pairNearbyDevice(
                    hubUrl = hub.url,
                    deviceName = deviceName,
                    deviceKind = "android",
                    devicePlatform = devicePlatform,
                    onCodeReady = { req ->
                        if (gen == pairingGeneration) {
                            showPairingCode(req.verifyCode, req.hubName ?: hub.name)
                        }
                    }
                )
                if (gen != pairingGeneration) return@launch
                completePairedLogin(hub.url, claimed, fallbackLibraryId = hub.libraryId)
            } catch (_: CancellationException) {
                if (gen == pairingGeneration) {
                    pairingCard.visibility = View.GONE
                    showStatus(getString(R.string.setup_pairing_cancelled), isError = false, neutral = true)
                }
            } catch (e: Exception) {
                if (gen == pairingGeneration) {
                    pairingCard.visibility = View.GONE
                    showStatus(e.message ?: "Pairing failed", isError = true)
                }
            } finally {
                if (gen == pairingGeneration) {
                    pairingJob = null
                    setBusy(false)
                }
            }
        }
    }

    private class TripletGap : ReplacementSpan() {
        override fun getSize(paint: Paint, text: CharSequence, start: Int, end: Int, fm: Paint.FontMetricsInt?): Int =
            (paint.measureText(text, start, end) + paint.textSize * 0.22f).roundToInt()

        override fun draw(canvas: Canvas, text: CharSequence, start: Int, end: Int, x: Float,
                          top: Int, y: Int, bottom: Int, paint: Paint) {
            canvas.drawText(text, start, end, x, y.toFloat(), paint)
        }
    }

    private fun showPairingCode(verifyCode: String, hubName: String?) {
        statusText.visibility = View.GONE
        pairingTitle.text = if (!hubName.isNullOrBlank()) {
            getString(R.string.setup_pairing_confirm_named, verifyCode, hubName)
        } else {
            getString(R.string.setup_pairing_confirm, verifyCode)
        }
        pairingCodeText.text = SpannableString(verifyCode).apply {
            if (length == 6 && all { it in '0'..'9' }) {
                setSpan(TripletGap(), 0, 3, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
            }
        }
        pairingSubtitle.text = getString(R.string.setup_pairing_waiting)
        pairingCard.visibility = View.VISIBLE
    }

    private fun completePairedLogin(hubUrl: String, claimed: PairingClaimResult, fallbackLibraryId: String?) {
        val app = application as WzyrmApp
        val resolvedLibraryId = claimed.libraryId ?: fallbackLibraryId
        app.hubConfig.save(hubUrl, claimed.sessionToken, resolvedLibraryId)
        app.appScope.launch {
            try {
                val channels = app.apiClient.listChannels(hubUrl, claimed.sessionToken)
                if (channels.isNotEmpty() && app.hubConfig.getHubUrl() == hubUrl) {
                    app.hubConfig.saveCachedChannels(channels)
                }
            } catch (_: Exception) {
            }
        }

        val resultIntent = Intent().putExtra(EXTRA_TOKEN_CLEARED, false)
        setResult(RESULT_OK, resultIntent)
        if (isTaskRoot || launchedViaDeepLink) {
            val mainIntent = Intent(this, MainActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            }
            startActivity(mainIntent)
        }
        finish()
    }

    private fun deviceIdentity(): Pair<String, String> {
        val deviceName = Build.MODEL?.trim().orEmpty().ifEmpty { "Android" }
        val release = Build.VERSION.RELEASE?.trim().orEmpty()
        val devicePlatform = if (release.isNotEmpty()) "Android $release" else "Android"
        return deviceName to devicePlatform
    }

    private fun cancelPairing() {
        pairingJob?.cancel()
    }

    private fun setBusy(busy: Boolean) {
        hubUrlInput.isEnabled = !busy
        tokenInput.isEnabled = !busy
        testButton.isEnabled = !busy
        saveButton.isEnabled = !busy
        nearbyListContainer.isEnabled = !busy
        for (i in 0 until nearbyListContainer.childCount) {
            val child = nearbyListContainer.getChildAt(i)
            child.isEnabled = !busy
            child.alpha = if (busy) 0.55f else 1f
        }
        testButton.alpha = if (busy) 0.5f else 1f
        saveButton.alpha = if (busy) 0.5f else 1f
    }

    private fun showStatus(message: String, isError: Boolean, neutral: Boolean = false) {
        statusText.visibility = View.VISIBLE
        statusText.text = message
        val colorRes = when {
            neutral -> R.color.ink_muted
            isError -> R.color.status_danger
            else -> R.color.status_ok
        }
        statusText.setTextColor(ContextCompat.getColor(this, colorRes))
    }

    private fun dp(value: Int): Int {
        return TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            value.toFloat(),
            resources.displayMetrics
        ).toInt()
    }

    companion object {
        const val EXTRA_TOKEN_CLEARED = "token_cleared"
    }
}
