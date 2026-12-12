import AppKit
import CrossCopyPasteCore
import SwiftUI

/// The Mac app lives in the menu bar: no Dock icon and no main window. The
/// panel, the Settings window and the setup window are opened from here.
@main
enum MacApp {
    @MainActor
    static func main() {
        let app = NSApplication.shared
        let delegate = AppDelegate()
        app.delegate = delegate
        app.setActivationPolicy(.accessory)
        withExtendedLifetime(delegate) { app.run() }
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate, NSWindowDelegate {
    let model = MacModel()
    private var statusItem: StatusItemController?
    private var hotKeys: HotKeys?
    private var settingsWindow: NSWindow?
    private var setupWindow: NSWindow?

    func applicationDidFinishLaunching(_ notification: Notification) {
        quitOtherCopies()
        // Opened from the disk image: it offers to move itself to Applications,
        // and on Move quits, for the copy there to take over.
        if DiskImage.offerToMove() { return }
        // Quit while asking whose account a setup code was for.
        Joining.leaveUnconfirmed()
        // Quit while a passkey's sign-in waited for the password, on a Mac that's set up.
        model.leaveWaitingUnlock()
        // Not shown (the app has no menu bar of its own), but it gives the
        // Settings and setup windows the usual Edit shortcuts (paste a setup
        // code, select, undo) and Close.
        NSApp.mainMenu = Self.mainMenu()

        statusItem = StatusItemController(model: model)
        hotKeys = HotKeys { [weak self] action in self?.model.run(action) }
        model.openSettings = { [weak self] in self?.showSettings() }
        model.openSetup = { [weak self] in self?.showSetup() }
        model.closeSetup = { [weak self] in self?.setupWindow?.close() }
        model.showPanel = { [weak self] in self?.statusItem?.showPanel() }
        model.shortcutsChanged = { [weak self] in self?.registerShortcuts() }
        registerShortcuts()
        watchSettings()
        Notifier.shared.setUp()
        // In Applications, with the disk image it came on still open.
        if !DiskImage.finishMove() { DiskImage.offerToEject() }

        if model.isSetUp {
            Task { await model.check() }
        } else {
            showSetup()
        }
        model.startChecking()
    }

    /// One Cross Copy Paste at a time: a copy that starts (from Xcode, or the
    /// one in Applications) quits any other that's running, so there's one
    /// menu bar icon and the shortcuts belong to it. Waits briefly for them to
    /// go, so their shortcuts are free to register.
    private func quitOtherCopies() {
        guard let id = Bundle.main.bundleIdentifier else { return }
        let me = NSRunningApplication.current.processIdentifier
        let others = NSRunningApplication.runningApplications(withBundleIdentifier: id).filter { $0.processIdentifier != me }
        guard !others.isEmpty else { return }
        others.forEach { $0.terminate() }
        let deadline = Date().addingTimeInterval(3)
        while others.contains(where: { !$0.isTerminated }), Date() < deadline {
            RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        }
    }

    /// ccopy://setup#ccopy2-… from the web UI's join page (the QR code's link).
    func application(_ application: NSApplication, open urls: [URL]) {
        for url in urls { model.open(url) }
    }

    /// https://crosscopypaste.com/join#ccopy2-…, which opens the app itself
    /// (a Universal Link: the site names it).
    func application(_ application: NSApplication, continue userActivity: NSUserActivity,
                     restorationHandler: @escaping ([NSUserActivityRestoring]) -> Void) -> Bool {
        guard userActivity.activityType == NSUserActivityTypeBrowsingWeb, let url = userActivity.webpageURL else { return false }
        model.open(url)
        return true
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        false
    }

    private func registerShortcuts() {
        model.shortcutProblem = hotKeys?.register(model.settings.shortcuts, paused: model.recordingShortcut)
    }

    /// Settings: on the Cloud, General and Account tabs; with a server of
    /// your own, one page, as before.
    private func showSettings() {
        let window: NSWindow
        if let settingsWindow {
            window = settingsWindow
        } else {
            window = NSWindow(contentViewController: settingsContent())
            window.styleMask = [.titled, .closable, .miniaturizable]
            window.toolbarStyle = .preference
            window.isReleasedWhenClosed = false
            fitSettings(window)
            window.center()
            settingsWindow = window
        }
        statusItem?.closePanel()
        NSApp.activate()
        window.makeKeyAndOrderFront(nil)
    }

    private func settingsContent() -> NSViewController {
        if model.isCloud { return SettingsTabs(model: model) }
        let page = NSHostingController(rootView: AnyView(SettingsView().environment(model)))
        page.title = "Cross Copy Paste Settings"
        return page
    }

    /// The window's title and size for what it shows.
    private func fitSettings(_ window: NSWindow) {
        if let tabs = window.contentViewController as? SettingsTabs {
            window.title = tabs.selectedTitle
            window.setContentSize(SettingsTabs.size)
        } else {
            window.toolbar = nil
            window.title = "Cross Copy Paste Settings"
            window.setContentSize(NSSize(width: 600, height: 760))
        }
    }

    /// Signing in to the Cloud, or out of it, changes whether there's an
    /// Account tab.
    private func watchSettings() {
        withObservationTracking {
            _ = model.isCloud
        } onChange: { [weak self] in
            Task { @MainActor in
                self?.refreshSettings()
                self?.watchSettings()
            }
        }
    }

    private func refreshSettings() {
        guard let window = settingsWindow, model.isCloud != (window.contentViewController is SettingsTabs) else { return }
        // Not under a sheet that's still closing (Delete Account): a moment later.
        guard window.attachedSheet == nil else {
            Task { @MainActor [weak self] in
                try? await Task.sleep(for: .milliseconds(300))
                self?.refreshSettings()
            }
            return
        }
        let top = NSPoint(x: window.frame.minX, y: window.frame.maxY)
        window.contentViewController = settingsContent()
        fitSettings(window)
        window.setFrameTopLeftPoint(top)
    }

    private func showSetup() {
        setupWindow = present(setupWindow, title: "Cross Copy Paste", view: SetupView())
        setupWindow?.delegate = self
    }

    /// Closing the setup window while it asks whose account it is: not joining.
    func windowWillClose(_ notification: Notification) {
        if notification.object as? NSWindow === setupWindow { model.cancelJoin() }
    }

    private func present<V: View>(_ existing: NSWindow?, title: String, view: V) -> NSWindow {
        let window: NSWindow
        if let existing {
            window = existing
        } else {
            window = NSWindow(contentViewController: NSHostingController(rootView: AnyView(view.environment(model))))
            window.title = title
            window.styleMask = [.titled, .closable, .miniaturizable]
            window.isReleasedWhenClosed = false
            window.center()
        }
        statusItem?.closePanel()
        NSApp.activate()
        window.makeKeyAndOrderFront(nil)
        return window
    }

    private static func mainMenu() -> NSMenu {
        let main = NSMenu()
        func submenu(_ title: String, _ items: [NSMenuItem]) {
            let item = NSMenuItem()
            let menu = NSMenu(title: title)
            for entry in items { menu.addItem(entry) }
            item.submenu = menu
            main.addItem(item)
        }
        func item(_ title: String, _ action: Selector, _ key: String, _ modifiers: NSEvent.ModifierFlags = .command) -> NSMenuItem {
            let item = NSMenuItem(title: title, action: action, keyEquivalent: key)
            item.keyEquivalentModifierMask = modifiers
            return item
        }
        submenu("Cross Copy Paste", [item("Quit Cross Copy Paste", #selector(NSApplication.terminate(_:)), "q")])
        submenu("Edit", [
            item("Undo", Selector(("undo:")), "z"),
            item("Redo", Selector(("redo:")), "z", [.command, .shift]),
            .separator(),
            item("Cut", #selector(NSText.cut(_:)), "x"),
            item("Copy", #selector(NSText.copy(_:)), "c"),
            item("Paste", #selector(NSText.paste(_:)), "v"),
            item("Select All", #selector(NSText.selectAll(_:)), "a"),
        ])
        submenu("Window", [
            item("Close", #selector(NSWindow.performClose(_:)), "w"),
            item("Minimize", #selector(NSWindow.performMiniaturize(_:)), "m"),
        ])
        return main
    }
}

/// Settings on the Cloud: General and Account, in a preferences window's
/// toolbar. The window's title is the tab's.
final class SettingsTabs: NSTabViewController {
    /// Both tabs' size: shorter than the single page, for the toolbar above.
    static let size = NSSize(width: 600, height: 700)

    init(model: MacModel) {
        super.init(nibName: nil, bundle: nil)
        tabStyle = .toolbar
        addTabViewItem(Self.tab("General", symbol: "gearshape", view: SettingsView(height: Self.size.height), model: model))
        addTabViewItem(Self.tab("Account", symbol: "person.crop.circle", view: AccountSettingsView(), model: model))
    }

    required init?(coder: NSCoder) { nil }

    /// The selected tab's name, for the window's title.
    var selectedTitle: String {
        tabViewItems.indices.contains(selectedTabViewItemIndex) ? tabViewItems[selectedTabViewItemIndex].label : "General"
    }

    override func tabView(_ tabView: NSTabView, didSelect tabViewItem: NSTabViewItem?) {
        super.tabView(tabView, didSelect: tabViewItem)
        if let tabViewItem { viewIfLoaded?.window?.title = tabViewItem.label }
    }

    private static func tab<V: View>(_ label: String, symbol: String, view: V, model: MacModel) -> NSTabViewItem {
        let page = NSHostingController(rootView: AnyView(view.environment(model)))
        page.title = label
        page.preferredContentSize = size
        let item = NSTabViewItem(viewController: page)
        item.label = label
        item.image = NSImage(systemSymbolName: symbol, accessibilityDescription: label)
        return item
    }
}

/// The menu bar icon and the panel that opens under it.
@MainActor
final class StatusItemController: NSObject {
    private let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
    private let popover = NSPopover()
    /// The badge on the icon: what's happening, or what's wrong.
    private let badge = MenuBarBadge()
    private let model: MacModel

    init(model: MacModel) {
        self.model = model
        super.init()
        if let button = item.button {
            button.image = MenuBarIcon.image
            button.setAccessibilityLabel("Cross Copy Paste")
            button.target = self
            button.action = #selector(toggle(_:))
            badge.isHidden = true
            badge.translatesAutoresizingMaskIntoConstraints = false
            button.addSubview(badge)
            NSLayoutConstraint.activate([
                badge.widthAnchor.constraint(equalToConstant: 10),
                badge.heightAnchor.constraint(equalToConstant: 10),
                badge.bottomAnchor.constraint(equalTo: button.bottomAnchor, constant: -2),
                badge.trailingAnchor.constraint(equalTo: button.trailingAnchor, constant: -1),
            ])
        }
        popover.behavior = .transient
        let panel = NSHostingController(rootView: AnyView(MenuPanel().environment(model)))
        // The popover takes the panel's size from SwiftUI (and follows it when
        // it changes), so it opens fully below the menu bar instead of growing
        // past the top of the screen.
        panel.sizingOptions = .preferredContentSize
        popover.contentViewController = panel
        model.closePanel = { [weak self] in self?.closePanel() }
        watchBadge()
    }

    func showPanel() {
        guard !popover.isShown, let button = item.button else { return }
        if let view = popover.contentViewController?.view {
            popover.contentSize = view.fittingSize
        }
        NSApp.activate()
        popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
        popover.contentViewController?.view.window?.makeKey()
        Task { await model.check() }
    }

    func closePanel() {
        if popover.isShown { popover.performClose(nil) }
    }

    @objc private func toggle(_ sender: Any?) {
        popover.isShown ? closePanel() : showPanel()
    }

    private func watchBadge() {
        withObservationTracking {
            badge.kind = model.badge
        } onChange: { [weak self] in
            Task { @MainActor in self?.watchBadge() }
        }
    }
}

/// The badge on the menu bar icon, drawn like the Windows tray icon's: a
/// coloured circle with a white glyph. The glyphs are in the badge's own
/// units: centre 0,0, radius 1, y downwards.
final class MenuBarBadge: NSView {
    var kind: MacModel.Badge = .none {
        didSet {
            isHidden = kind == .none
            needsDisplay = true
        }
    }

    override var isFlipped: Bool { true }

    override func draw(_ dirtyRect: NSRect) {
        guard kind != .none else { return }
        let r = min(bounds.width, bounds.height) / 2
        let c = NSPoint(x: bounds.midX, y: bounds.midY)
        color.setFill()
        NSBezierPath(ovalIn: NSRect(x: c.x - r, y: c.y - r, width: 2 * r, height: 2 * r)).fill()
        NSColor.white.set()
        func lines(_ segments: [(CGFloat, CGFloat, CGFloat, CGFloat)], width: CGFloat) {
            let path = NSBezierPath()
            path.lineWidth = width * r
            path.lineCapStyle = .round
            path.lineJoinStyle = .round
            for (ax, ay, bx, by) in segments {
                path.move(to: NSPoint(x: c.x + ax * r, y: c.y + ay * r))
                path.line(to: NSPoint(x: c.x + bx * r, y: c.y + by * r))
            }
            path.stroke()
        }
        switch kind {
        case .ok:
            lines([(-0.4375, 0.021, -0.125, 0.333), (-0.125, 0.333, 0.458, -0.3125)], width: 0.333)
        case .failed, .attention:
            lines([(0, -0.479, 0, 0.104)], width: 0.35)
            let d = 0.1875 * r
            NSBezierPath(ovalIn: NSRect(x: c.x - d, y: c.y + 0.479 * r - d, width: 2 * d, height: 2 * d)).fill()
        case .sending:
            lines([(-0.36, 0.36, 0.34, -0.34), (-0.22, -0.36, 0.36, -0.36), (0.36, -0.36, 0.36, 0.22)], width: 0.3)
        case .receiving:
            lines([(0.36, -0.36, -0.34, 0.34), (0.22, 0.36, -0.36, 0.36), (-0.36, 0.36, -0.36, -0.22)], width: 0.3)
        case .offline, .none:
            break
        }
    }

    /// The same colours as the Windows tray icon's badges.
    private var color: NSColor {
        switch kind {
        case .ok: NSColor(srgbRed: 22 / 255.0, green: 163 / 255.0, blue: 74 / 255.0, alpha: 1)
        case .failed, .attention: NSColor(srgbRed: 220 / 255.0, green: 38 / 255.0, blue: 38 / 255.0, alpha: 1)
        case .offline: NSColor(srgbRed: 234 / 255.0, green: 88 / 255.0, blue: 12 / 255.0, alpha: 1)
        case .sending, .receiving, .none: NSColor(srgbRed: 37 / 255.0, green: 99 / 255.0, blue: 235 / 255.0, alpha: 1)
        }
    }
}

/// The logo's two pages as a one-colour template image, which macOS tints for
/// the menu bar (and when it's highlighted).
enum MenuBarIcon {
    static let image: NSImage = {
        let image = NSImage(size: NSSize(width: 18, height: 18), flipped: true) { rect in
            let s = rect.width / 24
            /// A page, tilted around its middle.
            func page(_ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat, radius: CGFloat, fold: CGFloat, tilt: CGFloat, grow: CGFloat = 0) -> NSBezierPath {
                let p = NSBezierPath()
                let box = NSRect(x: x - grow, y: y - grow, width: w + 2 * grow, height: h + 2 * grow)
                let radius = radius + grow
                p.move(to: NSPoint(x: box.minX + radius, y: box.minY))
                if fold > 0 {
                    p.line(to: NSPoint(x: box.maxX - fold, y: box.minY))
                    p.line(to: NSPoint(x: box.maxX, y: box.minY + fold))
                } else {
                    p.appendArc(from: NSPoint(x: box.maxX, y: box.minY), to: NSPoint(x: box.maxX, y: box.maxY), radius: radius)
                }
                p.appendArc(from: NSPoint(x: box.maxX, y: box.maxY), to: NSPoint(x: box.minX, y: box.maxY), radius: radius)
                p.appendArc(from: NSPoint(x: box.minX, y: box.maxY), to: NSPoint(x: box.minX, y: box.minY), radius: radius)
                p.appendArc(from: NSPoint(x: box.minX, y: box.minY), to: NSPoint(x: box.maxX, y: box.minY), radius: radius)
                p.close()
                place(p, around: NSPoint(x: box.midX, y: box.midY), tilt: tilt)
                return p
            }
            func place(_ p: NSBezierPath, around c: NSPoint, tilt: CGFloat) {
                var t = AffineTransform(scale: s)
                t.translate(x: c.x, y: c.y)
                t.rotate(byDegrees: tilt)
                t.translate(x: -c.x, y: -c.y)
                p.transform(using: t)
            }
            NSColor.black.setStroke()
            // The back page shows only where the front one doesn't cover it.
            NSGraphicsContext.saveGraphicsState()
            let clip = NSBezierPath(rect: rect)
            clip.append(page(9, 2.4, 11.8, 15.6, radius: 2.4, fold: 4, tilt: 6, grow: 1.6))
            clip.windingRule = .evenOdd
            clip.addClip()
            let back = page(3.2, 5.6, 11.6, 15.6, radius: 2.4, fold: 0, tilt: -9)
            back.lineWidth = 1.9 * s
            back.stroke()
            NSGraphicsContext.restoreGraphicsState()
            let front = page(9, 2.4, 11.8, 15.6, radius: 2.4, fold: 4, tilt: 6)
            front.lineWidth = 1.9 * s
            front.lineJoinStyle = .round
            front.stroke()
            let lines = NSBezierPath()
            for (y, w) in [(10.2, 5.6), (13.8, 3.6)] as [(CGFloat, CGFloat)] {
                lines.move(to: NSPoint(x: 12.1, y: y))
                lines.line(to: NSPoint(x: 12.1 + w, y: y))
            }
            place(lines, around: NSPoint(x: 14.9, y: 10.2), tilt: 6)
            lines.lineWidth = 1.9 * s
            lines.lineCapStyle = .round
            lines.stroke()
            return true
        }
        image.isTemplate = true
        return image
    }()
}
