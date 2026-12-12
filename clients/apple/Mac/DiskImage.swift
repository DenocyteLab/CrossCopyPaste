import AppKit
import DiskArbitration
import IOKit

/// The disk image the app comes on (CrossCopyPaste-v….dmg). Opened from it,
/// the app offers to move itself to Applications; opened from Applications
/// with the disk image still open, it offers to eject it, and to move the
/// downloaded file to the Trash. Each asks once for each disk image.
///
/// Public APIs only. LaunchServices says where the copy on the disk image is,
/// so nothing on the disk is read (reading it can make macOS ask about a
/// removable disk); Disk Arbitration and the I/O Registry say it's a disk image
/// and which file. The app is copied whole, so its signature, and macOS's note
/// that it was downloaded, go with it; nothing inside it is changed.
@MainActor
enum DiskImage {
    private static let bundleID = "com.crosscopypaste"
    private static let applications = URL(fileURLWithPath: "/Applications/Cross Copy Paste.app")
    /// The disk images already asked about, by their volume's UUID.
    private static let askedKey = "askedAboutDiskImages"
    /// What a copy on a disk image tells the copy it moved to Applications:
    /// eject this volume (and move its file to the Trash, if it's in Downloads).
    private static let ejectArgument = "--eject-disk-image"

    // MARK: - Opened from the disk image

    /// Offers to move the app to Applications when it was opened from a disk
    /// image. True when it's quitting, for the copy in Applications to take over.
    static func offerToMove() -> Bool {
        let here = Bundle.main.bundleURL
        // macOS runs a downloaded app from a hidden copy of its own when it's
        // opened where it was downloaded (not from our signed disk image): it
        // can't move itself from there.
        if here.path.contains("/AppTranslocation/") {
            tell("Drag Cross Copy Paste to Applications",
                 "It’s running from a temporary place macOS chose, so it can’t move itself. In Finder, drag it to Applications, then open it from there.")
            return false
        }
        guard here.path.hasPrefix("/Volumes/"), let volume = volumeURL(of: here), isDiskImage(volume) else { return false }
        let image = inDownloads(imageFile(of: volume))
        let alert = NSAlert()
        alert.messageText = "Move Cross Copy Paste to Applications?"
        alert.informativeText = "It’s running from the disk image, which goes away when you eject it or restart. From Applications it keeps working and can open at login."
        let box = checkbox(image.map { "Then eject the disk image and move “\($0.lastPathComponent)” to the Trash" } ?? "Then eject the disk image")
        alert.accessoryView = box
        alert.addButton(withTitle: "Move")
        alert.addButton(withTitle: "Not Now")
        NSApp.activate()
        guard alert.runModal() == .alertFirstButtonReturn else { return false }
        remember(volume) // the copy in Applications doesn't ask again

        let files = FileManager.default
        guard files.isWritableFile(atPath: applications.deletingLastPathComponent().path) else {
            tell("Can’t move it to Applications",
                 "This account can’t change the Applications folder. In Finder, drag Cross Copy Paste to Applications (it may ask for an administrator’s password), then open it from there.")
            return false
        }
        do {
            // An older copy goes to the Trash, where it can still be put back.
            if files.fileExists(atPath: applications.path) {
                try files.trashItem(at: applications, resultingItemURL: nil)
            }
            try files.copyItem(at: here, to: applications)
        } catch {
            tell("Couldn’t move it to Applications",
                 "\(error.localizedDescription) In Finder, drag Cross Copy Paste to Applications, then open it from there.")
            return false
        }
        let configuration = NSWorkspace.OpenConfiguration()
        configuration.createsNewApplicationInstance = true // not this copy, though it has the same name
        if box.state == .on { configuration.arguments = [ejectArgument, volume.path] }
        NSWorkspace.shared.openApplication(at: applications, configuration: configuration) { _, error in
            let failed = error != nil
            Task { @MainActor in
                if failed {
                    DiskImage.tell("Cross Copy Paste is in Applications", "Open it from there.")
                }
                NSApp.terminate(nil)
            }
        }
        return true
    }

    // MARK: - Opened from Applications

    /// Just moved to Applications by the copy on the disk image: ejects the
    /// disk image, as was asked there. False when it wasn't.
    static func finishMove() -> Bool {
        let arguments = ProcessInfo.processInfo.arguments
        guard let i = arguments.firstIndex(of: ejectArgument), arguments.indices.contains(i + 1) else { return false }
        let volume = URL(fileURLWithPath: arguments[i + 1], isDirectory: true)
        // Only a disk image that holds this app.
        guard copies().contains(where: { $0.volume.path == volume.path }), isDiskImage(volume) else { return true }
        remember(volume)
        let image = inDownloads(imageFile(of: volume))
        Task { await DiskImage.eject(volume, trashing: image) }
        return true
    }

    /// Opened from Applications while a disk image with the app on it is
    /// open: offers to eject it, once for each disk image.
    static func offerToEject() {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        let path = Bundle.main.bundleURL.path
        guard path.hasPrefix("/Applications/") || path.hasPrefix(home + "/Applications/") else { return }
        let asked = Set(UserDefaults.standard.stringArray(forKey: askedKey) ?? [])
        for copy in copies() {
            guard let id = volumeID(copy.volume), !asked.contains(id), isDiskImage(copy.volume) else { continue }
            remember(copy.volume)
            let image = inDownloads(imageFile(of: copy.volume))
            let alert = NSAlert()
            alert.messageText = "Eject the Cross Copy Paste disk image?"
            alert.informativeText = "Cross Copy Paste is in Applications now, so you don’t need the disk image any more."
            let box = image.map { checkbox("Also move “\($0.lastPathComponent)” to the Trash") }
            alert.accessoryView = box
            alert.addButton(withTitle: "Eject")
            alert.addButton(withTitle: "Not Now")
            NSApp.activate()
            guard alert.runModal() == .alertFirstButtonReturn else { return }
            let volume = copy.volume
            let trashing = box?.state == .on ? image : nil
            Task { await DiskImage.eject(volume, trashing: trashing) }
            return
        }
    }

    // MARK: - Helpers

    /// The app's copies on disks under /Volumes, as LaunchServices knows them
    /// (from when Finder showed them), with their disk. Not this copy.
    private static func copies() -> [(app: URL, volume: URL)] {
        let me = Bundle.main.bundleURL.standardizedFileURL.path
        return NSWorkspace.shared.urlsForApplications(withBundleIdentifier: bundleID).compactMap { app in
            guard app.path.hasPrefix("/Volumes/"), app.standardizedFileURL.path != me, let volume = volumeURL(of: app) else { return nil }
            return (app, volume)
        }
    }

    /// Ejects the disk image; the copy that was running from it may still be
    /// quitting, so it tries for a few seconds. Then the file goes to the Trash.
    private static func eject(_ volume: URL, trashing image: URL?) async {
        for attempt in 1 ... 10 {
            do {
                try NSWorkspace.shared.unmountAndEjectDevice(at: volume)
                if let image {
                    do {
                        try FileManager.default.trashItem(at: image, resultingItemURL: nil)
                    } catch {
                        tell("Couldn’t move the disk image to the Trash", "\(error.localizedDescription) You can drag “\(image.lastPathComponent)” to the Trash yourself.")
                    }
                }
                return
            } catch {
                if attempt == 10 {
                    tell("Couldn’t eject the disk image", "In Finder, click ⏏ next to Cross Copy Paste in the sidebar.")
                    return
                }
                try? await Task.sleep(for: .milliseconds(500))
            }
        }
    }

    private static func volumeURL(of url: URL) -> URL? {
        try? url.resourceValues(forKeys: [.volumeURLKey]).volume
    }

    private static func volumeID(_ volume: URL) -> String? {
        try? volume.resourceValues(forKeys: [.volumeUUIDStringKey]).volumeUUIDString
    }

    /// Asked about once: it isn't again, even after it's opened again.
    private static func remember(_ volume: URL) {
        guard let id = volumeID(volume) else { return }
        var asked = UserDefaults.standard.stringArray(forKey: askedKey) ?? []
        guard !asked.contains(id) else { return }
        asked.append(id)
        UserDefaults.standard.set(Array(asked.suffix(20)), forKey: askedKey)
    }

    /// Whether the disk is a disk image, not a drive someone keeps the app on.
    private static func isDiskImage(_ volume: URL) -> Bool {
        guard let session = DASessionCreate(nil),
              let disk = DADiskCreateFromVolumePath(nil, session, volume as CFURL),
              let description = DADiskCopyDescription(disk) as? [String: Any] else { return false }
        // kDADiskDescriptionDeviceModelKey: "Disk Image" for one that's open.
        let model = description["DADeviceModel"] as? String ?? ""
        return model.contains("Disk Image") || imageFile(of: volume) != nil
    }

    /// The .dmg file the disk image was opened from, if the I/O Registry says.
    private static func imageFile(of volume: URL) -> URL? {
        guard let session = DASessionCreate(nil),
              let disk = DADiskCreateFromVolumePath(nil, session, volume as CFURL) else { return nil }
        let media = DADiskCopyIOMedia(disk)
        guard media != 0 else { return nil } // IO_OBJECT_NULL
        defer { IOObjectRelease(media) }
        let search = IOOptionBits(kIORegistryIterateRecursively | kIORegistryIterateParents)
        for key in ["image-path", "DiskImageURL"] {
            guard let value = IORegistryEntrySearchCFProperty(media, kIOServicePlane, key as CFString, nil, search) else { continue }
            if let data = value as? Data, let path = String(data: data, encoding: .utf8) {
                let trimmed = path.trimmingCharacters(in: CharacterSet(charactersIn: "\0"))
                if trimmed.hasPrefix("/") { return URL(fileURLWithPath: trimmed) }
            }
            if let text = value as? String {
                if text.hasPrefix("file:") { return URL(string: text) }
                if text.hasPrefix("/") { return URL(fileURLWithPath: text) }
            }
        }
        return nil
    }

    /// The file, if it's a .dmg in Downloads, where the browser saved it.
    /// Anywhere else, it was put there on purpose, so it stays.
    private static func inDownloads(_ image: URL?) -> URL? {
        guard let image, image.pathExtension.lowercased() == "dmg",
              let downloads = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first,
              image.deletingLastPathComponent().standardizedFileURL.path == downloads.standardizedFileURL.path else { return nil }
        return image
    }

    /// A ticked box under an alert's words, its title wrapping to the alert's width.
    private static func checkbox(_ title: String) -> NSButton {
        let box = NSButton(checkboxWithTitle: title, target: nil, action: nil)
        box.state = .on
        box.lineBreakMode = .byWordWrapping
        box.cell?.wraps = true
        let width: CGFloat = 260
        let height = box.cell?.cellSize(forBounds: NSRect(x: 0, y: 0, width: width, height: 400)).height ?? box.fittingSize.height
        box.frame = NSRect(x: 0, y: 0, width: width, height: height)
        return box
    }

    private static func tell(_ title: String, _ text: String) {
        let alert = NSAlert()
        alert.messageText = title
        alert.informativeText = text
        NSApp.activate()
        alert.runModal()
    }
}
