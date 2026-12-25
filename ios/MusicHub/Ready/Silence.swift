import AVFAudio

@MainActor
protocol Silence: AnyObject {
    var isPlaying: Bool { get }
    func start() throws(HubError)
    func stop()
}

/// Loops silent PCM audio with `.mixWithOthers` so iOS keeps the app active without pausing other audio
/// or appearing on the lock screen or in CarPlay.
@MainActor
final class LoopedSilence: Silence {
    private let session: SoundSession
    private var player: AVAudioPlayer?

    init(session: SoundSession) { self.session = session }

    var isPlaying: Bool { player?.isPlaying == true }

    /// Recreate AVAudioPlayer each time so media-services resets do not leave a dead instance.
    func start() throws(HubError) {
        player?.stop()
        try session.claimForSilence()
        do {
            let player = try AVAudioPlayer(data: Self.wave)
            player.numberOfLoops = -1
            guard player.play() else { throw HubError(.audioRefused) }
            self.player = player
        } catch {
            throw error as? HubError ?? HubError(audioSession: error)
        }
    }

    func stop() {
        player?.stop()
        player = nil
        session.releaseSilence()
    }

    /// Ten seconds of 16-bit mono zeros.
    static let wave: Data = {
        let rate: UInt32 = 44_100
        let bytes = rate * 2 * 10
        var data = Data()
        func add<Number: FixedWidthInteger>(_ number: Number) {
            withUnsafeBytes(of: number.littleEndian) { data.append(contentsOf: $0) }
        }
        data.append(contentsOf: "RIFF".utf8)
        add(36 + bytes)
        data.append(contentsOf: "WAVEfmt ".utf8)
        add(UInt32(16))
        add(UInt16(1))
        add(UInt16(1))
        add(rate)
        add(rate * 2)
        add(UInt16(2))
        add(UInt16(16))
        data.append(contentsOf: "data".utf8)
        add(bytes)
        data.append(Data(count: Int(bytes)))
        return data
    }()
}
