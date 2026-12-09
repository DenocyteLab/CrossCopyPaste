import SwiftUI

struct RootView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        @Bindable var model = model
        ZStack(alignment: .top) {
            if model.showsHome {
                HomeView()
            } else if model.settingUpAgain || model.ownServer {
                WelcomeView()
            } else {
                CloudWelcomeView()
            }
            if let banner = model.banner {
                BannerView(banner: banner)
                    .padding(.horizontal, 8)
                    .transition(.move(edge: .top).combined(with: .opacity))
                    .zIndex(1)
                    .onTapGesture { model.dismissBanner() }
            }
        }
        .animation(.snappy, value: model.banner)
        .sheet(item: $model.joining) { code in
            JoinSheet(code: code)
        }
        .sheet(item: $model.unlocking) { unlock in
            UnlockSheet(unlock: unlock)
        }
        .sheet(isPresented: $model.signingInToCloud) {
            CloudWelcomeView(signIn: true)
        }
        .onReceive(NotificationCenter.default.publisher(for: ClipEvents.name)) { note in
            if let result = note.userInfo?["result"] as? Result<ClipOutcome, Error> {
                model.showResult(result)
            }
        }
        .onChange(of: scenePhase) { _, phase in
            guard phase == .active else { return }
            // The Control Center buttons and Shortcuts may have changed things meanwhile.
            model.reload()
            Task { await model.check() }
        }
    }
}

/// "Received 87 characters" and the like, at the top.
struct BannerView: View {
    let banner: AppModel.Banner

    var body: some View {
        HStack(spacing: 12) {
            AppIconTile(size: 38)
            VStack(alignment: .leading, spacing: 1) {
                Text(banner.title).font(.subheadline.weight(.semibold))
                if let detail = banner.detail {
                    Text(detail).font(.subheadline).foregroundStyle(Color.brandSecondary)
                }
            }
            Spacer(minLength: 0)
            Image(systemName: banner.ok ? "checkmark" : "exclamationmark")
                .font(.footnote.weight(.bold))
                .foregroundStyle(banner.ok ? Color.brandOk : Color.brandBad)
                .frame(width: 28, height: 28)
                .background(Circle().fill(banner.ok ? Color.brandOkSoft : Color.brandBadSoft))
                .accessibilityHidden(true)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 24, style: .continuous))
        .shadow(color: .black.opacity(0.25), radius: 16, y: 8)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.updatesFrequently)
    }
}
