package ru.itmonitor.app

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.os.Build
import android.os.IBinder
import org.json.JSONObject
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

class ItmonitorService : Service() {
    companion object {
        init { System.loadLibrary("itmonitor") }
    }
    private val runner = Executors.newSingleThreadScheduledExecutor()
    private var started = false
    private external fun callGo(input: ByteArray): ByteArray?
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (started) return START_REDELIVER_INTENT
        val directory = intent?.getStringExtra("directory") ?: return START_NOT_STICKY
        started = true
        val manager = getSystemService(NotificationManager::class.java)
        if (Build.VERSION.SDK_INT >= 26) {
            manager.createNotificationChannel(NotificationChannel(
                "itmonitor_monitor", "Фоновое отслеживание", NotificationManager.IMPORTANCE_LOW
            ))
        }
        startForeground(4100, notification("itmonitor_monitor", "Идёт отслеживание", true))
        val request = JSONObject().put("op", "phone-tick").put("mode", "phone")
            .put("directory", directory).toString().encodeToByteArray()
        runner.scheduleWithFixedDelay({ check(request, manager) }, 0, 3, TimeUnit.SECONDS)
        return START_REDELIVER_INTENT
    }

    private fun check(request: ByteArray, manager: NotificationManager) {
        try {
            val reply = callGo(request) ?: error("Ядро не ответило")
            val data = JSONObject(reply.decodeToString()).getJSONObject("data")
            if (runner.isShutdown) return
            val widget = data.getJSONObject("widget")
            ItmonitorWidget.save(this, widget.toString(), "", "")
            ItmonitorWidget.renderAll(this)
            if (widget.optInt("count") == 0) {
                stopSelf()
                return
            }
            val status = if (widget.optString("phase") == "error") "Ошибка проверки. Повторим."
                         else "Идёт отслеживание"
            manager.notify(4100, notification("itmonitor_monitor", status, true))
            if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(
                    android.Manifest.permission.POST_NOTIFICATIONS
                ) != android.content.pm.PackageManager.PERMISSION_GRANTED) return
            val prefs = getSharedPreferences("itmonitor_monitor_alerts", MODE_PRIVATE)
            val watches = data.getJSONArray("watches")
            for (index in 0 until watches.length()) {
                val watch = watches.getJSONObject(index)
                val phase = watch.getString("phase")
                if (phase != "found" && phase != "asking") continue
                val id = watch.getString("id")
                val event = "${watch.getInt("cycle")}/$phase"
                if (prefs.getString(id, null) == event) continue
                val name = watch.getJSONObject("lesson").getString("name")
                val text = if (phase == "found") "Появилось место" else "Удалось записаться?"
                manager.notify(id, 4101, notification("itmonitor_alerts", "$text · $name", false))
                prefs.edit().putString(id, event).apply()
            }
        } catch (_: Exception) {
            if (!runner.isShutdown) manager.notify(4100,
                notification("itmonitor_monitor", "Ошибка проверки. Повторим.", true))
        }
    }

    private fun notification(channel: String, text: String, ongoing: Boolean): Notification {
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
        val builder = if (Build.VERSION.SDK_INT >= 26) Notification.Builder(this, channel)
                      else Notification.Builder(this)
        return builder.setSmallIcon(android.R.drawable.ic_popup_sync)
            .setContentTitle("itmonitor").setContentText(text).setContentIntent(open)
            .setOnlyAlertOnce(ongoing).setOngoing(ongoing).setAutoCancel(!ongoing).build()
    }

    override fun onDestroy() {
        runner.shutdownNow()
        stopForeground(STOP_FOREGROUND_REMOVE)
        super.onDestroy()
    }
}
