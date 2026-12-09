import AppIntents
import CrossCopyPasteCore
import SwiftUI
import WidgetKit

/// Control Center buttons (iOS 18). They also show up for the Action button
/// and on the Lock Screen.
@main
struct ControlWidgets: WidgetBundle {
    var body: some Widget {
        ReceiveClipControl()
        SendClipboardControl()
    }
}

struct ReceiveClipControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        StaticControlConfiguration(kind: "receive-clip") {
            ControlWidgetButton(action: ReceiveClipControlIntent()) {
                Label("Receive Clip", systemImage: "arrow.down.doc")
            }
        }
        .displayName("Receive Clip")
        .description("Puts the latest clip from your devices on the clipboard.")
    }
}

struct SendClipboardControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        StaticControlConfiguration(kind: "send-clipboard") {
            ControlWidgetButton(action: SendClipboardIntent()) {
                Label("Send Clipboard", systemImage: "arrow.up.doc")
            }
        }
        .displayName("Send Clipboard")
        .description("Encrypts what's on the clipboard and sends it to your devices.")
    }
}
