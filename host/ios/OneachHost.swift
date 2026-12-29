import Foundation
import ImageIO
import UIKit
import UniformTypeIdentifiers
import UserNotifications

/// OneachHost polls commands queued by the Go runtime and answers them. Go
/// never calls into Swift, so every call here is a plain poll from the main
/// thread, driven once per frame by OnixMetalView.
final class OneachHost: NSObject, UIDocumentPickerDelegate {
	static let shared = OneachHost()

	private static let kindPickImage: UInt64 = 1
	private static let kindPickFile: UInt64 = 2
	private static let kindSecretGet: UInt64 = 3
	private static let kindSecretSet: UInt64 = 4
	private static let kindSecretDelete: UInt64 = 5
	private static let kindOpenUpdate: UInt64 = 8
	private static let kindCopyText: UInt64 = 9
	private static let kindOpenWorkspace: UInt64 = 10
	private static let kindExportFile: UInt64 = 11
	private static let kindNotificationPermission: UInt64 = 13
	private static let kindOpenWebURL: UInt64 = 14

	private static let maxPickBytes = 16 * 1024 * 1024
	private static let keychainService = "oneach.secrets"
	private static let legacyService = "onecha.secrets"

	private weak var hostView: UIView?
	private let queue = DispatchQueue(label: "oneach.host.worker")
	private var handledSequence: UInt64 = 0
	private var pendingSequence: UInt64 = 0
	private var busy = false
	private var workspacePicker = false
	private var chatPick = false

	func attach(_ view: UIView) {
		hostView = view
	}

	/// Resolves a presenter late, because the view has no window yet when the
	/// runtime starts.
	private func presentingViewController() -> UIViewController? {
		var controller = hostView?.window?.rootViewController
		while let presented = controller?.presentedViewController {
			controller = presented
		}
		return controller
	}

	/// Polls one pending Go command and starts it. Called once per frame.
	func sync() {
		guard !busy else { return }
		let packed = UInt64(OnixHostCommand())
		let sequence = packed >> 8
		guard sequence != 0, sequence != handledSequence else { return }
		handledSequence = sequence
		pendingSequence = sequence
		switch packed & 0xff {
		case Self.kindOpenWorkspace, Self.kindExportFile:
			guard let presenter = presentingViewController(),
			      let data = Data(base64Encoded: Self.commandText()),
			      let path = String(data: data, encoding: .utf8) else {
				Self.complete(sequence, status: 1, text: "Cannot open Files")
				return
			}
			let url = URL(fileURLWithPath: path)
			let picker: UIDocumentPickerViewController
			if (packed & 0xff) == Self.kindExportFile {
				picker = UIDocumentPickerViewController(forExporting: [url], asCopy: true)
			} else {
				picker = UIDocumentPickerViewController(forOpeningContentTypes: [.folder])
				picker.directoryURL = url
			}
			workspacePicker = true
			busy = true
			picker.delegate = self
			presenter.present(picker, animated: true)
		case Self.kindPickImage:
			startPick(image: true)
		case Self.kindPickFile:
			startPick(image: false)
		case Self.kindSecretGet, Self.kindSecretSet, Self.kindSecretDelete:
			let kind = packed & 0xff
			let payload = Self.commandText()
			queue.async { [weak self] in
				self?.secret(sequence: sequence, kind: kind, payload: payload)
			}
		case Self.kindOpenWebURL:
			guard let url = URL(string: Self.commandText()),
			      let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https",
			      let host = url.host, !host.isEmpty else {
				Self.complete(sequence, status: 1, text: "Invalid web URL")
				return
			}
			UIApplication.shared.open(url) { opened in
				Self.complete(sequence, status: opened ? 0 : 1, text: opened ? "" : "Could not open the web URL")
			}
		case Self.kindOpenUpdate:
			guard let url = URL(string: Self.commandText()),
			      url.scheme == "https" || url.scheme == "itms-services" else {
				Self.complete(sequence, status: 1, text: "Invalid update URL")
				return
			}
			UIApplication.shared.open(url) { opened in
				Self.complete(sequence, status: opened ? 0 : 1, text: opened ? "" : "Could not open the update URL")
			}
		case Self.kindNotificationPermission:
			UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) { _, _ in }
			Self.complete(sequence, status: 0, text: "")
		case Self.kindCopyText:
			guard let data = Data(base64Encoded: Self.commandText()),
			      let text = String(data: data, encoding: .utf8) else {
				Self.complete(sequence, status: 1, text: "Invalid clipboard text")
				return
			}
			UIPasteboard.general.string = text
			Self.complete(sequence, status: 0, text: "")
		default:
			Self.complete(sequence, status: 1, text: "unknown host command")
		}
	}

	// MARK: - Bridge helpers

	private static func commandText() -> String {
		let length = OnixHostCommandText(nil, 0)
		guard length > 0 else { return "" }
		var buffer = [CChar](repeating: 0, count: Int(length) + 1)
		let written = buffer.withUnsafeMutableBufferPointer { pointer in
			OnixHostCommandText(pointer.baseAddress, Int32(length))
		}
		guard written >= 0 else { return "" }
		buffer[Int(written)] = 0
		return String(cString: buffer)
	}

	private static func complete(_ sequence: UInt64, status: Int32, text: String, data: Data = Data()) {
		if data.isEmpty {
			OnixHostComplete(sequence, status, text, nil, 0)
			return
		}
		data.withUnsafeBytes { raw in
			let base = raw.baseAddress?.assumingMemoryBound(to: CChar.self)
			OnixHostComplete(sequence, status, text, base, Int32(data.count))
		}
	}

	// MARK: - Picking

	private func startPick(image: Bool) {
		chatPick = Self.commandText() == "chat"
		guard let presenter = presentingViewController() else {
			Self.complete(pendingSequence, status: 1, text: "host view controller is unavailable")
			return
		}
		busy = true
		let types = image ? [UTType.image] : [UTType.item]
		let picker = UIDocumentPickerViewController(forOpeningContentTypes: types, asCopy: true)
		picker.allowsMultipleSelection = false
		picker.delegate = self
		presenter.present(picker, animated: true)
	}

	func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
		busy = false
		let sequence = pendingSequence
		if workspacePicker {
			workspacePicker = false
			Self.complete(sequence, status: 0, text: "")
			return
		}
		guard let url = urls.first else {
			Self.complete(sequence, status: 1, text: "cancelled")
			return
		}
		let forChat = chatPick
		queue.async {
			let scoped = url.startAccessingSecurityScopedResource()
			defer { if scoped { url.stopAccessingSecurityScopedResource() } }
			do {
				let data = try Data(contentsOf: url)
				guard data.count <= Self.maxPickBytes else {
					throw HostError.tooLarge
				}
				Self.complete(sequence, status: 0, text: url.lastPathComponent,
				              data: forChat ? Self.chatImage(data) : data)
			} catch {
				Self.complete(sequence, status: 1, text: String(describing: error))
			}
		}
	}

	// ImageIO also supports system-specific formats such as HEIC and camera RAW.
	private static func chatImage(_ data: Data) -> Data {
		guard let source = CGImageSourceCreateWithData(data as CFData, nil),
		      let identifier = CGImageSourceGetType(source),
		      let type = UTType(identifier as String), type.conforms(to: .image) else { return data }
		if [UTType.jpeg, .png, .gif, .webP].contains(type),
		   let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
		   let width = properties[kCGImagePropertyPixelWidth] as? Int,
		   let height = properties[kCGImagePropertyPixelHeight] as? Int,
		   height > 0, width <= 24_000_000 / height { return data }
		let options: [CFString: Any] = [
			kCGImageSourceCreateThumbnailFromImageAlways: true,
			kCGImageSourceCreateThumbnailWithTransform: true,
			kCGImageSourceThumbnailMaxPixelSize: 3072
		]
		guard let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else { return data }
		return UIImage(cgImage: image).pngData() ?? data
	}

	func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
		workspacePicker = false
		busy = false
		Self.complete(pendingSequence, status: 1, text: "cancelled")
	}

	// MARK: - Secrets

	private func secret(sequence: UInt64, kind: UInt64, payload: String) {
		var name = payload
		var value = ""
		if let split = payload.firstIndex(of: "\n") {
			name = String(payload[payload.startIndex..<split])
			value = String(payload[payload.index(after: split)...])
		}
		let legacyName = name.replacingOccurrences(of: "oneach.", with: "onecha.", options: .anchored)
		do {
			switch kind {
			case Self.kindSecretGet:
				let stored = try Keychain.read(service: Self.keychainService, account: name)
					?? Keychain.read(service: Self.legacyService, account: legacyName) ?? Data()
				Self.complete(sequence, status: 0, text: "secret", data: stored)
			case Self.kindSecretSet:
				try Keychain.write(service: Self.keychainService, account: name, data: Data(value.utf8))
				try? Keychain.delete(service: Self.legacyService, account: legacyName)
				Self.complete(sequence, status: 0, text: "stored")
			case Self.kindSecretDelete:
				try Keychain.delete(service: Self.legacyService, account: legacyName)
				try Keychain.delete(service: Self.keychainService, account: name)
				Self.complete(sequence, status: 0, text: "stored")
			default:
				Self.complete(sequence, status: 1, text: "unknown host command")
			}
		} catch {
			Self.complete(sequence, status: 1, text: String(describing: error))
		}
	}

	private enum HostError: Error {
		case tooLarge
	}
}

/// Minimal Keychain wrapper for the single API key secret.
enum Keychain {
	private static func baseQuery(service: String, account: String) -> [String: Any] {
		[
			kSecClass as String: kSecClassGenericPassword,
			kSecAttrService as String: service,
			kSecAttrAccount as String: account,
		]
	}

	static func read(service: String, account: String) throws -> Data? {
		var query = baseQuery(service: service, account: account)
		query[kSecReturnData as String] = true
		query[kSecMatchLimit as String] = kSecMatchLimitOne
		var item: CFTypeRef?
		let status = SecItemCopyMatching(query as CFDictionary, &item)
		switch status {
		case errSecSuccess:
			return item as? Data
		case errSecItemNotFound:
			return nil
		default:
			throw KeychainError.status(status)
		}
	}

	static func write(service: String, account: String, data: Data) throws {
		let query = baseQuery(service: service, account: account)
		let attributes: [String: Any] = [
			kSecValueData as String: data,
			kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
		]
		let update = SecItemUpdate(query as CFDictionary, attributes as CFDictionary)
		if update == errSecSuccess { return }
		if update != errSecItemNotFound { throw KeychainError.status(update) }
		var insert = query
		insert.merge(attributes) { _, new in new }
		let added = SecItemAdd(insert as CFDictionary, nil)
		guard added == errSecSuccess else { throw KeychainError.status(added) }
	}

	static func delete(service: String, account: String) throws {
		let status = SecItemDelete(baseQuery(service: service, account: account) as CFDictionary)
		guard status == errSecSuccess || status == errSecItemNotFound else {
			throw KeychainError.status(status)
		}
	}

	enum KeychainError: Error {
		case status(OSStatus)
	}
}
