package io.wzyrm.android

import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.animation.DecelerateInterpolator
import android.view.inputmethod.EditorInfo
import android.widget.EditText
import android.widget.ImageButton
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.appcompat.widget.SwitchCompat
import androidx.core.content.ContextCompat
import androidx.core.content.IntentCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

class ShareActivity : AppCompatActivity() {
    private lateinit var shareSheet: View
    private lateinit var setupNeededGroup: View
    private lateinit var shareContentGroup: View
    private lateinit var previewIcon: ImageView
    private lateinit var previewTitle: TextView
    private lateinit var previewMeta: TextView
    private lateinit var channelChipContainer: LinearLayout
    private lateinit var generalChip: TextView
    private lateinit var quickSave: TextView
    private lateinit var copyToComputer: SwitchCompat
    private lateinit var noteInput: EditText
    private lateinit var tagsInput: EditText
    private lateinit var dropButton: View

    private var sharedText: String = ""
    private var sharedUris: List<Uri> = emptyList()
    private var fallbackMime: String? = null
    private var channels: List<ChannelSummary> = HubConfig.defaultChannels()
    private var selectedSlug: String = HubConfig.DEFAULT_CHANNEL_SLUG
    private var userSelectedChannel: Boolean = false
    private var submitting = false

    private val setupLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) {
        refreshConfigurationState()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_share)

        val scrim = requireViewById<View>(R.id.shareScrim)
        shareSheet = requireViewById(R.id.shareSheet)
        setupNeededGroup = requireViewById(R.id.setupNeededGroup)
        shareContentGroup = requireViewById(R.id.shareContentGroup)
        previewIcon = requireViewById(R.id.previewIcon)
        previewTitle = requireViewById(R.id.previewTitle)
        previewMeta = requireViewById(R.id.previewMeta)
        channelChipContainer = requireViewById(R.id.channelChipContainer)
        generalChip = requireViewById(R.id.generalChip)
        quickSave = requireViewById(R.id.quickSave)
        copyToComputer = requireViewById(R.id.copyToComputer)
        noteInput = requireViewById(R.id.noteInput)
        tagsInput = requireViewById(R.id.tagsInput)
        dropButton = requireViewById(R.id.dropButton)

        val baseBottomPad = shareSheet.paddingBottom
        ViewCompat.setOnApplyWindowInsetsListener(shareSheet) { v, insets ->
            val bottomInset = insets.getInsets(
                WindowInsetsCompat.Type.navigationBars() or WindowInsetsCompat.Type.ime()
            ).bottom
            v.setPadding(v.paddingLeft, v.paddingTop, v.paddingRight, baseBottomPad + bottomInset)
            insets
        }

        scrim.setOnClickListener { finish() }
        requireViewById<ImageButton>(R.id.closeButton).setOnClickListener { finish() }
        requireViewById<View>(R.id.openSetupButton).setOnClickListener {
            setupLauncher.launch(Intent(this, SetupActivity::class.java))
        }
        generalChip.setOnClickListener { selectChannel(HubConfig.DEFAULT_CHANNEL_SLUG) }
        quickSave.setOnClickListener { submitShare() }
        dropButton.setOnClickListener { submitShare() }
        tagsInput.setOnEditorActionListener { _, actionId, _ ->
            if (actionId == EditorInfo.IME_ACTION_DONE) {
                submitShare()
                true
            } else {
                false
            }
        }

        parseIncomingIntent(intent)
        refreshConfigurationState(allowQuickSave = savedInstanceState == null)
        if (!isFinishing) animateSheetIn()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        userSelectedChannel = false
        setSubmitting(false)
        noteInput.text.clear()
        tagsInput.text.clear()
        copyToComputer.isChecked = false
        parseIncomingIntent(intent)
        refreshConfigurationState(allowQuickSave = true)
    }

    private fun animateSheetIn() {
        shareSheet.post {
            shareSheet.translationY = dp(48).toFloat()
            shareSheet.alpha = 0f
            shareSheet.animate()
                .translationY(0f)
                .alpha(1f)
                .setDuration(140L)
                .setInterpolator(DecelerateInterpolator())
                .start()
        }
    }

    private fun refreshConfigurationState(allowQuickSave: Boolean = false) {
        val app = application as WzyrmApp
        if (!app.hubConfig.isConfigured()) {
            setupNeededGroup.visibility = View.VISIBLE
            shareContentGroup.visibility = View.GONE
            return
        }

        setupNeededGroup.visibility = View.GONE
        shareContentGroup.visibility = View.VISIBLE

        channels = app.hubConfig.getCachedChannels()
        if (!userSelectedChannel || channels.none { it.slug == selectedSlug }) {
            selectedSlug = app.hubConfig.shareDestination(channels)
        }
        if (allowQuickSave && app.hubConfig.quickSaveOnShare &&
            channels.any { it.slug == selectedSlug && !it.temporary } &&
            (sharedUris.isNotEmpty() || sharedText.isNotBlank())) {
            submitShare()
            if (submitting) return
        }
        renderChannelChips()
        loadLiveChannels()
        renderPayloadPreview()
    }

    private fun parseIncomingIntent(incoming: Intent?) {
        if (incoming == null) return
        fallbackMime = incoming.type
        val text = incoming.getStringExtra(Intent.EXTRA_TEXT)?.trim().orEmpty()
        val subject = incoming.getStringExtra(Intent.EXTRA_SUBJECT)?.trim().orEmpty()

        sharedText = when {
            text.isNotEmpty() && subject.isNotEmpty() && !text.contains(subject) && !isLikelyUrl(subject) ->
                "$subject\n$text"
            text.isNotEmpty() -> text
            subject.isNotEmpty() -> subject
            else -> ""
        }

        val collected = LinkedHashSet<Uri>()
        when (incoming.action) {
            Intent.ACTION_SEND -> {
                IntentCompat.getParcelableExtra(incoming, Intent.EXTRA_STREAM, Uri::class.java)?.let(collected::add)
            }
            Intent.ACTION_SEND_MULTIPLE -> {
                IntentCompat.getParcelableArrayListExtra(incoming, Intent.EXTRA_STREAM, Uri::class.java)
                    ?.forEach(collected::add)
            }
        }
        if (collected.isEmpty()) {
            val clip = incoming.clipData
            if (clip != null) {
                for (i in 0 until clip.itemCount) {
                    clip.getItemAt(i)?.uri?.let(collected::add)
                }
            }
        }
        sharedUris = collected.toList()
    }

    private fun renderPayloadPreview() {
        if (sharedUris.isEmpty()) {
            previewIcon.setImageResource(if (isLikelyUrl(sharedText)) R.drawable.ic_link else R.drawable.ic_file)
            previewTitle.text = sharedText.ifBlank { getString(R.string.share_nothing_to_send) }
            previewMeta.visibility = View.GONE
            return
        }

        previewIcon.setImageResource(iconForMime(fallbackMime))
        previewTitle.text = if (sharedUris.size == 1) "Preparing file…" else "${sharedUris.size} files"
        previewMeta.visibility = View.GONE

        lifecycleScope.launch {
            val metas = withContext(Dispatchers.IO) {
                sharedUris.map { uri -> ContentResolverReader.inspect(contentResolver, uri, fallbackMime) }
            }
            if (metas.isEmpty()) return@launch

            val primaryMime = metas.first().mimeType
            previewIcon.setImageResource(iconForMime(primaryMime))

            val totalBytes = metas.mapNotNull { it.sizeBytes.takeIf { s -> s >= 0L } }.sum()
            val allKnownSizes = metas.all { it.sizeBytes >= 0L }

            if (metas.size == 1) {
                previewTitle.text = metas.first().filename
                if (allKnownSizes && totalBytes >= 0L) {
                    previewMeta.text = "${HubUrl.formatBytes(totalBytes)} · $primaryMime"
                    previewMeta.visibility = View.VISIBLE
                }
            } else {
                previewTitle.text = "${metas.size} files · ${metas.first().filename}"
                if (totalBytes > 0L) {
                    val prefix = if (allKnownSizes) "" else "≥ "
                    previewMeta.text = "$prefix${HubUrl.formatBytes(totalBytes)}"
                    previewMeta.visibility = View.VISIBLE
                }
            }
        }
    }

    private fun loadLiveChannels() {
        val app = application as WzyrmApp
        val hubUrl = app.hubConfig.getHubUrl()
        val token = app.hubConfig.getAuthToken()
        lifecycleScope.launch {
            try {
                val live = app.apiClient.listChannels(hubUrl, token)
                if (live.isNotEmpty() && app.hubConfig.getHubUrl() == hubUrl && !submitting) {
                    val selected = channels.firstOrNull { it.slug == selectedSlug && userSelectedChannel }
                    app.hubConfig.saveCachedChannels(live)
                    channels = live
                    selectedSlug = live.firstOrNull {
                        selected != null && (it.id == selected.id || (selected.id == selected.slug && it.slug == selected.slug))
                    }?.slug
                        ?: app.hubConfig.shareDestination(channels)
                    renderChannelChips()
                }
            } catch (_: Exception) {
            }
        }
    }

    private fun renderChannelChips() {
        channelChipContainer.removeAllViews()
        val config = (application as WzyrmApp).hubConfig
        val ordered = HubConfig.orderChannelsForShare(channels, config.recentChannels())
        generalChip.visibility = if (ordered.any { it.slug == HubConfig.DEFAULT_CHANNEL_SLUG }) View.VISIBLE else View.GONE
        val marginEnd = dp(6)
        val padH = dp(11)
        val chipHeight = dp(44)

        ordered.filterNot { it.slug == HubConfig.DEFAULT_CHANNEL_SLUG }.forEach { channel ->
            val chip = TextView(this).apply {
                text = "#${channel.slug}"
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 12.5f)
                ContextCompat.getColorStateList(this@ShareActivity, R.color.chip_channel_text)?.let(::setTextColor)
                setBackgroundResource(R.drawable.bg_chip_channel)
                gravity = Gravity.CENTER
                setPadding(padH, 0, padH, 0)
                isSelected = channel.slug == selectedSlug
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.WRAP_CONTENT,
                    chipHeight
                ).apply {
                    setMargins(0, 0, marginEnd, 0)
                }
                setOnClickListener { selectChannel(channel.slug) }
                tag = channel.slug
            }
            channelChipContainer.addView(chip)
        }
        updateChipSelection()
    }

    private fun selectChannel(slug: String) {
        if (submitting) return
        selectedSlug = slug
        userSelectedChannel = true
        updateChipSelection()
    }

    private fun updateChipSelection() {
        generalChip.isSelected = selectedSlug == HubConfig.DEFAULT_CHANNEL_SLUG
        quickSave.text = getString(R.string.share_quick_save, selectedSlug)
        for (i in 0 until channelChipContainer.childCount) {
            val child = channelChipContainer.getChildAt(i)
            child.isSelected = child.tag == selectedSlug
        }
    }

    private fun setSubmitting(busy: Boolean) {
        submitting = busy
        listOf(quickSave, dropButton, noteInput, tagsInput, copyToComputer).forEach { it.isEnabled = !busy }
        if (busy) quickSave.setText(R.string.share_staging) else updateChipSelection()
    }

    private fun submitShare() {
        if (submitting || isFinishing) return
        val app = application as WzyrmApp
        if (!app.hubConfig.isConfigured()) {
            setupLauncher.launch(Intent(this, SetupActivity::class.java))
            return
        }

        val note = noteInput.text.toString().trim()
        val combinedBody = when {
            note.isNotEmpty() && sharedText.isNotEmpty() -> "$note\n\n$sharedText"
            note.isNotEmpty() -> note
            else -> sharedText
        }

        if (combinedBody.isBlank() && sharedUris.isEmpty()) {
            Toast.makeText(this, R.string.share_nothing_to_send, Toast.LENGTH_SHORT).show()
            return
        }

        val tags = HubUrl.parseTags(tagsInput.text.toString())
        val original = intent
        val hub = app.hubConfig.getHubUrl()
        val library = app.hubConfig.getLibraryId()
        val channel = selectedSlug
        val channelId = channels.firstOrNull { it.slug == channel }?.id
        val uris = sharedUris
        val mime = fallbackMime
        val clipboard = copyToComputer.isChecked
        setSubmitting(true)
        lifecycleScope.launch {
            val id = try {
                withContext(Dispatchers.IO) {
                    val sources = uris.map {
                        ContentResolverByteSource(contentResolver, ContentResolverReader.inspect(contentResolver, it, mime))
                    }
                    PendingShare(channel, combinedBody, tags, clipboard, sources, channelId, library)
                        .stage(noBackupFilesDir, hub)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (intent === original) {
                    setSubmitting(false)
                    refreshConfigurationState()
                }
                Toast.makeText(this@ShareActivity, R.string.share_queue_failed, Toast.LENGTH_LONG).show()
                return@launch
            }
            val started = hub == app.hubConfig.getHubUrl() && runCatching {
                ContextCompat.startForegroundService(this@ShareActivity, UploadService.retryIntent(this@ShareActivity, id, channel))
            }.getOrNull() != null
            if (started) app.hubConfig.rememberChannel(channel)
            val message = if (started) getString(R.string.share_enqueued, channel) else getString(R.string.share_retry_later)
            Toast.makeText(this@ShareActivity, message, Toast.LENGTH_SHORT).show()
            if (intent === original) finish()
        }
    }

    private fun iconForMime(mime: String?): Int {
        val lower = mime?.lowercase().orEmpty()
        return when {
            lower.startsWith("image/") -> R.drawable.ic_image
            lower.startsWith("video/") -> R.drawable.ic_video
            lower.startsWith("audio/") -> R.drawable.ic_audio
            else -> R.drawable.ic_file
        }
    }

    private fun isLikelyUrl(text: String): Boolean {
        val trimmed = text.trim()
        return trimmed.startsWith("http://", ignoreCase = true) ||
            trimmed.startsWith("https://", ignoreCase = true)
    }

    private fun dp(value: Int): Int {
        return TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            value.toFloat(),
            resources.displayMetrics
        ).toInt()
    }
}
