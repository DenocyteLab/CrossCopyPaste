import SwiftUI

@main
struct CrossCopyPasteApp: App {
    @State private var model = AppModel()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(model)
                .tint(Color.brandAccent)
                // The web UI's join page opens ccopy://setup#<setup code>.
                .onOpenURL { model.open($0) }
        }
    }
}
