package ru.itmonitor.app

import android.app.NotificationChannel
import android.content.Intent
import android.app.NotificationManager
import android.os.Build
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel

class MainActivity : FlutterActivity() {
    override fun configureFlutterEngine(engine: FlutterEngine) {
        super.configureFlutterEngine(engine)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            getSystemService(NotificationManager::class.java).createNotificationChannel(
                NotificationChannel("itmonitor_alerts", "Спорт ИТМО", NotificationManager.IMPORTANCE_HIGH)
            )
        }
        MethodChannel(engine.dartExecutor.binaryMessenger, "ru.itmonitor.app/widget")
            .setMethodCallHandler { call, result ->
                if (call.method == "monitor") {
                    val intent = Intent(this, ItmonitorService::class.java)
                    val directory = call.argument<String>("directory")
                    if (directory == null) {
                        stopService(intent)
                    } else {
                        val permission = android.Manifest.permission.POST_NOTIFICATIONS
                        val prefs = getSharedPreferences("itmonitor_monitor_ui", MODE_PRIVATE)
                        if (Build.VERSION.SDK_INT >= 33 && !prefs.getBoolean("asked", false) &&
                            checkSelfPermission(permission) != android.content.pm.PackageManager.PERMISSION_GRANTED
                        ) {
                            prefs.edit().putBoolean("asked", true).apply()
                            requestPermissions(arrayOf(permission), 101)
                        }
                        intent.putExtra("directory", directory)
                        if (Build.VERSION.SDK_INT >= 26) startForegroundService(intent) else startService(intent)
                    }
                    result.success(null)
                } else if (call.method != "snapshot") {
                    result.notImplemented()
                } else {
                    ItmonitorWidget.save(this, call.argument<String>("json").orEmpty(),
                        call.argument<String>("origin").orEmpty(), call.argument<String>("token").orEmpty())
                    ItmonitorWidget.renderAll(this)
                    result.success(null)
                }
            }
    }
}
