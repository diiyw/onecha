import Metal
import QuartzCore
import UIKit

private final class KeyboardTextView: UITextView {
    override func point(inside point: CGPoint, with event: UIEvent?) -> Bool {
        false
    }
}

final class OnixMetalView: UIView, UITextViewDelegate {
    override class var layerClass: AnyClass { CAMetalLayer.self }

    private var displayLink: CADisplayLink?
    private var started = false
    private var reportedForeground = false
    private var surfaceInstalled = false
    private let textView = KeyboardTextView()
    private var textEditInteraction: UIInteraction?
    private var textInputConfig = UInt64.max
    private var syncingTextSelection = false
    private var imageGesture = false

    private var metalLayer: CAMetalLayer {
        layer as! CAMetalLayer
    }

    override init(frame: CGRect) {
        super.init(frame: frame)
        configure()
    }

    required init?(coder: NSCoder) {
        super.init(coder: coder)
        configure()
    }

    deinit {
        displayLink?.invalidate()
        if surfaceInstalled {
            OnixClearMetalLayer()
        }
    }

    private func configure() {
        isMultipleTouchEnabled = true
        metalLayer.device = MTLCreateSystemDefaultDevice()
        metalLayer.pixelFormat = .bgra8Unorm
        metalLayer.framebufferOnly = true
        let link = CADisplayLink(target: self, selector: #selector(drawFrame))
        link.add(to: .main, forMode: .common)
        displayLink = link
        textView.delegate = self
        textView.textColor = .clear
        textView.tintColor = .clear
        textView.backgroundColor = .clear
        textView.autocorrectionType = .no
        textView.autocapitalizationType = .none
        textView.spellCheckingType = .no
        addSubview(textView)
        let longPress = UILongPressGestureRecognizer(target: self, action: #selector(showTextEditMenu(_:)))
        addGestureRecognizer(longPress)
        if #available(iOS 16.0, *) {
            let menu = UIEditMenuInteraction(delegate: nil)
            textView.addInteraction(menu)
            textEditInteraction = menu
        }
        OnechaHost.shared.attach(self)
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        textView.frame = bounds
        let scale = window?.screen.scale ?? UIScreen.main.scale
        contentScaleFactor = scale
        metalLayer.contentsScale = scale
        let width = max(Int(bounds.width * scale), 1)
        let height = max(Int(bounds.height * scale), 1)
        metalLayer.drawableSize = CGSize(width: width, height: height)
        OnixSetDevicePixelRatio(Float(scale))

        if !surfaceInstalled {
            let pointer = UInt(bitPattern: Unmanaged.passUnretained(metalLayer).toOpaque())
            OnixSetMetalLayer(pointer, Int32(width), Int32(height))
            surfaceInstalled = true
        }
        if !started {
            OnixStart(Int32(width), Int32(height))
            started = true
        } else {
            OnixResize(Int32(width), Int32(height))
        }
    }

    @objc private func drawFrame() {
        guard started, surfaceInstalled, let window else { return }
        if !reportedForeground {
            let active = window.windowScene.map { $0.activationState == .foregroundActive }
                ?? (UIApplication.shared.applicationState == .active)
            if active {
                reportedForeground = true
                OnixHostDidEnterForeground()
            }
        }
        OnixUpdate()
        syncTextInput()
        OnechaHost.shared.sync()
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        if imageTouch(event, began: true) { return }
        dispatch(touches, OnixTouchStart)
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        if imageTouch(event) { return }
        dispatch(touches, OnixTouchMove)
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
        if imageTouch(event) { return }
        dispatch(touches, OnixTouchEnd)
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
        if imageGesture {
            _ = OnixHostImageTouch(0, -1, 0, 0, 0, 0)
            imageGesture = false
            return
        }
        dispatch(touches, OnixTouchEnd)
    }

    private func imageTouch(_ event: UIEvent?, began: Bool = false) -> Bool {
        guard imageGesture || began else { return false }
        let active = (event?.touches(for: self) ?? []).filter {
            $0.phase != .ended && $0.phase != .cancelled
        }
        if !imageGesture && !active.allSatisfy({ $0.phase == .began }) { return false }
        let points = active.prefix(2).map { $0.location(in: self) }
        let a = points.first ?? .zero
        let b = points.last ?? .zero
        let captured = OnixHostImageTouch(imageGesture ? 0 : 1, Int32(active.count),
                                          Float(a.x), Float(a.y), Float(b.x), Float(b.y)) != 0
        let handled = imageGesture || captured
        imageGesture = handled && !active.isEmpty
        return handled
    }

    private func dispatch(_ touches: Set<UITouch>, _ callback: (Float, Float) -> Void) {
        guard let touch = touches.first else { return }
        let point = touch.location(in: self)
        callback(Float(point.x), Float(point.y))
    }

    private func syncTextInput() {
        let config = UInt64(OnixTextInputConfig())
        let active = config & 1 != 0
        if config != textInputConfig {
            dismissTextEditMenu()
            textInputConfig = config
            syncingTextSelection = true
            defer { syncingTextSelection = false }
            if active {
                textView.isSecureTextEntry = OnixHostTextEditFlags() & 2 != 0
                textView.text = initialTextInputValue()
                let kind = (config >> 2) & 3
                textView.keyboardType = kind == 1 ? .decimalPad : (kind == 2 ? .numbersAndPunctuation : .default)
                textView.returnKeyType = config & 2 != 0 ? .default : .done
                if textView.isFirstResponder {
                    textView.reloadInputViews()
                } else {
                    textView.becomeFirstResponder()
                }
            } else {
                textView.resignFirstResponder()
            }
        }
        guard active, textView.markedTextRange == nil else { return }
        let start = utf16Offset(in: textView.text ?? "", codePoints: Int(OnixTextInputSelectionStart()))
        let end = utf16Offset(in: textView.text ?? "", codePoints: Int(OnixTextInputSelectionEnd()))
        let range = NSRange(location: min(start, end), length: abs(end - start))
        if textView.selectedRange != range {
            let wasSyncing = syncingTextSelection
            syncingTextSelection = true
            textView.selectedRange = range
            syncingTextSelection = wasSyncing
        }
    }

    override func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
        if gestureRecognizer is UILongPressGestureRecognizer {
            return textInputConfig & 1 != 0 && OnixHostTextEditFlags() & 1 != 0
        }
        return super.gestureRecognizerShouldBegin(gestureRecognizer)
    }

    @objc private func showTextEditMenu(_ gesture: UILongPressGestureRecognizer) {
        guard gesture.state == .began, textView.becomeFirstResponder() else { return }
        if textView.markedTextRange == nil {
            let length = Int(OnixHostTextEditValue(nil, 0))
            var buffer = [UInt16](repeating: 0, count: length)
            let count = buffer.withUnsafeMutableBufferPointer {
                Int(OnixHostTextEditValue($0.baseAddress, Int32($0.count)))
            }
            let value = String(decoding: buffer.prefix(count), as: UTF16.self)
            if textView.text != value {
                syncingTextSelection = true
                textView.text = value
                syncTextInput()
                syncingTextSelection = false
            }
        }
        if !textView.isSecureTextEntry, let selection = textView.selectedTextRange, selection.isEmpty {
            let position = selection.start
            let range = textView.tokenizer.rangeEnclosingPosition(
                position, with: .word, inDirection: .storage(.forward)
            ) ?? textView.tokenizer.rangeEnclosingPosition(
                position, with: .word, inDirection: .storage(.backward)
            )
            if let range {
                textView.selectedTextRange = range
                textViewDidChangeSelection(textView)
            }
        }
        let point = gesture.location(in: textView)
        if #available(iOS 16.0, *), let menu = textEditInteraction as? UIEditMenuInteraction {
            menu.presentEditMenu(with: UIEditMenuConfiguration(identifier: nil, sourcePoint: point))
        } else {
            UIMenuController.shared.showMenu(from: textView, rect: CGRect(origin: point, size: CGSize(width: 1, height: 1)))
        }
    }

    private func dismissTextEditMenu() {
        if #available(iOS 16.0, *), let menu = textEditInteraction as? UIEditMenuInteraction {
            menu.dismissMenu()
        } else {
            UIMenuController.shared.hideMenu()
        }
    }

    private func initialTextInputValue() -> String {
        let length = Int(OnixTextInputValue(nil, 0))
        guard length > 0 else { return "" }
        var buffer = [CChar](repeating: 0, count: length + 1)
        buffer.withUnsafeMutableBufferPointer { pointer in
            _ = OnixTextInputValue(pointer.baseAddress, Int32(pointer.count))
        }
        return String(cString: buffer)
    }

    func textViewDidChangeSelection(_ textView: UITextView) {
        guard !syncingTextSelection, textInputConfig & 1 != 0 else { return }
        let value = textView.text ?? ""
        let start = codePointOffset(in: value, utf16Offset: textView.selectedRange.location)
        let end = codePointOffset(in: value, utf16Offset: textView.selectedRange.location + textView.selectedRange.length)
        OnixTextSelection(textInputConfig, Int32(start), Int32(end))
    }

    func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
        guard textInputConfig & 1 != 0 else { return false }
        syncingTextSelection = true
        DispatchQueue.main.async { [weak self] in self?.syncingTextSelection = false }
        let value = textView.text ?? ""
        let start = codePointOffset(in: value, utf16Offset: range.location)
        let end = codePointOffset(in: value, utf16Offset: range.location + range.length)
        OnixTextSelection(textInputConfig, Int32(start), Int32(end))
        if text == "\n" && textInputConfig & 2 == 0 {
            OnixTextCommand(textInputConfig, 2)
            return false
        }
        if text.isEmpty {
            if start != end {
                OnixTextCommand(textInputConfig, 1)
            }
            return true
        }
        var bytes = text.utf8CString
        bytes.withUnsafeMutableBufferPointer { OnixTextInput(textInputConfig, $0.baseAddress) }
        return true
    }

    private func codePointOffset(in value: String, utf16Offset: Int) -> Int {
        var units = 0
        var codePoints = 0
        for scalar in value.unicodeScalars {
            units += scalar.value > 0xFFFF ? 2 : 1
            if units > utf16Offset { break }
            codePoints += 1
        }
        return codePoints
    }

    private func utf16Offset(in value: String, codePoints: Int) -> Int {
        value.unicodeScalars.prefix(max(0, codePoints)).reduce(0) { units, scalar in
            units + (scalar.value > 0xFFFF ? 2 : 1)
        }
    }
}
