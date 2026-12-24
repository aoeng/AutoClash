package dev.autoclash.autoclash

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.net.ConnectivityManager
import android.net.Network
import android.net.VpnService
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import org.json.JSONObject
import java.io.File
import java.util.concurrent.Executors

class AutoClashVpnService : VpnService() {
    companion object {
        private const val CHANNEL = "vpn"
        private const val NOTIFICATION = 1001
        private const val STOP = "dev.autoclash.autoclash.STOP"

        // Mobile has one process-wide engine. Serialize start/stop even across service recreation.
        private val worker = Executors.newSingleThreadExecutor()
    }

    private val main = Handler(Looper.getMainLooper())
    @Volatile private var session: VpnSession? = null
    private var networks: PhysicalNetworks? = null
    private var hasNetwork = false
    private var lastNotice = ""
    @Volatile private var generation = 0
    private val timeout = Runnable { session?.stop("等待物理网络或 VPN 引擎就绪超时") }
    private val poll = Runnable { execute { it.status() } }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val current = VpnSession.active
        if (intent == null || current == null || current.id != intent.getIntExtra("session", -1)) {
            if (session == null) stopSelfResult(startId)
            return START_NOT_STICKY
        }
        if (intent.action == STOP) {
            current.stop()
            return START_NOT_STICKY
        }
        if (session === current) return START_NOT_STICKY
        session = current
        current.service = this
        try {
            if (!notifyState("正在连接")) return START_NOT_STICKY
            main.postDelayed(timeout, 30_000)
            networks = PhysicalNetworks(getSystemService(ConnectivityManager::class.java), ::reconnect)
            networks?.start()
        } catch (_: Exception) {
            current.stop("无法启动 VPN 通知或监听物理网络")
        }
        return START_NOT_STICKY
    }

    private fun reconnect(network: Network?) {
        val current = session ?: return
        disconnect(current)
        hasNetwork = network != null
        current.ready = false
        VpnSession.state = vpnState("connecting")
        main.postDelayed(timeout, 30_000)
        if (network == null) {
            notifyState("等待网络恢复")
            return
        }
        if (!notifyState("正在连接")) return
        val key = generation
        val request = current.request
        execute { engine ->
            // Resolve the native library before Android starts routing traffic into the TUN.
            engine.status()
            val home = File(noBackupFilesDir, "engine")
            check(home.isDirectory || home.mkdirs())
            check(prepare(this) == null)
            check(key == generation)
            val descriptor = Builder()
                .setSession("AutoClash")
                .setMtu(1500)
                .addAddress("172.19.0.1", 30)
                .addDnsServer("172.19.0.2")
                .addRoute("0.0.0.0", 0)
                .addAddress("fdfe:dcba:9876::1", 126)
                .addRoute("::", 0)
                .setUnderlyingNetworks(arrayOf(network))
                .establish() ?: error("VPN authorization missing")
            descriptor.use { tun ->
                check(key == generation)
                engine.start(tun.fd, home.absolutePath, request) { socket ->
                    key == generation && protectSocket(network, socket)
                }
            }
        }
    }

    private fun protectSocket(network: Network, socket: Int): Boolean {
        return try {
            if (!protect(socket)) return false
            // Bind via a duplicate; ownership of the original socket stays with Go.
            ParcelFileDescriptor.fromFd(socket).use { network.bindSocket(it.fileDescriptor) }
            true
        } catch (_: Exception) {
            false
        }
    }

    internal fun command(json: String, reply: (String) -> Unit) {
        val current = session
        val command = JSONObject(json)
        if (command.optString("action") == "rules") current?.updateRules(command)
        if (current == null || !hasNetwork) {
            reply(VpnSession.state)
            return
        }
        // A page is a private reply. Never replace the service status or reset
        // the health timer when the user scrolls the inventory.
        if (command.optString("action") == "nodes") {
            val key = generation
            worker.execute {
                val page = if (key == generation) runCatching { current.engine.command(json) }.getOrNull() else null
                main.post {
                    reply(if (page != null && key == generation && session === current) page else VpnSession.state)
                }
            }
            return
        }
        execute(reply) { it.command(json) }
    }

    private fun execute(reply: ((String) -> Unit)? = null, call: (MobileEngine) -> String) {
        val current = session ?: return
        val key = generation
        worker.execute {
            val result = if (key == generation) runCatching {
                JSONObject(call(current.engine))
            }.getOrNull() else null
            main.post {
                if (key == generation && session === current) {
                    when (result?.optString("state")) {
                        "running", "direct" -> {
                            if (result.optBoolean("tunnel")) {
                                current.ready = true
                                main.removeCallbacks(timeout)
                                VpnSession.state = result.toString()
                                val direct = result.getString("state") == "direct"
                                val measuring = result.optBoolean("measuring")
                                notifyState(when {
                                    measuring && direct -> "直连 · 正在测速"
                                    measuring -> "分流 · 后台测速"
                                    direct -> "全部直连"
                                    result.optBoolean("manual") -> "分流 · 手动选点"
                                    else -> "分流 · 自动选点"
                                })
                            } else current.stop("引擎未确认 TUN 已启用")
                        }
                        "connecting" -> VpnSession.state = vpnState("connecting")
                        "stopped" -> current.stop()
                        else -> current.stop("Android 转发引擎启动或运行失败")
                    }
                    if (session === current) {
                        main.removeCallbacks(poll)
                        main.postDelayed(poll, 1500)
                    }
                }
                reply?.invoke(VpnSession.state)
            }
        }
    }

    private fun disconnect(current: VpnSession) {
        generation++
        main.removeCallbacks(poll)
        main.removeCallbacks(timeout)
        worker.execute { runCatching { current.engine.stop() } }
    }

    internal fun shutdown() {
        val current = session ?: return
        session = null
        hasNetwork = false
        networks?.close()
        networks = null
        disconnect(current)
        lastNotice = ""
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onRevoke() {
        val revoked = session ?: return
        main.post { revoked.stop("系统已撤销 VPN 授权") }
    }

    override fun onDestroy() {
        session?.stop("VPN 服务已结束")
        super.onDestroy()
    }

    private fun notifyState(text: String): Boolean {
        val current = session ?: return false
        if (lastNotice == text) return true
        return try {
            startForeground(NOTIFICATION, notification(current, text))
            lastNotice = text
            true
        } catch (_: Exception) {
            current.stop("无法显示 VPN 前台服务通知")
            false
        }
    }

    @Suppress("DEPRECATION")
    private fun notification(current: VpnSession, text: String): Notification {
        val builder = if (Build.VERSION.SDK_INT >= 26) {
            val manager = getSystemService(NotificationManager::class.java)
            manager.createNotificationChannel(NotificationChannel(CHANNEL, "VPN 连接", NotificationManager.IMPORTANCE_LOW))
            Notification.Builder(this, CHANNEL)
        } else Notification.Builder(this)
        val flags = PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), flags)
        val stop = PendingIntent.getService(this, current.id,
            Intent(this, AutoClashVpnService::class.java).setAction(STOP).putExtra("session", current.id), flags)
        return builder.setSmallIcon(R.drawable.ic_vpn)
            .setContentTitle("AutoClash")
            .setContentText(text)
            .setContentIntent(open)
            .setOnlyAlertOnce(true)
            .setOngoing(true)
            .addAction(R.drawable.ic_vpn, "停止", stop)
            .build()
    }
}
