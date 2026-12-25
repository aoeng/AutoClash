package dev.autoclash.autoclash

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.security.MessageDigest
import java.util.concurrent.Executors
import java.util.zip.ZipFile

class UpdateFileProvider : FileProvider()

@Suppress("DEPRECATION")
internal class AndroidUpdates(private val activity: Activity, messenger: BinaryMessenger) {
    private val channel = MethodChannel(messenger, "autoclash/android_updates")
    private val worker = Executors.newSingleThreadExecutor()
    private val manager = activity.packageManager
    private val prefs = activity.getSharedPreferences("updates", Context.MODE_PRIVATE)
    private val directory = File(activity.cacheDir, "updates")
    private val flags = if (Build.VERSION.SDK_INT >= 28) PackageManager.GET_SIGNING_CERTIFICATES
        else PackageManager.GET_SIGNATURES
    private val current by lazy { manager.getPackageInfo(activity.packageName, flags) }

    init {
        channel.setMethodCallHandler { call, result ->
            worker.execute {
                val response = runCatching {
                    when (call.method) {
                        "info" -> info()
                        "settings" -> prefs.edit()
                            .putBoolean("automatic", call.argument<Boolean>("automatic") == true)
                            .putBoolean("previews", call.argument<Boolean>("previews") == true)
                            .commit()
                        "verify", "install" -> verify(call)
                        else -> null
                    }
                }
                activity.runOnUiThread {
                    if (worker.isShutdown) return@runOnUiThread
                    try {
                        when (val value = response.getOrThrow()) {
                            is File -> result.success(if (call.method == "install") install(value) else "ready")
                            null -> result.notImplemented()
                            else -> result.success(value)
                        }
                    } catch (_: Exception) {
                        result.error("update_failed", "Android update unavailable", null)
                    }
                }
            }
        }
    }

    fun close() {
        channel.setMethodCallHandler(null)
        worker.shutdownNow()
    }

    private fun PackageInfo.build(): Long =
        if (Build.VERSION.SDK_INT >= 28) longVersionCode else versionCode.toLong()

    private fun PackageInfo.signer() =
        if (Build.VERSION.SDK_INT >= 28) signingInfo?.apkContentsSigners?.singleOrNull()
        else signatures?.singleOrNull()

    private fun info(): Map<String, Any?> {
        directory.mkdirs()
        directory.listFiles()?.forEach { file ->
            val build = file.name.substringBefore('-').toLongOrNull()
            if (build != null && build <= current.build()) file.delete()
        }
        return mapOf(
            "version" to current.versionName,
            "build" to current.build(),
            "abis" to Build.SUPPORTED_ABIS.toList(),
            "automatic" to prefs.getBoolean("automatic", false),
            "previews" to prefs.getBoolean("previews", false),
            "directory" to directory.absolutePath,
        )
    }

    // Only trust an actual signed upgrade of this app, even if the feed is compromised.
    private fun verify(call: MethodCall): Any {
        val build = call.argument<Number>("build")!!.toLong()
        val digest = call.argument<String>("sha256")!!
        val abi = call.argument<String>("abi")!!
        require(build > current.build() && digest.matches(Regex("[0-9a-f]{64}")))
        require(abi in Build.SUPPORTED_ABIS && abi in setOf("arm64-v8a", "armeabi-v7a", "x86_64"))
        val file = File(directory, "$build-$digest.apk")
        val valid = runCatching {
            val size = call.argument<Number>("size")!!.toLong()
            require(size in 1L..134217728L && file.length() == size)
            val hash = MessageDigest.getInstance("SHA-256")
            file.inputStream().use { stream ->
                val buffer = ByteArray(65536)
                while (true) {
                    val count = stream.read(buffer)
                    if (count < 0) break
                    hash.update(buffer, 0, count)
                }
            }
            require(hash.digest().joinToString("") { "%02x".format(it) } == digest)
            val apk = requireNotNull(manager.getPackageArchiveInfo(file.absolutePath, flags))
            require(apk.packageName == activity.packageName && apk.build() == build)
            require(apk.versionName == call.argument<String>("version"))
            require(apk.signer() == requireNotNull(current.signer()))
            ZipFile(file).use { zip ->
                for (lib in listOf("libapp.so", "libflutter.so", "libgojni.so")) {
                    require(zip.getEntry("lib/$abi/$lib") != null)
                }
                require(zip.entries().asSequence().none {
                    it.name.startsWith("lib/") && !it.isDirectory && !it.name.startsWith("lib/$abi/")
                })
            }
        }.isSuccess
        if (valid) return file
        file.delete()
        return "invalid"
    }

    private fun install(file: File): String {
        if (activity.isFinishing || activity.isDestroyed || !activity.hasWindowFocus()) return "retry"
        if (Build.VERSION.SDK_INT >= 26 && !manager.canRequestPackageInstalls()) {
            activity.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                Uri.parse("package:${activity.packageName}")))
            return "permission"
        }
        val uri = FileProvider.getUriForFile(activity, "${activity.packageName}.updates", file)
        activity.startActivity(Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, "application/vnd.android.package-archive")
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        })
        return "opened"
    }
}
