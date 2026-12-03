import CrossCopyPasteCore
import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// "Cross Copy Paste" in the share sheet: sends the shared text (or link)
/// straight away, then says how it went.
final class ShareViewController: UIViewController {
    private let model = ShareModel()

    override func viewDidLoad() {
        super.viewDidLoad()
        let host = UIHostingController(rootView: ShareView(model: model) { [weak self] in
            self?.extensionContext?.completeRequest(returningItems: nil)
        })
        addChild(host)
        host.view.frame = view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(host.view)
        host.didMove(toParent: self)

        let items = (extensionContext?.inputItems as? [NSExtensionItem]) ?? []
        Task { await model.send(Self.providers(items)) }
    }

    private static func providers(_ items: [NSExtensionItem]) -> [NSItemProvider] {
        items.flatMap { $0.attachments ?? [] }
    }
}

@MainActor
@Observable
final class ShareModel {
    enum Phase: Equatable {
        case sending
        case sent(ClipOutcome)
        case failed(title: String, detail: String?)
    }

    var text = ""
    var phase = Phase.sending

    func send(_ providers: [NSItemProvider]) async {
        guard let text = await Self.text(from: providers), !text.isEmpty else {
            phase = .failed(title: "Nothing to send", detail: "Share text or a link.")
            return
        }
        self.text = text
        do {
            phase = .sent(try await ClipActions.send(text))
        } catch let e as AppError {
            phase = .failed(title: e.title, detail: e == .revoked || e == .notSetUp ? "Open Cross Copy Paste to set it up again." : e.detail)
        } catch {
            phase = .failed(title: error.localizedDescription, detail: nil)
        }
    }

    /// The first plain text, or else the first link.
    private static func text(from providers: [NSItemProvider]) async -> String? {
        for type in [UTType.plainText, UTType.url] {
            for provider in providers where provider.hasItemConformingToTypeIdentifier(type.identifier) {
                guard let item = try? await provider.loadItem(forTypeIdentifier: type.identifier) else { continue }
                switch item {
                case let text as String: return text
                case let url as URL: return url.absoluteString
                case let data as Data: if let text = String(data: data, encoding: .utf8) { return text }
                default: continue
                }
            }
        }
        return nil
    }
}

struct ShareView: View {
    let model: ShareModel
    let done: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 12) {
                AppIconTile(size: 40)
                Text("Cross Copy Paste").font(.title3.weight(.semibold))
                Spacer()
                Button(action: done) {
                    Image(systemName: "xmark")
                        .font(.body.weight(.semibold))
                        .foregroundStyle(Color.brandSecondary)
                        .frame(width: 44, height: 44)
                        .background(Circle().fill(Color.brandField))
                }
                .accessibilityLabel("Close")
            }
            if !model.text.isEmpty {
                Text(model.text)
                    .font(.subheadline)
                    .foregroundStyle(Color.brandSecondary)
                    .lineLimit(3)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color.brandField, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            }
            status
            Button("Done", action: done)
                .buttonStyle(CapsuleButtonStyle())
                .disabled(model.phase == .sending)
            Spacer(minLength: 0)
        }
        .padding(20)
        .background(Color.brandCard.ignoresSafeArea())
    }

    @ViewBuilder private var status: some View {
        switch model.phase {
        case .sending:
            HStack(spacing: 12) {
                ProgressView().frame(width: 36, height: 36)
                Text("Sending…").fontWeight(.semibold)
            }
        case .sent(let outcome):
            line(icon: "checkmark", tint: .brandOk, background: .brandOkSoft, title: outcome.title, detail: outcome.detail)
        case .failed(let title, let detail):
            line(icon: "exclamationmark", tint: .brandBad, background: .brandBadSoft, title: title, detail: detail)
        }
    }

    private func line(icon: String, tint: Color, background: Color, title: String, detail: String?) -> some View {
        HStack(spacing: 12) {
            Image(systemName: icon)
                .font(.subheadline.weight(.bold))
                .foregroundStyle(tint)
                .frame(width: 36, height: 36)
                .background(Circle().fill(background))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                Text(title).fontWeight(.semibold)
                if let detail {
                    Text(detail).font(.subheadline).foregroundStyle(Color.brandSecondary)
                }
            }
        }
        .padding(.horizontal, 2)
        .accessibilityElement(children: .combine)
    }
}
