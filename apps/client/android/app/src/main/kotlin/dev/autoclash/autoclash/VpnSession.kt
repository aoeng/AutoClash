package dev.autoclash.autoclash

import org.json.JSONObject

internal fun vpnState(state: String, message: String? = null): String = JSONObject()
    .put("state", state)
    .put("message", message)
    .put("tunnel", false)
    .toString()

// All session writes run on the main looper, including permission and service callbacks.
internal class VpnSession(val engine: MobileEngine, var request: String) {
    companion object {
        private var sequence = 0
        var active: VpnSession? = null
            private set
        var state = vpnState("stopped")
    }

    val id = ++sequence
    val permissionCode = 0x4000 + (id and 0xfff)
    val notificationCode = 0x5000 + (id and 0xfff)
    var service: AutoClashVpnService? = null
    var ready = false

    init {
        active = this
        state = vpnState("connecting")
    }

    fun updateRules(rules: JSONObject) {
        val start = JSONObject(request)
        for (key in listOf("rules", "group_rules", "game_region")) {
            start.put(key, rules.opt(key))
        }
        request = start.toString()
    }

    fun stop(failure: String? = null) {
        if (active !== this) return
        active = null
        state = if (failure == null) vpnState("stopped") else vpnState("failed", failure)
        service?.shutdown()
        service = null
    }
}
