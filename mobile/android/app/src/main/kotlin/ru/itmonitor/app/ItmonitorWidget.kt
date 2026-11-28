package ru.itmonitor.app

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.widget.RemoteViews
import org.json.JSONObject
import java.net.URL
import java.text.SimpleDateFormat
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.atomic.AtomicBoolean
import javax.net.ssl.HttpsURLConnection
import kotlin.concurrent.thread

class ItmonitorStatusWidget : ItmonitorWidget()
class ItmonitorCountWidget : ItmonitorWidget()

open class ItmonitorWidget : AppWidgetProvider() {
    override fun onUpdate(context: Context, manager: AppWidgetManager, ids: IntArray) {
        renderAll(context)
        if (!refreshing.compareAndSet(false, true)) return
        val pending = goAsync()
        thread {
            try {
                val prefs = prefs(context)
                val origin = prefs.getString("origin", "").orEmpty()
                val token = prefs.getString("token", "").orEmpty()
                if (origin.startsWith("https://") && token.isNotEmpty()) {
                    val conn = URL(origin.trimEnd('/') + "/api/widget").openConnection() as HttpsURLConnection
                    try {
                        conn.instanceFollowRedirects = false
                        conn.connectTimeout = 2200
                        conn.readTimeout = 2200
                        conn.setRequestProperty("Authorization", "Bearer $token")
                        if (conn.responseCode == 200) {
                            val json = conn.inputStream.bufferedReader().use { reader ->
                                val buffer = CharArray(8192)
                                val size = reader.read(buffer)
                                if (size > 0) JSONObject(String(buffer, 0, size)) else null
                            }
                            synchronized(ItmonitorWidget::class.java) {
                                if (json != null && prefs.getString("origin", "") == origin &&
                                    prefs.getString("token", "") == token) {
                                    prefs.edit().putString("json", json.toString()).apply()
                                }
                            }
                        }
                    } finally { conn.disconnect() }
                }
            } catch (_: Exception) {
                // Keep the last known snapshot when the phone is offline.
            } finally {
                refreshing.set(false)
                try { renderAll(context) } finally { pending.finish() }
            }
        }
    }

    companion object {
        private val refreshing = AtomicBoolean()

        private fun prefs(context: Context): SharedPreferences =
            context.getSharedPreferences("itmonitor_widget", Context.MODE_PRIVATE)

        fun save(context: Context, json: String, origin: String, token: String) {
            synchronized(ItmonitorWidget::class.java) {
                prefs(context).edit().putString("json", json).putString("origin", origin)
                    .putString("token", token).apply()
            }
        }

        fun renderAll(context: Context) {
            val manager = AppWidgetManager.getInstance(context)
            val snapshot = try { JSONObject(prefs(context).getString("json", "{}").orEmpty()) }
                catch (_: Exception) { JSONObject() }
            val phase = when (snapshot.optString("phase")) {
                "watching" -> "Ищем место"
                "found" -> "Есть место"
                "asking" -> "Ждём ответа"
                "error" -> "Ошибка проверки"
                else -> "Нет подписок"
            }
            val checked = try {
                val parser = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.ROOT)
                parser.timeZone = TimeZone.getTimeZone("UTC")
                val time = parser.parse(snapshot.optString("checked"))
                if (time == null) "" else SimpleDateFormat("dd.MM HH:mm", Locale.getDefault()).format(time)
            } catch (_: Exception) { "" }
            val open = PendingIntent.getActivity(context, 0,
                Intent(context, MainActivity::class.java)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            val title = snapshot.optString("title", "Нет активных подписок")
            val count = snapshot.optInt("count")
            val lastCheck = checked.ifEmpty { "Проверок пока нет" }

            val lessonViews = RemoteViews(context.packageName, R.layout.itmonitor_widget)
            lessonViews.setTextViewText(R.id.itmonitor_status, phase.uppercase())
            lessonViews.setTextViewText(R.id.itmonitor_title, title)
            lessonViews.setTextViewText(R.id.itmonitor_detail, snapshot.optString("detail", "Откройте приложение"))
            lessonViews.setTextViewText(R.id.itmonitor_footer, "$count активных · $lastCheck")
            lessonViews.setOnClickPendingIntent(R.id.itmonitor_root, open)
            manager.updateAppWidget(ComponentName(context, ItmonitorWidget::class.java), lessonViews)

            val statusViews = RemoteViews(context.packageName, R.layout.itmonitor_status_widget)
            statusViews.setTextViewText(R.id.itmonitor_title, phase)
            statusViews.setTextViewText(R.id.itmonitor_detail, if (count > 0) title else "Выберите занятие")
            statusViews.setOnClickPendingIntent(R.id.itmonitor_root, open)
            manager.updateAppWidget(ComponentName(context, ItmonitorStatusWidget::class.java), statusViews)

            val countViews = RemoteViews(context.packageName, R.layout.itmonitor_count_widget)
            countViews.setTextViewText(R.id.itmonitor_title, count.toString())
            countViews.setTextViewText(R.id.itmonitor_detail, lastCheck)
            countViews.setOnClickPendingIntent(R.id.itmonitor_root, open)
            manager.updateAppWidget(ComponentName(context, ItmonitorCountWidget::class.java), countViews)
        }
    }
}
