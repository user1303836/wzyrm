package io.wzyrm.android

import android.app.Application
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import okhttp3.OkHttpClient

class WzyrmApp : Application() {
    val appScope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    lateinit var httpClient: OkHttpClient
        private set
    lateinit var hubConfig: HubConfig
        private set
    lateinit var apiClient: WzyrmApiClient
        private set
    lateinit var chunkedUploader: ChunkedUploader
        private set

    override fun onCreate() {
        super.onCreate()
        httpClient = WzyrmApiClient.defaultHttpClient()
        hubConfig = HubConfig(this)
        apiClient = WzyrmApiClient(httpClient)
        chunkedUploader = ChunkedUploader(httpClient)
        UploadNotifications.ensureChannel(this)
    }
}
