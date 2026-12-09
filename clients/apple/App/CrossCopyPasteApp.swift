import SwiftUI

@main
struct CrossCopyPasteApp: App {
    @State private var model = AppModel()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(model)
                .tint(Color.brandAccent)
                // The Cloud's QR codes, https://crosscopypaste.com/join#<setup code>
                // and /approve#…, open the app itself (Universal Links: the site
                // names it). The pages' buttons, and your own server's, open
                // ccopy://setup#<setup code> and ccopy://unlock#….
                .onOpenURL { model.open($0) }
        }
    }
}
