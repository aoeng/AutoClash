package dev.autoclash.autoclash

import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Handler
import android.os.Looper

internal class PhysicalNetworks(
    private val manager: ConnectivityManager,
    private val onChange: (Network?) -> Unit,
) : ConnectivityManager.NetworkCallback() {
    private val main = Handler(Looper.getMainLooper())
    private val available = mutableSetOf<Network>()
    private var active = false
    private var previous: Network? = null

    fun start() {
        val request = NetworkRequest.Builder()
            .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .build()
        manager.registerNetworkCallback(request, this)
        active = true
    }

    fun close() {
        active = false
        main.removeCallbacksAndMessages(null)
        runCatching { manager.unregisterNetworkCallback(this) }
    }

    override fun onAvailable(network: Network) = changed(network, true)
    override fun onLost(network: Network) = changed(network, false)
    override fun onCapabilitiesChanged(network: Network, capabilities: NetworkCapabilities) =
        changed(network, true)

    private fun changed(network: Network, present: Boolean) {
        main.post {
            if (!active) return@post
            if (present) available.add(network) else available.remove(network)
            main.removeCallbacks(refresh)
            main.postDelayed(refresh, 300)
        }
    }

    private val refresh = Runnable {
        if (!active) return@Runnable
        val next = available.mapNotNull { network ->
            val capabilities = runCatching { manager.getNetworkCapabilities(network) }.getOrNull()
                ?: return@mapNotNull null
            if (!capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN) ||
                !capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            ) return@mapNotNull null
            val validated = capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
            val preference = when {
                capabilities.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> 3
                capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> 2
                else -> 1
            }
            network to (if (validated) preference + 4 else preference)
        }.maxByOrNull { it.second }?.first
        if (next != previous) {
            previous = next
            onChange(next)
        }
    }
}
