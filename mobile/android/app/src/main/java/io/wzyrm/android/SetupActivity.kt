package io.wzyrm.android

import android.content.Intent
import android.content.res.Configuration
import android.os.Build
import android.os.Bundle
import android.view.View
import android.view.inputmethod.EditorInfo
import android.widget.EditText
import android.widget.TextView
import androidx.activity.enableEdgeToEdge
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

class SetupActivity : AppCompatActivity() {
    private lateinit var hubUrlInput: EditText
    private lateinit var tokenInput: EditText
    private lateinit var statusText: TextView
    private lateinit var pairingCard: View
    private lateinit var pairingTitle: TextView
    private lateinit var pairingCodeText: TextView
    private lateinit var pairingSubtitle: TextView
    private lateinit var cancelPairingButton: TextView
    private lateinit var testButton: TextView
    private lateinit var saveButton: TextView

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

        val root = findViewById<View>(R.id.setupRoot)
        ViewCompat.setOnApplyWindowInsetsListener(root) { v, insets ->
            val bars = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or
                    WindowInsetsCompat.Type.displayCutout() or
                    WindowInsetsCompat.Type.ime()
            )
            v.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            insets
        }

        hubUrlInput = findViewById(R.id.hubUrlInput)
        tokenInput = findViewById(R.id.tokenInput)
        statusText = findViewById(R.id.statusText)
        pairingCard = findViewById(R.id.pairingCard)
        pairingTitle = findViewById(R.id.pairingTitle)
        pairingCodeText = findViewById(R.id.pairingCodeText)
        pairingSubtitle = findViewById(R.id.pairingSubtitle)
        cancelPairingButton = findViewById(R.id.cancelPairingButton)
        testButton = findViewById(R.id.testButton)
        saveButton = findViewById(R.id.saveButton)

        val config = (application as WzyrmApp).hubConfig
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

        handleIncomingPairingIntent(intent)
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
        val token = tokenInput.text.toString().trim().ifEmpty { null }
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

        val token = tokenInput.text.toString().trim().ifEmpty { null }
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
        val deviceName = Build.MODEL?.trim().orEmpty().ifEmpty { "Android" }
        val release = Build.VERSION.RELEASE?.trim().orEmpty()
        val devicePlatform = if (release.isNotEmpty()) "Android $release" else "Android"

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
                            statusText.visibility = View.GONE
                            pairingTitle.text = if (!req.hubName.isNullOrBlank()) {
                                getString(R.string.setup_pairing_confirm_named, req.verifyCode, req.hubName)
                            } else {
                                getString(R.string.setup_pairing_confirm, req.verifyCode)
                            }
                            pairingCodeText.text = req.verifyCode
                            pairingSubtitle.text = getString(R.string.setup_pairing_waiting)
                            pairingCard.visibility = View.VISIBLE
                        }
                    }
                )
                if (gen != pairingGeneration) return@launch

                app.hubConfig.save(link.hubUrl, claimed.sessionToken, claimed.libraryId)
                app.appScope.launch {
                    try {
                        val channels = app.apiClient.listChannels(link.hubUrl, claimed.sessionToken)
                        if (channels.isNotEmpty() && app.hubConfig.getHubUrl() == link.hubUrl) {
                            app.hubConfig.saveCachedChannels(channels)
                        }
                    } catch (_: Exception) {
                    }
                }

                val resultIntent = Intent().putExtra(EXTRA_TOKEN_CLEARED, false)
                setResult(RESULT_OK, resultIntent)
                if (isTaskRoot || launchedViaDeepLink) {
                    val mainIntent = Intent(this@SetupActivity, MainActivity::class.java).apply {
                        addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
                    }
                    startActivity(mainIntent)
                }
                finish()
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

    private fun cancelPairing() {
        pairingJob?.cancel()
    }

    private fun setBusy(busy: Boolean) {
        hubUrlInput.isEnabled = !busy
        tokenInput.isEnabled = !busy
        testButton.isEnabled = !busy
        saveButton.isEnabled = !busy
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

    companion object {
        const val EXTRA_TOKEN_CLEARED = "token_cleared"
    }
}
