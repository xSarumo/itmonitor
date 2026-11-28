import Foundation
import SwiftUI
import WidgetKit

struct ItmonitorSnapshot: Codable {
    var title = "Нет активных подписок"
    var detail = "Выберите занятие в приложении"
    var phase = "idle"
    var count = 0
    var checked = ""
    var demo = false

    static func decode(_ data: Data) -> ItmonitorSnapshot? {
        try? JSONDecoder().decode(ItmonitorSnapshot.self, from: data)
    }

    var label: String {
        switch phase {
        case "watching": return "Ищем место"
        case "found": return "Есть место"
        case "asking": return "Ждём ответа"
        case "error": return "Ошибка проверки"
        default: return "Нет подписок"
        }
    }
    var checkTime: Date? { ISO8601DateFormatter().date(from: checked) }
}

struct ItmonitorEntry: TimelineEntry {
    var date = Date()
    var snapshot = ItmonitorSnapshot()
}

final class RejectRedirects: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    func urlSession(_ session: URLSession, task: URLSessionTask,
        willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
        completionHandler: @escaping (URLRequest?) -> Void) { completionHandler(nil) }
}

struct ItmonitorProvider: TimelineProvider {
    private var prefs: UserDefaults? {
        guard let group = Bundle.main.object(forInfoDictionaryKey:"ItmonitorAppGroup") as? String else { return nil }
        return UserDefaults(suiteName:group)
    }

    private var config: [String: String] {
        (prefs?.dictionary(forKey:"itmonitor.widget") as? [String: String]) ?? [:]
    }

    private func saved(_ settings: [String: String]) -> ItmonitorSnapshot {
        guard let raw = settings["json"]?.data(using:.utf8) else { return ItmonitorSnapshot() }
        return ItmonitorSnapshot.decode(raw) ?? ItmonitorSnapshot()
    }

    func placeholder(in context: Context) -> ItmonitorEntry {
        ItmonitorEntry(snapshot: ItmonitorSnapshot(
            title:"Волейбол", detail:"18:00 · Игровой зал", phase:"watching", count:2,
            checked: ISO8601DateFormatter().string(from: Date())
        ))
    }

    func getSnapshot(in context: Context, completion: @escaping (ItmonitorEntry) -> Void) {
        completion(context.isPreview ? placeholder(in: context) : ItmonitorEntry(snapshot:saved(config)))
    }

    func getTimeline(in context: Context, completion: @escaping (Timeline<ItmonitorEntry>) -> Void) {
        let settings = config
        let fallback = saved(settings)
        func finish(_ snapshot: ItmonitorSnapshot) {
            completion(Timeline(entries:[ItmonitorEntry(snapshot:snapshot)],
                policy:.after(Date().addingTimeInterval(20 * 60))))
        }

        guard let origin = settings["origin"], let token = settings["token"], !token.isEmpty,
              let start = URL(string:origin), start.scheme == "https", start.host != nil,
              let url = URL(string:"/api/widget",relativeTo:start)?.absoluteURL else {
            finish(fallback); return
        }
        var req = URLRequest(url:url,cachePolicy:.reloadIgnoringLocalCacheData,timeoutInterval:5)
        req.setValue("Bearer " + token,forHTTPHeaderField:"Authorization")
        let session = URLSession(configuration:.ephemeral,delegate:RejectRedirects(),delegateQueue:nil)
        session.dataTask(with:req) { data,response,_ in
            defer { session.finishTasksAndInvalidate() }
            let latest = config
            guard latest["origin"] == origin, latest["token"] == token else {
                finish(saved(latest)); return
            }
            guard (response as? HTTPURLResponse)?.statusCode == 200, let data, data.count < 8192,
                  let snapshot = ItmonitorSnapshot.decode(data) else { finish(fallback); return }
            finish(snapshot)
        }.resume()
    }
}

enum ItmonitorWidgetStyle {
    case lesson, status, count

    var kind: String {
        switch self {
        case .lesson: return "ItmonitorWidget"
        case .status: return "ItmonitorStatusWidget"
        case .count: return "ItmonitorCountWidget"
        }
    }

    var name: String {
        switch self {
        case .lesson: return "Занятие"
        case .status: return "Статус"
        case .count: return "Подписки"
        }
    }

    var summary: String {
        switch self {
        case .lesson: return "Занятие, время и статус мониторинга."
        case .status: return "Свободное место, ход поиска или ожидание ответа."
        case .count: return "Количество активных подписок и время проверки."
        }
    }
}

struct ItmonitorWidgetView: View {
    let entry: ItmonitorEntry
    let style: ItmonitorWidgetStyle
    private let accent = Color(red: 1, green: 0.73, blue: 0.76)

    var background: some View {
        ZStack {
            LinearGradient(colors:[Color(red:0.08,green:0.15,blue:0.30),
                Color(red:0.14,green:0.28,blue:0.73)],startPoint:.topLeading,endPoint:.bottomTrailing)
            ForEach(0..<5) { i in
                Capsule().stroke(Color.white.opacity(0.15),lineWidth:1.3)
                    .frame(width:CGFloat(200-i*18),height:CGFloat(110-i*11))
                    .rotationEffect(.degrees(-32)).offset(x:85,y:-42)
            }
        }
    }

    var body: some View {
        let content = VStack(alignment: .leading, spacing: 6) {
            widgetContent
        }
        .foregroundColor(.white)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)

        if #available(iOSApplicationExtension 17.0, *) {
            content.containerBackground(for: .widget) { background }
        } else {
            content.padding(14).background(background)
        }
    }

    @ViewBuilder
    private var widgetContent: some View {
        let snapshot = entry.snapshot
        switch style {
        case .lesson:
            Label(snapshot.label.uppercased(),systemImage:"scope")
                .font(.system(size:10,weight:.heavy)).tracking(0.7)
                .foregroundColor(accent).lineLimit(1)
            Text(snapshot.title).font(.system(size:21,weight:.heavy)).lineLimit(2)
            Text(snapshot.detail).font(.caption2).foregroundColor(.white.opacity(0.85)).lineLimit(1)
            Spacer(minLength:1)
            HStack(spacing:4) {
                Text("\(snapshot.count) активных")
                if let checked = snapshot.checkTime {
                    Text("·"); Text(checked,style:.time)
                }
            }.font(.caption2).foregroundColor(.white.opacity(0.85)).lineLimit(1)
        case .status:
            Text("Статус поиска").font(.caption.weight(.semibold)).foregroundColor(accent)
            Text(snapshot.label).font(.headline.weight(.heavy)).lineLimit(2)
            Text(snapshot.count > 0 ? snapshot.title : "Выберите занятие")
                .font(.caption2).foregroundColor(.white.opacity(0.85)).lineLimit(1)
        case .count:
            Text("Активные подписки").font(.caption.weight(.semibold)).foregroundColor(accent)
            Text(snapshot.count.formatted()).font(.system(size: 36, weight: .heavy))
            if let checked = snapshot.checkTime {
                Text(checked.formatted(.dateTime.day().month(.twoDigits).hour().minute()))
                    .font(.caption2).foregroundColor(.white.opacity(0.85)).lineLimit(1)
            } else {
                Text("Проверок пока нет").font(.caption2).foregroundColor(.white.opacity(0.85))
            }
        }
    }
}

struct ItmonitorWidget: Widget {
    let style: ItmonitorWidgetStyle

    var body: some WidgetConfiguration {
        StaticConfiguration(kind: style.kind, provider: ItmonitorProvider()) { entry in
            ItmonitorWidgetView(entry: entry, style: style)
        }
        .configurationDisplayName(Text(style.name))
        .description(Text(style.summary))
        .supportedFamilies(style == .lesson ? [.systemSmall, .systemMedium] : [.systemSmall])
    }
}

@main
struct ItmonitorWidgets: WidgetBundle {
    var body: some Widget {
        ItmonitorWidget(style: .lesson)
        ItmonitorWidget(style: .status)
        ItmonitorWidget(style: .count)
    }
}
