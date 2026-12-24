import AppKit
import CoreImage
import Network

let app = NSApplication.shared
let socket = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support/JanusApproval/pair.sock")
let connection = NWConnection(to: .unix(path: socket.path), using: .tcp)
let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 350, height: 368),
                      styleMask: [.titled, .closable], backing: .buffered, defer: false)

func finish(_ message: String, _ status: Int32) -> Never {
    connection.cancel()
    print(message)
    exit(status)
}

func display(_ text: String) {
    guard text.hasPrefix("janus://pair/"), text.utf8.count < 400,
          let filter = CIFilter(name: "CIQRCodeGenerator") else { finish("Invitation unavailable", 1) }
    filter.setValue(Data(text.utf8), forKey: "inputMessage")
    filter.setValue("M", forKey: "inputCorrectionLevel")
    guard let image = filter.outputImage else { finish("Cannot render invitation", 1) }
    let pixels = image.transformed(by: CGAffineTransform(scaleX: 8, y: 8))
    guard let bitmap = CIContext().createCGImage(pixels, from: pixels.extent) else { finish("Cannot render invitation", 1) }
    window.title = "Janus Approval · Add This Mac"
    window.backgroundColor = .white
    window.isReleasedWhenClosed = false
    window.sharingType = .none
    let view = NSImageView(frame: NSRect(x: 67, y: 96, width: 216, height: 216))
    view.image = NSImage(cgImage: bitmap, size: view.frame.size)
    window.contentView?.addSubview(view)
    let title = NSTextField(labelWithString: "Tap + in Janus Approval on iPhone to scan")
    title.font = .systemFont(ofSize: 15, weight: .semibold)
    title.textColor = .black
    title.sizeToFit()
    title.setFrameOrigin(NSPoint(x: (350-title.frame.width)/2, y: 330))
    window.contentView?.addSubview(title)
    let note = NSTextField(labelWithString: "Keep Tailscale on. Enable request notifications.\nExpires in 3 minutes. Close to cancel.")
    note.maximumNumberOfLines = 2
    note.alignment = .center
    note.textColor = .darkGray
    note.frame = NSRect(x: 10, y: 23, width: 330, height: 45)
    window.contentView?.addSubview(note)
    window.center()
    window.level = .floating
    window.makeKeyAndOrderFront(nil)
    app.activate(ignoringOtherApps: true)
}

func receive(_ pending: Data = Data()) {
    connection.receive(minimumIncompleteLength: 1, maximumLength: 512) { data, _, done, error in
        var buffer = pending
        if let data { buffer.append(data) }
        if let end = buffer.firstIndex(of: 10), let line = String(data: buffer[..<end], encoding: .utf8) {
            if line == "paired" { finish("iPhone paired", 0) }
            display(line)
            buffer.removeAll()
        }
        if done || error != nil || buffer.count > 500 { finish("Invitation closed", 1) }
        receive(buffer)
    }
}

app.setActivationPolicy(.regular)
let observer = NotificationCenter.default.addObserver(forName: NSWindow.willCloseNotification, object: window, queue: .main) { _ in
    finish("Pairing cancelled", 1)
}
connection.stateUpdateHandler = { state in
    switch state {
    case .ready:
        connection.send(content: Data("PAIR\n".utf8), completion: .contentProcessed { error in
            if error != nil { finish("Pairing unavailable", 1) }
            receive()
        })
    case .failed, .waiting: finish("Mac approval service unavailable", 1)
    default: break
    }
}
connection.start(queue: .main)
DispatchQueue.main.asyncAfter(deadline: .now() + 185) { finish("Invitation expired", 1) }
app.run()
