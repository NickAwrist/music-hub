import AVFAudio

/// Observes AVAudioSession interruption, route change, and media-services reset notifications.
@MainActor
final class SoundWatch {
    enum Sign {
        case taken
        case mayHaveChanged(String)
        case reset
    }

    private var observers: [any NSObjectProtocol] = []

    init(onSign: @escaping @MainActor (Sign) -> Void) {
        func on(_ name: Notification.Name, _ sign: @escaping @Sendable (Notification) -> Sign) {
            observers.append(NotificationCenter.default.addObserver(forName: name, object: nil, queue: .main) { note in
                let sign = sign(note)
                MainActor.assumeIsolated { onSign(sign) }
            })
        }
        on(AVAudioSession.interruptionNotification) { note in
            let type = (note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt)
                .flatMap(AVAudioSession.InterruptionType.init)
            return type == .began ? .taken : .mayHaveChanged("the interruption ended")
        }
        on(AVAudioSession.routeChangeNotification) { _ in .mayHaveChanged("the audio route changed") }
        on(AVAudioSession.mediaServicesWereResetNotification) { _ in .reset }
        if #available(iOS 27.0, *) {
            // Delivered even when no interruption-ended notification arrives.
            on(AVAudioSession.didBecomeInactiveNotification) { _ in .mayHaveChanged("the audio session ended") }
            on(AVAudioSession.resumptionRecommendationNotification) { _ in .mayHaveChanged("iOS recommended resuming") }
        }
    }

    isolated deinit { observers.forEach(NotificationCenter.default.removeObserver) }
}
