package io.wzyrm.android

import android.content.Context
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import androidx.annotation.RequiresApi
import androidx.core.content.ContextCompat
import java.net.Inet4Address
import java.net.InetAddress
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

data class NearbyHub(
    val name: String,
    val host: String,
    val port: Int,
    val url: String,
    val libraryId: String?,
    val role: String,
    val pairEnabled: Boolean = true
) {
    companion object {
        fun fromServiceRecords(
            serviceName: String,
            host: String,
            port: Int,
            attributes: Map<String, ByteArray?>
        ): NearbyHub? {
            val cleanHost = host.trim().substringBefore('%')
            if (cleanHost.isEmpty() || port !in 1..65535) return null

            val txt = LinkedHashMap<String, String>()
            for ((k, v) in attributes) {
                val key = k.trim().lowercase(Locale.US)
                if (key.isEmpty()) continue
                val value = v?.toString(Charsets.UTF_8)?.trim().orEmpty()
                txt[key] = value
            }

            val displayName = txt["name"]?.takeIf { it.isNotEmpty() }
                ?: serviceName.trim().ifEmpty { cleanHost }
            val libraryId = txt["id"]?.takeIf { it.isNotEmpty() }
            val role = when (txt["role"]?.lowercase(Locale.US)) {
                "nas" -> "nas"
                else -> "desktop"
            }
            val rawPair = txt["pair"].orEmpty()
            val pairEnabled = rawPair != "0" && !rawPair.equals("false", ignoreCase = true)

            val formattedHost = if (cleanHost.contains(':') && !cleanHost.startsWith('[')) {
                "[$cleanHost]"
            } else {
                cleanHost
            }
            val url = if (port == 80) "http://$formattedHost" else "http://$formattedHost:$port"

            return NearbyHub(
                name = displayName,
                host = cleanHost,
                port = port,
                url = url,
                libraryId = libraryId,
                role = role,
                pairEnabled = pairEnabled
            )
        }
    }
}

class NearbyHubDiscovery(
    context: Context,
    private val onHubsChanged: (List<NearbyHub>) -> Unit
) {
    private interface ServiceResolver {
        fun resolve(serviceInfo: NsdServiceInfo)
        fun forget(key: String)
        fun clear()
    }

    private val appContext = context.applicationContext
    private val nsdManager = appContext.getSystemService(NsdManager::class.java)
    private val wifiManager = appContext.getSystemService(WifiManager::class.java)
    private val mainHandler = Handler(Looper.getMainLooper())

    private val discovered = ConcurrentHashMap<String, NearbyHub>()
    private val resolver: ServiceResolver? = nsdManager?.let { mgr ->
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            Api34ServiceResolver(mgr)
        } else {
            LegacyServiceResolver(mgr)
        }
    }

    private var discoveryListener: NsdManager.DiscoveryListener? = null
    private var multicastLock: WifiManager.MulticastLock? = null
    private var running = false

    fun start() {
        val manager = nsdManager ?: return
        synchronized(this) {
            if (running) return
            running = true
        }

        acquireMulticastLock()

        val listener = object : NsdManager.DiscoveryListener {
            override fun onDiscoveryStarted(regType: String) {}

            override fun onServiceFound(serviceInfo: NsdServiceInfo) {
                if (!isRunning()) return
                val type = serviceInfo.serviceType?.lowercase(Locale.US).orEmpty()
                if (!type.contains(SERVICE_TYPE_PREFIX)) return
                resolver?.resolve(serviceInfo)
            }

            override fun onServiceLost(serviceInfo: NsdServiceInfo) {
                val key = serviceInfo.serviceName ?: return
                resolver?.forget(key)
                if (discovered.remove(key) != null) {
                    notifyListeners()
                }
            }

            override fun onDiscoveryStopped(serviceType: String) {}

            override fun onStartDiscoveryFailed(serviceType: String, errorCode: Int) {
                stop()
            }

            override fun onStopDiscoveryFailed(serviceType: String, errorCode: Int) {}
        }

        discoveryListener = listener
        try {
            manager.discoverServices(SERVICE_TYPE, NsdManager.PROTOCOL_DNS_SD, listener)
        } catch (_: Exception) {
            stop()
        }
    }

    fun stop() {
        val manager = nsdManager
        val listenerToStop: NsdManager.DiscoveryListener?
        synchronized(this) {
            if (!running && discoveryListener == null) return
            running = false
            listenerToStop = discoveryListener
            discoveryListener = null
        }

        if (manager != null && listenerToStop != null) {
            try {
                manager.stopServiceDiscovery(listenerToStop)
            } catch (_: Exception) {
            }
        }

        resolver?.clear()
        discovered.clear()
        releaseMulticastLock()
    }

    private fun isRunning(): Boolean = synchronized(this) { running }

    private fun onHubResolved(key: String, hub: NearbyHub) {
        if (!isRunning()) return
        if (hub.pairEnabled) {
            discovered[key] = hub
        } else {
            discovered.remove(key)
        }
        notifyListeners()
    }

    private fun onHubRemoved(key: String) {
        if (discovered.remove(key) != null) {
            notifyListeners()
        }
    }

    @RequiresApi(Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
    private inner class Api34ServiceResolver(
        private val manager: NsdManager
    ) : ServiceResolver {
        private val callbacks = ConcurrentHashMap<String, NsdManager.ServiceInfoCallback>()

        override fun resolve(serviceInfo: NsdServiceInfo) {
            val key = serviceInfo.serviceName?.takeIf { it.isNotBlank() } ?: return
            forget(key)

            val callback = object : NsdManager.ServiceInfoCallback {
                override fun onServiceInfoCallbackRegistrationFailed(errorCode: Int) {
                    callbacks.remove(key, this)
                }

                override fun onServiceUpdated(updated: NsdServiceInfo) {
                    val host = pickBestHostAddress(updated.hostAddresses) ?: return
                    val hub = NearbyHub.fromServiceRecords(
                        serviceName = updated.serviceName ?: key,
                        host = host,
                        port = updated.port,
                        attributes = updated.attributes
                    ) ?: return
                    onHubResolved(key, hub)
                }

                override fun onServiceLost() {
                    onHubRemoved(key)
                }

                override fun onServiceInfoCallbackUnregistered() {
                    callbacks.remove(key, this)
                }
            }

            callbacks[key] = callback
            try {
                manager.registerServiceInfoCallback(
                    serviceInfo,
                    ContextCompat.getMainExecutor(appContext),
                    callback
                )
            } catch (_: Exception) {
                callbacks.remove(key, callback)
            }
        }

        override fun forget(key: String) {
            val existing = callbacks.remove(key) ?: return
            try {
                manager.unregisterServiceInfoCallback(existing)
            } catch (_: Exception) {
            }
        }

        override fun clear() {
            for (key in callbacks.keys.toList()) {
                forget(key)
            }
            callbacks.clear()
        }
    }

    private inner class LegacyServiceResolver(
        private val manager: NsdManager
    ) : ServiceResolver {
        private val pending = ArrayDeque<NsdServiceInfo>()
        private var resolving = false

        override fun resolve(serviceInfo: NsdServiceInfo) {
            synchronized(this) {
                if (!isRunning()) return
                pending.addLast(serviceInfo)
                if (resolving) return
                resolving = true
            }
            drain()
        }

        override fun forget(key: String) {}

        override fun clear() {
            synchronized(this) {
                pending.clear()
                resolving = false
            }
        }

        @Suppress("DEPRECATION")
        private fun drain() {
            val next = synchronized(this) {
                if (!isRunning() || pending.isEmpty()) {
                    resolving = false
                    return
                }
                pending.removeFirst()
            }

            try {
                manager.resolveService(next, object : NsdManager.ResolveListener {
                    override fun onResolveFailed(serviceInfo: NsdServiceInfo, errorCode: Int) {
                        drain()
                    }

                    override fun onServiceResolved(resolved: NsdServiceInfo) {
                        val key = resolved.serviceName ?: next.serviceName.orEmpty()
                        val host = resolved.host?.hostAddress
                        if (key.isNotEmpty() && !host.isNullOrBlank()) {
                            val hub = NearbyHub.fromServiceRecords(
                                serviceName = key,
                                host = host,
                                port = resolved.port,
                                attributes = resolved.attributes
                            )
                            if (hub != null) {
                                onHubResolved(key, hub)
                            }
                        }
                        drain()
                    }
                })
            } catch (_: Exception) {
                drain()
            }
        }
    }

    private fun pickBestHostAddress(addresses: List<InetAddress>): String? {
        val ipv4 = addresses.firstOrNull { it is Inet4Address && !it.isLoopbackAddress }
        if (ipv4 != null) return ipv4.hostAddress
        val nonLinkLocal = addresses.firstOrNull { !it.isLoopbackAddress && !it.isLinkLocalAddress }
        if (nonLinkLocal != null) return nonLinkLocal.hostAddress
        return addresses.firstOrNull { !it.isLoopbackAddress }?.hostAddress
            ?: addresses.firstOrNull()?.hostAddress
    }

    private fun notifyListeners() {
        val snapshot = discovered.values
            .distinctBy { it.libraryId ?: it.url }
            .sortedWith(
                compareBy<NearbyHub> { if (it.role == "nas") 0 else 1 }
                    .thenBy { it.name.lowercase(Locale.US) }
            )
        mainHandler.post {
            if (isRunning()) {
                onHubsChanged(snapshot)
            }
        }
    }

    private fun acquireMulticastLock() {
        try {
            val lock = wifiManager?.createMulticastLock("wzyrm_mdns") ?: return
            lock.setReferenceCounted(false)
            lock.acquire()
            multicastLock = lock
        } catch (_: Exception) {
        }
    }

    private fun releaseMulticastLock() {
        val lock = multicastLock
        multicastLock = null
        if (lock?.isHeld == true) {
            try {
                lock.release()
            } catch (_: Exception) {
            }
        }
    }

    companion object {
        const val SERVICE_TYPE = "_wzyrm._tcp."
        private const val SERVICE_TYPE_PREFIX = "_wzyrm._tcp"
    }
}
