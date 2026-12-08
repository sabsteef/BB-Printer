import SwiftUI
import UIKit

/// Live camera via the bridge's MJPEG stream (about 5 frames per second, under 1 s behind).
/// Shows a still frame while the stream starts, and keeps the last frame if the stream drops.
struct CameraView: View {
    let client: BridgeClient
    /// Drives the printer drawing shown while there is no camera picture.
    var status: PrinterStatus?
    var cornerRadius: CGFloat = Radius.card
    @State private var camera = CameraModel()
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        ZStack {
            Color.black
            if let image = camera.image {
                Image(uiImage: image)
                    .resizable()
                    .aspectRatio(contentMode: .fit)
                    .modifier(CameraZoomModifier())
            } else if camera.display == .unavailable {
                Palette.cardSurface.color
                PrinterIllustration(state: IllustrationState(status: status))
            }
            overlay
        }
        .aspectRatio(16 / 9, contentMode: .fit)
        .clipShape(.rect(cornerRadius: cornerRadius))
        // Cancelled on leaving the screen or the app going inactive, which closes the stream.
        .task(id: scenePhase) {
            if scenePhase == .active { await camera.run(client: client) }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityLabel)
    }

    private var accessibilityLabel: String {
        switch camera.display {
        case .live: String(localized: "Live camera image of the printer")
        case .unavailable: String(localized: "Camera unavailable")
        case .loading, .stillOnly: String(localized: "Camera image of the printer")
        }
    }

    @ViewBuilder private var overlay: some View {
        let isLive = camera.display == .live
        VStack {
            HStack {
                Spacer()
                Label(camera.display.label, systemImage: camera.display.symbol)
                    .font(.caption2.weight(.bold))
                    .padding(.horizontal, Spacing.s)
                    .padding(.vertical, Spacing.xs)
                    .background(.ultraThinMaterial, in: .capsule)
                    .foregroundStyle(isLive ? AnyShapeStyle(.red) : AnyShapeStyle(.secondary))
                    // The badge always sits on video or black, so render it light-on-dark in either theme.
                    .environment(\.colorScheme, .dark)
            }
            Spacer()
        }
        .padding(Spacing.m)
    }
}

@Observable
final class CameraModel {
    private(set) var image: UIImage?
    private(set) var display = CameraDisplay.loading
    private var lastFrame: ContinuousClock.Instant?
    private var streamFailed = false
    private var snapshotUnavailable = false

    /// No frame for this long means the connection is dead: reconnect.
    private static let stallLimit = Duration.seconds(8)

    func run(client: BridgeClient) async {
        lastFrame = nil
        await refreshStill(client: client)
        var retryDelay = Duration.seconds(1)
        while !Task.isCancelled {
            do {
                try await play(client: client)
            } catch is CancellationError {
                return
            } catch {
                streamFailed = true
                snapshotUnavailable = CameraDisplay.isUnavailable(error)
            }
            updateDisplay()
            if !snapshotUnavailable { await refreshStill(client: client) }
            try? await Task.sleep(for: retryDelay)
            retryDelay = lastFrame != nil ? .seconds(1) : min(retryDelay * 2, snapshotUnavailable ? .seconds(15) : .seconds(8))
        }
    }

    /// Shows frames until the stream ends or stalls (both throw), refreshing the badge every second.
    private func play(client: BridgeClient) async throws {
        let started = ContinuousClock.now
        var stalled = false
        let consumer = Task {
            for try await data in client.liveFrames() {
                guard let frame = UIImage(data: data) else { continue }
                image = frame
                lastFrame = .now
                streamFailed = false
                snapshotUnavailable = false
                updateDisplay()
            }
        }
        let watchdog = Task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                updateDisplay()
                if ContinuousClock.now - (lastFrame ?? started) > Self.stallLimit {
                    stalled = true
                    consumer.cancel()
                    return
                }
            }
        }
        defer { watchdog.cancel() }
        do {
            try await withTaskCancellationHandler { try await consumer.value } onCancel: { consumer.cancel() }
        } catch is CancellationError where stalled {
            throw URLError(.timedOut)
        }
        throw URLError(.networkConnectionLost)
    }

    private func updateDisplay() {
        let age = lastFrame.map { ContinuousClock.now - $0 }
        display = CameraDisplay.decide(isLive: CameraDisplay.isLive(lastFrameAge: age), streamFailed: streamFailed,
                                       snapshotUnavailable: snapshotUnavailable, hasStill: image != nil)
    }

    /// Fetches a still; a 404/503 marks the camera unavailable, other errors keep the last image.
    private func refreshStill(client: BridgeClient) async {
        do {
            let data = try await client.snapshotJPEG()
            if lastFrame == nil { image = UIImage(data: data) ?? image }
            snapshotUnavailable = false
        } catch is CancellationError {
            return
        } catch {
            snapshotUnavailable = CameraDisplay.isUnavailable(error)
        }
        updateDisplay()
    }
}
