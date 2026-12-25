import UIKit
import UserNotifications

@main
final class OneachApp: UIResponder, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    var window: UIWindow?
    private weak var surface: OnixMetalView?
    private var replyTask: UIBackgroundTaskIdentifier = .invalid
    private var replyToken: UInt64 = 0

    private func syncTimeZone() {
        let zone = TimeZone.autoupdatingCurrent
        OnixHostSetTimeZone(zone.identifier, Int32(zone.secondsFromGMT()))
    }

    func applicationDidBecomeActive(_ application: UIApplication) {
        syncTimeZone()
        OnixHostDidEnterForeground()
        OnixHostSetBackground(0)
        endReplyTask(replyToken)
        surface?.setActive(true)
    }

    func applicationWillResignActive(_ application: UIApplication) {
        surface?.setActive(false)
        let token = OnixHostSetBackground(1)
        guard token != 0 else { return }
        replyToken = token
        replyTask = application.beginBackgroundTask(withName: "Finish replies") { [weak self] in
            self?.endReplyTask(token)
        }
        guard replyTask != .invalid else { return }
        DispatchQueue.global(qos: .utility).async { [weak self] in
            let delivery = DispatchGroup()
            while let pointer = OnixHostNextReply(token) {
                let id = String(cString: pointer)
                free(pointer)
                let content = UNMutableNotificationContent()
                content.title = "Oneach"
                content.body = Locale.preferredLanguages.first?.hasPrefix("zh") == true
                    ? "回复已完成，点击查看。" : "Your reply is ready. Tap to view it."
                content.sound = .default
                content.userInfo = ["reply": id]
                let request = UNNotificationRequest(identifier: "reply." + id, content: content, trigger: nil)
                delivery.enter()
                UNUserNotificationCenter.current().add(request) { _ in delivery.leave() }
            }
            // Keep the background grant until the system accepts the last request.
            delivery.notify(queue: .main) { [weak self] in
                self?.endReplyTask(token)
            }
        }
    }

    private func endReplyTask(_ token: UInt64) {
        guard token == replyToken, replyTask != .invalid else { return }
        UIApplication.shared.endBackgroundTask(replyTask)
        replyTask = .invalid
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        guard response.actionIdentifier == UNNotificationDefaultActionIdentifier,
              let id = response.notification.request.content.userInfo["reply"] as? String else {
            completionHandler()
            return
        }
        DispatchQueue.main.async {
            OnixHostOpenReply(id)
            completionHandler()
        }
    }

    func applicationSignificantTimeChange(_ application: UIApplication) {
        syncTimeZone()
    }

    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
    ) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        syncTimeZone()
        let window = UIWindow(frame: UIScreen.main.bounds)
        let controller = UIViewController()
        controller.view.backgroundColor = .systemBackground
        let surface = OnixMetalView(frame: .zero)
        self.surface = surface
        surface.translatesAutoresizingMaskIntoConstraints = false
        controller.view.addSubview(surface)
        let safeArea = controller.view.safeAreaLayoutGuide
        NSLayoutConstraint.activate([
            surface.topAnchor.constraint(equalTo: safeArea.topAnchor),
            surface.bottomAnchor.constraint(equalTo: safeArea.bottomAnchor),
            surface.leadingAnchor.constraint(equalTo: safeArea.leadingAnchor),
            surface.trailingAnchor.constraint(equalTo: safeArea.trailingAnchor),
        ])
        window.rootViewController = controller
        self.window = window
        window.makeKeyAndVisible()
        return true
    }
}
