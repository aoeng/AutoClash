package dev.autoclash.autoclash

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.VpnService
import android.os.Build
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import org.json.JSONObject

class MainActivity : FlutterActivity() {
    private var channel: MethodChannel? = null
    private var updates: AndroidUpdates? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        updates = AndroidUpdates(this, flutterEngine.dartExecutor.binaryMessenger)
        channel = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "autoclash/vpn").also {
            it.setMethodCallHandler { call, result ->
                when (call.method) {
                    "status" -> result.success(VpnSession.state)
                    "command" -> command(call.arguments as? String, result)
                    else -> result.notImplemented()
                }
            }
        }
    }

    override fun cleanUpFlutterEngine(flutterEngine: FlutterEngine) {
        updates?.close()
        updates = null
        channel?.setMethodCallHandler(null)
        channel = null
        super.cleanUpFlutterEngine(flutterEngine)
    }

    override fun onDestroy() {
        if (isFinishing) VpnSession.active?.takeIf { it.service == null }?.stop()
        super.onDestroy()
    }

    private fun command(json: String?, result: MethodChannel.Result) {
        if (json == null) {
            result.success(vpnState("failed", "缺少 VPN 命令"))
            return
        }
        val action = runCatching { JSONObject(json).getString("action") }.getOrNull()
        val session = VpnSession.active
        val service = session?.service
        when (action) {
            "start" -> if (session == null) start(json)
            "stop" -> {
                if (session != null) session.stop() else VpnSession.state = vpnState("stopped")
            }
            "rules", "select", "auto", "initialize", "cancel", "nodes" -> {
                if (action == "cancel" && session != null && !session.ready) {
                    session.stop()
                    result.success(VpnSession.state)
                    return
                }
                if (service != null) {
                    service.command(json, result::success)
                    return
                }
                if (action == "rules") session?.updateRules(JSONObject(json))
                if (session == null) {
                    result.success(vpnState("failed", "请先开启 Android VPN"))
                    return
                }
            }
            else -> {
                result.success(vpnState("failed", "无法识别 VPN 命令"))
                return
            }
        }
        result.success(VpnSession.state)
    }

    private fun start(json: String) {
        val engine = mobileEngine()
        if (engine == null) {
            VpnSession.state = vpnState("failed", "当前版本未集成 Android 转发引擎")
            return
        }
        val session = VpnSession(engine, json)
        try {
            val intent = VpnService.prepare(this)
            if (intent != null) {
                startActivityForResult(intent, session.permissionCode)
            } else {
                requestNotifications(session)
            }
        } catch (_: Exception) {
            session.stop("无法申请 Android VPN 授权")
        }
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        val session = VpnSession.active
        if (session == null || requestCode != session.permissionCode) {
            super.onActivityResult(requestCode, resultCode, data)
            return
        }
        if (resultCode != RESULT_OK) {
            session.stop("VPN 授权已取消")
            return
        }
        try {
            requestNotifications(session)
        } catch (_: Exception) {
            session.stop("无法申请前台通知权限")
        }
    }

    private fun requestNotifications(session: VpnSession) {
        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED &&
            !getPreferences(MODE_PRIVATE).getBoolean("askedNotifications", false)
        ) {
            getPreferences(MODE_PRIVATE).edit().putBoolean("askedNotifications", true).apply()
            requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), session.notificationCode)
        } else {
            launch(session)
        }
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        val session = VpnSession.active
        if (session != null && requestCode == session.notificationCode) {
            // Android permits a VPN foreground service with notifications restricted to Task Manager.
            launch(session)
        } else {
            super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        }
    }

    private fun launch(session: VpnSession) {
        try {
            val intent = Intent(this, AutoClashVpnService::class.java).putExtra("session", session.id)
            val service = if (Build.VERSION.SDK_INT >= 26) startForegroundService(intent) else startService(intent)
            if (service == null) session.stop("无法找到 VPN 前台服务")
        } catch (_: Exception) {
            session.stop("无法启动 VPN 前台服务")
        }
    }
}
