import AVKit
import SwiftUI

/// "Timelapse": videos on the printer's USB storage; tap to download, play and share.
struct TimelapseView: View {
    @State private var model: TimelapseModel

    init(session: BridgeSession) {
        _model = State(initialValue: TimelapseModel(gateway: SessionExtrasGateway(session: session)))
    }

    var body: some View {
        List {
            switch model.phase {
            case .loading:
                Section { ProgressView("Loading timelapses...").frame(maxWidth: .infinity, minHeight: 120) }
            case .noStorage:
                Section {
                    ContentUnavailableView("USB not connected", systemImage: "externaldrive.badge.xmark",
                                           description: Text("Insert a USB stick in the printer to see timelapses."))
                }
            case .failed(let text):
                Section {
                    ContentUnavailableView {
                        Label("Loading failed", systemImage: "wifi.exclamationmark")
                    } description: { Text(text) } actions: {
                        Button("Try again") { Task { await model.load() } }
                    }
                }
            case .loaded where model.videos.isEmpty:
                Section {
                    ContentUnavailableView("No timelapses", systemImage: "film", description: Text("Turn on timelapse when printing to get videos."))
                }
            case .loaded:
                Section { ForEach(model.videos) { row($0) } }
            }
        }
        .navigationTitle("Timelapse")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .task { await model.load() }
        .sheet(item: $model.staged) { video in VideoSheet(video: video) }
        .confirmationDialog(model.deleteTarget.map { String(localized: "Delete \($0.name)?") } ?? String(localized: "Delete timelapse?"),
                            isPresented: Binding(get: { model.deleteTarget != nil }, set: { if !$0 { model.deleteTarget = nil } }),
                            titleVisibility: .visible) {
            Button("Delete", role: .destructive) { Task { await model.confirmDelete() } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("This cannot be undone.")
        }
        .alert("Something went wrong", isPresented: Binding(get: { model.alertMessage != nil }, set: { if !$0 { model.alertMessage = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(model.alertMessage ?? "")
        }
    }

    private func row(_ file: PrinterFile) -> some View {
        Button { Task { await model.open(file) } } label: {
            HStack(spacing: Spacing.m) {
                if model.downloading == file.name {
                    ProgressView().frame(width: Size.touchTarget)
                } else {
                    Image(systemName: "play.rectangle").font(.title2).foregroundStyle(.secondary)
                        .frame(width: Size.touchTarget).accessibilityHidden(true)
                }
                VStack(alignment: .leading, spacing: Spacing.xs) {
                    Text(file.name).font(Typography.cardTitle).lineLimit(2)
                    Text(details(file)).font(Typography.meta).foregroundStyle(.secondary)
                }
                Spacer(minLength: 0)
            }
            .frame(minHeight: Size.touchTarget)
        }
        .foregroundStyle(.primary)
        .disabled(model.downloading != nil)
        .swipeActions(edge: .trailing) {
            Button("Delete", systemImage: "trash", role: .destructive) { model.requestDelete(file) }
        }
        .contextMenu {
            Button("Delete", systemImage: "trash", role: .destructive) { model.requestDelete(file) }
        }
        .accessibilityHint(model.downloading == file.name ? Text("Downloading") : Text("Downloads and plays the video"))
    }

    private func details(_ file: PrinterFile) -> String {
        var parts = [FilesFormat.bytes(file.size)]
        if let modified = file.modified {
            parts.insert(modified.formatted(.dateTime.day().month(.abbreviated).year().hour().minute()), at: 0)
        }
        return parts.joined(separator: " · ")
    }
}

/// Plays the downloaded video and offers the share sheet. The file is removed when the sheet closes.
private struct VideoSheet: View {
    let video: StagedVideo
    @State private var player: AVPlayer?
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Group {
                if let player {
                    VideoPlayer(player: player)
                } else {
                    ContentUnavailableView("Playback not possible in the app", systemImage: "film",
                                           description: Text("The app cannot play this video format (AVI). Share the file to open it elsewhere."))
                }
            }
            .navigationTitle(video.file.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } }
                ToolbarItem(placement: .primaryAction) { ShareLink(item: video.url) { Label("Share", systemImage: "square.and.arrow.up") } }
            }
        }
        .onAppear { if video.isPlayable { player = AVPlayer(url: video.url) } }
        .onDisappear { player?.pause() }
    }
}
