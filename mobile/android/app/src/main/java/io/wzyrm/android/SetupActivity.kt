package io.wzyrm.android

import android.content.Intent
import android.content.res.Configuration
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
import kotlinx.coroutines.launch

class SetupActivity : AppCompatActivity() {
    private lateinit var hubUrlInput: EditText
    private lateinit var tokenInput: EditText
    private lateinit var statusText: TextView
    private lateinit var testButton: TextView
    private lateinit var saveButton: TextView

    private var testedHubUrl: String? = null
    private var testedLibraryId: String? = null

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
    }

    private fun runConnectionTest() {
        val rawUrl = hubUrlInput.text.toString().trim()
        if (rawUrl.isEmpty()) {
            showStatus(getString(R.string.setup_error_empty_url), isError = true)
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

    companion object {
        const val EXTRA_TOKEN_CLEARED = "token_cleared"
    }

    private fun setBusy(busy: Boolean) {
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
}
