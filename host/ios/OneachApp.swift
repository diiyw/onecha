import UIKit

@main
final class OneachApp: UIResponder, UIApplicationDelegate {
    var window: UIWindow?

    private func syncTimeZone() {
        let zone = TimeZone.autoupdatingCurrent
        OnixHostSetTimeZone(zone.identifier, Int32(zone.secondsFromGMT()))
    }

    func applicationDidBecomeActive(_ application: UIApplication) {
        syncTimeZone()
    }

    func applicationSignificantTimeChange(_ application: UIApplication) {
        syncTimeZone()
    }

    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
    ) -> Bool {
        syncTimeZone()
        let window = UIWindow(frame: UIScreen.main.bounds)
        let controller = UIViewController()
        controller.view.backgroundColor = .systemBackground
        let surface = OnixMetalView(frame: .zero)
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
