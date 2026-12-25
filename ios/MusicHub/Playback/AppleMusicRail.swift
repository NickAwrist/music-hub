import CallKit
import MediaPlayer
import os

/// Plays Apple Music catalog tracks via MediaPlayer using the device's Apple Music subscription.
@MainActor
final class AppleMusicRail: Rail, TransportControl, Seekable {
    enum PlayerChoice: String, CaseIterable {
        case ownPlayer
        case musicApp
    }

    let provider = Provider.appleMusic
    var onReport: ((RailReport) -> Void)?

    private let choice: () -> PlayerChoice
    private let session: SoundSession
    private let calls = CXCallObserver()
    private var active: (choice: PlayerChoice, player: MPMusicPlayerController)?
    private var observers: [any NSObjectProtocol] = []
    /// Guards against stale prepareToPlay completions; locked because perform(_:) runs off-main.
    private let latestPlay = OSAllocatedUnfairLock<UUID?>(initialState: nil)
    /// Set once the queue for this attempt is loaded so notifications from the prior queue are ignored.
    private var attempt: UUID?
    private var queueOffset = 0

    init(session: SoundSession, choice: @escaping () -> PlayerChoice) {
        self.session = session
        self.choice = choice
    }

    func play(_ run: PlayRun, attempt: UUID) async throws {
        guard MPMediaLibrary.authorizationStatus() == .authorized else {
            throw HubError(.musicNotAllowed)
        }
        let thisPlay = UUID()
        latestPlay.withLock { $0 = thisPlay }
        self.attempt = nil

        let choice = choice()
        try claimAudio(for: choice)
        let player = activate(choice)

        let queue = StoreQueue(run)
        queueOffset = queue.offset
        let descriptor = MPMusicPlayerStoreQueueDescriptor(storeIDs: queue.storeIDs)
        descriptor.startItemID = queue.startID
        player.setQueue(with: descriptor)
        player.shuffleMode = .off
        player.repeatMode = .none

        let error = await withCheckedContinuation { continuation in
            player.prepareToPlay { continuation.resume(returning: $0) }
        }
        guard latestPlay.withLock({ $0 == thisPlay }) else { throw CancellationError() }
        if let error { throw HubError(appleMusic: error) }

        self.attempt = attempt
        player.play()
        refresh()
    }

    func append(_ run: PlayRun) async throws {
        guard let player = active?.player else { return }
        let descriptor = MPMusicPlayerStoreQueueDescriptor(storeIDs: run.items.map(\.source.externalID))
        guard let ownPlayer = player as? MPMusicPlayerApplicationController else {
            // systemMusicPlayer.append provides no completion or error callback.
            player.append(descriptor)
            return
        }
        let latestPlay = latestPlay
        let thisPlay = latestPlay.withLock { $0 }
        let error = await withCheckedContinuation { continuation in
            ownPlayer.perform { queue in
                guard latestPlay.withLock({ $0 == thisPlay }) else { return }
                queue.insert(descriptor, after: queue.items.last)
            } completionHandler: { _, error in
                continuation.resume(returning: error)
            }
        }
        if let error { throw HubError(appleMusic: error) }
    }

    func stop() {
        latestPlay.withLock { $0 = nil }
        attempt = nil
        active?.player.stop()
        session.releaseMusic()
    }

    var isSounding: Bool { player.playbackState == .playing }

    func pause() { player.pause() }
    func resume() throws {
        try claimAudio(for: active?.choice ?? choice())
        player.play()
    }
    func seek(to seconds: TimeInterval) { player.currentPlaybackTime = seconds }
    func next() { player.skipToNextItem() }
    func previous() { player.skipToPreviousItem() }

    private var player: MPMusicPlayerController { active?.player ?? activate(choice()) }

    // MARK: - Audio

    private func claimAudio(for choice: PlayerChoice) throws {
        guard calls.calls.allSatisfy(\.hasEnded) else { throw HubError(.audioBusy) }
        // Only claim our AVAudioSession for applicationQueuePlayer; systemMusicPlayer manages its own.
        guard choice == .ownPlayer else { return }
        try session.claimForMusic()
    }

    // MARK: - Player

    private func activate(_ choice: PlayerChoice) -> MPMusicPlayerController {
        if let active, active.choice == choice { return active.player }
        if let active {
            observers.forEach(NotificationCenter.default.removeObserver)
            active.player.endGeneratingPlaybackNotifications()
            active.player.stop()
            if active.choice == .ownPlayer { session.releaseMusic() }
        }
        let player: MPMusicPlayerController = switch choice {
        case .ownPlayer: .applicationQueuePlayer
        case .musicApp: .systemMusicPlayer
        }
        let names: [Notification.Name] = [
            .MPMusicPlayerControllerPlaybackStateDidChange,
            .MPMusicPlayerControllerNowPlayingItemDidChange,
        ]
        observers = names.map { name in
            NotificationCenter.default.addObserver(forName: name, object: player, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.refresh() }
            }
        }
        player.beginGeneratingPlaybackNotifications()
        active = (choice, player)
        return player
    }

    func refresh() {
        guard let attempt, let player = active?.player else { return }
        let state: RailReport.State = switch player.playbackState {
        case .playing, .seekingForward, .seekingBackward: .playing
        case .paused: .paused
        case .interrupted: .interrupted
        case .stopped: .stopped
        @unknown default: .stopped
        }
        let item = player.nowPlayingItem
        let index = player.indexOfNowPlayingItem
        let position = player.currentPlaybackTime
        onReport?(RailReport(
            attempt: attempt,
            state: state,
            externalID: item?.catalogID ?? "",
            title: item?.title ?? "",
            artist: item?.artist ?? "",
            index: index == NSNotFound ? nil : index + queueOffset,
            position: position.isFinite ? max(0, position) : 0))
    }
}

/// Resolves a PlayRun into store IDs. Because startItemID matches by ID, slice from startIndex
/// when the starting song also appears earlier in the run.
struct StoreQueue: Equatable {
    let storeIDs: [String]
    let startID: String
    let offset: Int

    init(_ run: PlayRun) {
        let ids = run.items.map(\.source.externalID)
        let start = Int(run.startIndex)
        startID = ids[start]
        offset = ids.firstIndex(of: startID) == start ? 0 : start
        storeIDs = Array(ids[offset...])
    }
}

extension MPMediaItem {
    /// The Apple Music catalog id, or nil for an upload.
    var catalogID: String? {
        playbackStoreID.isEmpty || playbackStoreID == "0" ? nil : playbackStoreID
    }
}
