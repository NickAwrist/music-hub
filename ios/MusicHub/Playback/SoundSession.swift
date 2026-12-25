import AVFAudio

/// Coordinates the shared AVAudioSession between background silence (`.mixWithOthers`)
/// and in-app playback (exclusive).
@MainActor
final class SoundSession {
    private let errors: ErrorHandler
    init(errors: ErrorHandler) { self.errors = errors }
    private let session = AVAudioSession.sharedInstance()
    private var hasSilence = false
    private var hasMusic = false

    func claimForMusic() throws(HubError) {
        hasMusic = true
        do throws(HubError) {
            try apply()
        } catch {
            hasMusic = false
            throw error
        }
    }

    func claimForSilence() throws(HubError) {
        hasSilence = true
        try apply()
    }

    func releaseMusic() {
        guard hasMusic else { return }
        hasMusic = false
        release()
    }

    func releaseSilence() {
        guard hasSilence else { return }
        hasSilence = false
        release()
    }

    private func release() {
        do {
            if hasSilence || hasMusic { try apply() }
            else { try session.setActive(false, options: .notifyOthersOnDeactivation) }
        } catch {
            errors.handle((error as? HubError) ?? HubError(audioSession: error), during: "Releasing audio")
        }
    }

    private func apply() throws(HubError) {
        do {
            let options: AVAudioSession.CategoryOptions = hasMusic ? [] : .mixWithOthers
            if session.category != .playback || session.categoryOptions != options {
                try session.setCategory(.playback, options: options)
            }
            try session.setActive(true)
        } catch {
            throw HubError(audioSession: error)
        }
    }
}
