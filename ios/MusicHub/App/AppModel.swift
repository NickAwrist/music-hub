import MediaPlayer
import Observation
import UIKit

@MainActor
@Observable
final class AppModel {
    enum Step { case welcome, reveal, denied, connect, connected, playlists, locked, overview, server, music, landing }
    var step: Step?
    var configuring = false
    var hasMusic: Bool { musicPermission == .authorized }
    #if DEBUG && targetEnvironment(simulator)
    private let tour = DemoRail.enabled && CommandLine.arguments.contains("-tour")
    #endif
    var serverName: String { pairing?.address.host() ?? "your server" }
    var connected: Bool { session?.link.status == .connected }
    let player: Player
    let log: ConnectionLog
    private(set) var pairing: Pairing?
    private(set) var session: HubSession?
    private(set) var onboarding: PairingModel?
    /// Incoming deep link awaiting user confirmation before pairing.
    var offeredLink: PairingLink?
    var problem: String?
    @ObservationIgnored private var acceptedLink: PairingLink?
    private(set) var musicPermission = MPMediaLibrary.authorizationStatus()
    let stayReady: StayReady
    var wantsStayReady: Bool {
        didSet {
            UserDefaults.standard.set(!wantsStayReady, forKey: Self.stayReadyOffKey)
            updateStayReady()
        }
    }
    /// Applies from the next song on.
    var playerChoice: AppleMusicRail.PlayerChoice {
        didSet {
            UserDefaults.standard.set(playerChoice.rawValue, forKey: Self.choiceKey)
            log.add("Player changed to \(playerChoice.logName)")
        }
    }

    private static let choiceKey = "applePlayer"
    private static let stayReadyOffKey = "stayReadyOff"
    @ObservationIgnored private var pairingStore = PairingStore()
    @ObservationIgnored private let commands: CommandStore
    @ObservationIgnored private let library = AppleMusicLibrary()
    @ObservationIgnored private var network: NetworkWatch?
    @ObservationIgnored private var sound: SoundWatch?
    @ObservationIgnored private var lock: [any NSObjectProtocol] = []

    init(folder: URL = .applicationSupportDirectory) {
        playerChoice = Self.savedChoice()
        log = ConnectionLog(file: folder.appending(path: "connection-log.json"))
        let errors = ErrorHandler(log: log)
        do { try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true) }
        catch { problem = errors.handle(HubError(.storage, cause: error), during: "Creating the app folder").sentence }
        commands = CommandStore(file: folder.appending(path: "commands.json"), errors: errors)
        let session = SoundSession(errors: errors)
        var music: any Rail = AppleMusicRail(session: session, choice: Self.savedChoice)
        #if DEBUG && targetEnvironment(simulator)
        if DemoRail.enabled { music = DemoRail() }
        if tour || (DemoRail.enabled && CommandLine.arguments.contains("-resume-tour")) { pairingStore.service += ".simulator-tour" }
        #endif
        player = Player(rails: [music])
        wantsStayReady = !UserDefaults.standard.bool(forKey: Self.stayReadyOffKey)
        stayReady = StayReady(silence: LoopedSilence(session: session), log: log, extraTime: BackgroundTime())
        log.context = { [weak self] in
            let place = UIApplication.shared.applicationState == .background ? "behind" : "in front"
            return "\(place), \(self?.playerChoice.logName ?? "")"
        }
    }

    private static func savedChoice() -> AppleMusicRail.PlayerChoice {
        UserDefaults.standard.string(forKey: choiceKey).flatMap(AppleMusicRail.PlayerChoice.init) ?? .musicApp
    }

    func start() {
        log.add("App started")
        network = NetworkWatch { [weak self] in
            self?.session?.link.reconnect(because: "the network changed")
        }
        stayReady.onWake = { [weak self] in
            self?.session?.link.reconnectIfStale(because: "the app was stopped for a while")
        }
        sound = SoundWatch { [weak self] in self?.heard($0) }
        lock = [
            (UIApplication.protectedDataWillBecomeUnavailableNotification, "Phone locked"),
            (UIApplication.protectedDataDidBecomeAvailableNotification, "Phone unlocked"),
        ].map { name, text in
            NotificationCenter.default.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated {
                    self?.log.add(text)
                    self?.openSaved()
                }
            }
        }
        #if DEBUG && targetEnvironment(simulator)
        if tour {
            musicPermission = .notDetermined
            onboard()
            return
        }
        #endif
        openSaved()
    }

    /// Loads the saved pairing. Before first unlock after reboot the Keychain is unavailable,
    /// so this is retried on unlock and foreground entry.
    private func openSaved() {
        guard session == nil, onboarding == nil else { return }
        do throws(HubError) {
            if let saved = try pairingStore.load() { open(saved) } else { onboard() }
        } catch {
            let sentence = ErrorHandler(log: log).handle(error, during: "Reading the pairing").sentence
            if error.reason != .phone(.phoneLocked) { onboard(problem: sentence) }
        }
    }

    func cameToFront() {
        log.add("App came to the front")
        #if DEBUG && targetEnvironment(simulator)
        if !tour { musicPermission = MPMediaLibrary.authorizationStatus() }
        #else
        musicPermission = MPMediaLibrary.authorizationStatus()
        #endif
        if step == .denied && hasMusic { step = .reveal }
        openSaved()
        stayReady.check(because: "the app came to the front")
        session?.link.reconnectIfStale(because: "the app came to the front")
        player.audioMayBeFree()
    }

    func wentBehind() {
        log.add("App went behind")
    }

    // MARK: - Staying ready

    private func heard(_ sign: SoundWatch.Sign) {
        switch sign {
        case .taken:
            stayReady.interrupted(by: "Another app or call is using audio.")
        case .reset:
            stayReady.mediaServicesWereReset()
        case .mayHaveChanged(let text):
            stayReady.check(because: text)
            player.audioMayBeFree()
        }
    }

    private func updateStayReady() {
        stayReady.set(wanted: wantsStayReady && pairing != nil)
    }

    // MARK: - Pairing

    func open(link url: URL) {
        guard let link = PairingLink(url) else {
            problem = ErrorHandler(log: log).handle(HubError(.badLink), during: "Opening pairing link").sentence
            return
        }
        // Ignore duplicate link deliveries from iOS because pairing codes are single-use.
        let isUsed = link == acceptedLink && (pairing != nil || onboarding?.isPairing == true)
        if !isUsed { offeredLink = link }
    }

    func configure() {
        configuring = true
        step = .overview
    }

    func leaveConfiguration() {
        onboarding?.cancel()
        onboarding = nil
        configuring = false
        step = nil
    }

    func switchServer() {
        onboard()
        step = .connect
    }

    func cancelSwitch() {
        onboarding?.cancel()
        onboarding = nil
        step = .server
    }

    func pair(with link: PairingLink) {
        acceptedLink = link
        configuring = session != nil
        switchServer()
        Task { [weak self, onboarding] in
            guard let self, onboarding === self.onboarding else { return }
            await onboarding?.use(link)
        }
    }

    func forgetServer(because problem: String? = nil) {
        do { try pairingStore.clear() }
        catch {
            self.problem = ErrorHandler(log: log).handle(error, during: "Removing the server").sentence
            return
        }
        closeSession()
        configuring = false
        commands.forgetAll()
        onboard(problem: problem)
    }

    /// Closes the live session while keeping the stored pairing intact until replaced.
    private func closeSession() {
        session?.close()
        session = nil
        pairing = nil
        updateStayReady()
    }

    private func onboard(problem: String? = nil) {
        onboarding?.cancel()
        if problem != nil || hasMusic { step = .connect }
        else { step = musicPermission == .notDetermined ? .welcome : .denied }
        onboarding = PairingModel(
            problem: problem,
            errors: ErrorHandler(log: log),
            pair: { address, code throws(HubError) in
                try await HubClient.pair(address: address, code: code, deviceName: UIDevice.current.name)
            },
            onPaired: { [weak self] pairing in
                guard let self else { return }
                try pairingStore.save(pairing)
                closeSession()
                commands.forgetAll()
                log.add("Paired")
                open(pairing)
                step = .connected
            })
    }

    private func open(_ pairing: Pairing) {
        let session = HubSession(
            pairing: pairing, deviceName: UIDevice.current.name, player: player,
            library: library, store: commands, log: log
        ) { [weak self] problem in
            self?.forgetServer(because: problem)
        }
        self.pairing = pairing
        self.session = session
        onboarding = nil
        updateStayReady()
    }

    // MARK: - Music

    /// iOS asks for music access once; later calls return the saved answer.
    func askForMusic() async {
        #if DEBUG && targetEnvironment(simulator)
        if tour {
            musicPermission = CommandLine.arguments.contains("-deny") ? .denied : .authorized
            return
        }
        #endif
        musicPermission = await MPMediaLibrary.requestAuthorization()
    }

    func phoneCovers(_ errors: ErrorHandler) async throws -> PersonalCovers {
        #if DEBUG && targetEnvironment(simulator)
        if DemoRail.enabled {
            var covers = PersonalCovers()
            if CommandLine.arguments.contains("-no-covers") { return covers }
            let limit = CommandLine.arguments.contains("-three-covers") ? 3 : 35
            for track in try await DemoLibrary.samples() {
                try Task.checkCancellation()
                await covers.load(track.preview, source: track.source, pairing: nil, errors: errors)
                if covers.records.count == limit { break }
            }
            return covers
        }
        #endif
        return try await library.samples()
    }
}

extension AppleMusicRail.PlayerChoice {
    var logName: String {
        switch self {
        case .ownPlayer: "own player"
        case .musicApp: "Music app's player"
        }
    }
}
