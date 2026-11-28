import BackgroundTasks
import UserNotifications
import Flutter
import UIKit
import WidgetKit

@main
@objc class AppDelegate: FlutterAppDelegate {
    private let refreshID = (Bundle.main.bundleIdentifier ?? "") + ".refresh"
    private let directoryKey = "itmonitor.phone.directory"

    private func scheduleRefresh() {
        let request = BGAppRefreshTaskRequest(identifier: refreshID)
        request.earliestBeginDate = Date(timeIntervalSinceNow: 15 * 60)
        try? BGTaskScheduler.shared.submit(request)
    }

    private func refresh(_ task: BGAppRefreshTask) {
        let queue = DispatchQueue(label: "itmonitor.background.refresh")
        var completed = false
        task.expirationHandler = {
            DispatchQueue.main.async {
                if !completed { completed = true; task.setTaskCompleted(success: false) }
            }
        }
        guard let dir = UserDefaults.standard.string(forKey: directoryKey) else {
            task.setTaskCompleted(success: true)
            return
        }
        scheduleRefresh()
        queue.async {
            let output = Self.tick(dir)
            DispatchQueue.main.async {
                if completed { return }
                completed = true
                let active = (output?["widget"] as? [String: Any])?["count"] as? Int
                if active == 0 {
                    UserDefaults.standard.removeObject(forKey: self.directoryKey)
                    BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: self.refreshID)
                }
                if let watches = output?["watches"] as? [[String: Any]] {
                    Self.notify(watches)
                }
                task.setTaskCompleted(success: output != nil)
            }
        }
    }

    private static func tick(_ dir: String) -> [String: Any]? {
        guard let data = try? JSONSerialization.data(withJSONObject: [
            "op": "phone-tick", "mode": "phone", "directory": dir
        ]) else { return nil }
        var bytes = Array(data)
        return bytes.withUnsafeMutableBytes { buffer in
            guard let pointer = buffer.baseAddress?.assumingMemoryBound(to: CChar.self),
                  let reply = ItmonitorCall(pointer, Int32(buffer.count)) else { return nil }
            defer { ItmonitorFree(UnsafeMutableRawPointer(reply)) }
            let payload = Data(bytes: reply, count: strlen(reply))
            let envelope = (try? JSONSerialization.jsonObject(with: payload)) as? [String: Any]
            return envelope?["data"] as? [String: Any]
        }
    }

    private static func notify(_ watches: [[String: Any]]) {
        for watch in watches {
            guard let phase = watch["phase"] as? String, ["found", "asking"].contains(phase),
                  let id = watch["id"] as? String, let cycle = watch["cycle"] as? Int,
                  let lesson = watch["lesson"] as? [String: Any],
                  let name = lesson["name"] as? String else { continue }
            let event = "\(cycle)/\(phase)"
            let key = "itmonitor.alert.\(id)"
            if UserDefaults.standard.string(forKey: key) == event { continue }
            let content = UNMutableNotificationContent()
            content.title = phase == "found" ? "Появилось место" : "Удалось записаться?"
            content.body = name
            content.sound = .default
            UNUserNotificationCenter.current().add(
                UNNotificationRequest(identifier: "\(id)/\(event)", content: content, trigger: nil)
            ) { error in
                if error == nil { UserDefaults.standard.set(event, forKey: key) }
            }
        }
    }

    override func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
    ) -> Bool {
        BGTaskScheduler.shared.register(forTaskWithIdentifier: refreshID, using: .main) { task in
            if let task = task as? BGAppRefreshTask { self.refresh(task) }
            else { task.setTaskCompleted(success: false) }
        }
        GeneratedPluginRegistrant.register(with: self)
        if let controller = window?.rootViewController as? FlutterViewController {
            let bridge = FlutterMethodChannel(
                name: "ru.itmonitor.app/widget", binaryMessenger: controller.binaryMessenger)
            bridge.setMethodCallHandler { call, result in
                if call.method == "monitor" {
                    let directory = (call.arguments as? [String: String])?["directory"]
                    let previous = UserDefaults.standard.string(forKey: self.directoryKey)
                    if let directory = directory, directory != previous {
                        UserDefaults.standard.set(directory, forKey: self.directoryKey)
                        self.scheduleRefresh()
                        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) { _, _ in }
                    } else if directory == nil, previous != nil {
                        UserDefaults.standard.removeObject(forKey: self.directoryKey)
                        BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: self.refreshID)
                    }
                    result(nil)
                    return
                }
                guard call.method == "snapshot", let args = call.arguments as? [String: String] else {
                    result(FlutterMethodNotImplemented)
                    return
                }
                guard let group = Bundle.main.object(forInfoDictionaryKey: "ItmonitorAppGroup") as? String,
                      let prefs = UserDefaults(suiteName: group) else {
                    result(FlutterError(code: "app_group", message: "App Group", details: nil))
                    return
                }
                let previous = prefs.dictionary(forKey: "itmonitor.widget") as? [String: String]
                prefs.set(args, forKey: "itmonitor.widget")
                let old = Self.widgetContent(previous?["json"])
                let next = Self.widgetContent(args["json"])
                if old != next || previous?["origin"] != args["origin"] {
                    WidgetCenter.shared.reloadAllTimelines()
                }
                result(nil)
            }
        }
        return super.application(application, didFinishLaunchingWithOptions: launchOptions)
    }

    private static func widgetContent(_ json: String?) -> [String: String] {
        guard let raw = json?.data(using: .utf8),
              let object = (try? JSONSerialization.jsonObject(with: raw)) as? [String: Any] else { return [:] }
        return object.filter { $0.key != "checked" }.mapValues { String(describing: $0) }
    }
}
