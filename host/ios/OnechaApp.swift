import UIKit

@main
final class OnechaApp: UIResponder, UIApplicationDelegate {
    var window: UIWindow?

    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
    ) -> Bool {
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
