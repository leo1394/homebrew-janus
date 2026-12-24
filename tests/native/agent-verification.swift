import AppKit
let app = NSApplication.shared
let input = AgentCodeInput(chinese: false)
assert(!input.complete)
input.accept("1", at: 0)
assert(input.code == "1" && !input.complete)
input.accept("23456", at: 1)
assert(input.code == "123456" && input.complete)
input.accept("654321", at: 4)
assert(input.code == "654321" && input.complete)
input.clear()
input.accept("ab１２34!", at: 0)
assert(input.code == "34" && !input.complete)
input.clear()
input.accept("1234567", at: 0)
assert(input.code == "123456" && input.complete)
input.fields[5].stringValue = ""
let handled = input.control(input.fields[5], textView: NSTextView(), doCommandBy: #selector(NSResponder.deleteBackward(_:)))
assert(handled && input.fields[4].stringValue.isEmpty && !input.complete)
for kind in ["codex", "claude-code", "deepseek", "kimi", "pi-agent", "opencode", "unknown"] {
    assert(agentVerificationIcon(kind).isValid)
}
input.clear()
assert(input.code.isEmpty && !input.complete)
print("MFA six-digit input, paste, deletion, ASCII restriction, clear and icons: PASS")
for chinese in [true, false] {
    let (dialog, field) = makeAgentVerificationDialog(target: "owner@example.com:7263", kind: "opencode", chinese: chinese)
    assert(dialog.window.title == (chinese ? "双因素身份验证" : "Two-factor authentication"))
    assert(!dialog.verify.isEnabled)
    field.accept("123456", at: 0)
    assert(dialog.verify.isEnabled)
    field.clear()
    assert(!dialog.verify.isEnabled)
    assert(dialog.window.initialFirstResponder === field.fields[0])
}
print("Bilingual titles, initial focus and verification gating: PASS")

for chinese in [true, false] {
    for instance in ["", "default", "opencode-main", String(repeating: "a", count: 32)] {
        let (dialog, _) = makeAgentVerificationDialog(target: "owner@example.com:22", kind: "opencode", chinese: chinese, instance: instance)
        let labels = dialog.content.subviews.compactMap { $0 as? NSTextField }.map { $0.stringValue }
        let expected = instance.isEmpty || instance == "default" ? "OpenCode Agent" : "OpenCode Agent (" + instance + ")"
        assert(labels.contains(expected))
    }
}
print("Bilingual named instance labels and default omission: PASS")

// Disabled AppKit accent buttons may recolor titles. Exercise our actual title
// drawing against a dark background for both locales and enabled states.
for chinese in [true, false] {
    for complete in [false, true] {
        let (dialog, field) = makeAgentVerificationDialog(target: "owner@example.com:22", kind: "pi", chinese: chinese)
        dialog.window.appearance = NSAppearance(named: .darkAqua)
        field.accept(complete ? "123456" : "123", at: 0)
        assert(dialog.verify.isEnabled == complete)
        let cell = dialog.verify.cell as! AgentVerifyButtonCell
        let image = NSImage(size: NSSize(width: 116, height: 32))
        image.lockFocus()
        NSColor(calibratedRed: 0.05, green: 0.15, blue: 0.35, alpha: 1).setFill()
        NSRect(x: 0, y: 0, width: 116, height: 32).fill()
        let title = NSAttributedString(string: dialog.verify.title, attributes: [.font: NSFont.systemFont(ofSize: 13), .foregroundColor: NSColor.blue])
        _ = cell.drawTitle(title, withFrame: NSRect(x: 30, y: 8, width: 70, height: 18), in: dialog.verify)
        image.unlockFocus()
        let bitmap = NSBitmapImageRep(data: image.tiffRepresentation!)!
        var whitePixels = 0
        for y in 0..<bitmap.pixelsHigh {
            for x in 0..<bitmap.pixelsWide {
                if let color = bitmap.colorAt(x: x, y: y)?.usingColorSpace(.deviceRGB), color.redComponent > 0.9, color.greenComponent > 0.9, color.blueComponent > 0.9 { whitePixels += 1 }
            }
        }
        assert(whitePixels > 10)
    }
}
print("Dark-background white title rendering, both locales and enabled states: PASS")

for kind in ["codex", "kimi", "kimi-cli", "opencode"] {
    assert(agentVerificationIcon(kind).isValid)
    assert(agentVerificationIcon(kind, dark: true).isValid)
    assert(agentVerificationIcon(kind).tiffRepresentation != agentVerificationIcon(kind, dark: true).tiffRepresentation)
}
assert(agentVerificationIcon("codex").tiffRepresentation == agentVerificationIcon("chatgpt").tiffRepresentation)
assert(agentVerificationIcon("codex", dark: true).tiffRepresentation == agentVerificationIcon("chatgpt", dark: true).tiffRepresentation)
print("Official theme variants and Codex ChatGPT mapping: PASS")

let (codexDialog, _) = makeAgentVerificationDialog(target: "example", kind: "codex", chinese: true)
let content = codexDialog.window.contentView!
let icons = content.subviews.compactMap { $0 as? NSImageView }
assert(icons.count == 3)
assert(icons[1].frame.midX == content.bounds.midX)
assert(icons[1].frame.midX == (icons[0].frame.midX + icons[2].frame.midX) / 2)
