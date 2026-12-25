import Foundation

/// Executes incoming hub commands at most once and reports results through `HubReporter`.
@MainActor
final class CommandRunner {
    private let deviceID: String
    private let player: Player
    private let library: any LibraryPlaylists
    private let store: CommandStore
    private let reporter: HubReporter
    private let log: ConnectionLog
    private let errors: ErrorHandler
    private var working: [String: (task: Task<Void, Never>, interim: ResultReport?)] = [:]

    init(
        deviceID: String, player: Player, library: any LibraryPlaylists,
        store: CommandStore, reporter: HubReporter, log: ConnectionLog, errors: ErrorHandler
    ) {
        self.deviceID = deviceID
        self.player = player
        self.library = library
        self.store = store
        self.reporter = reporter
        self.log = log
        self.errors = errors
    }

    func handle(_ command: DeviceCommand) {
        let name = "#\(command.sequence) \(command.kind)"
        if let running = working[command.id] {
            log.add("\(name) came again while in progress")
            if let interim = running.interim { reporter.sendInterim(interim) }
            return
        }
        switch store.known(command.id) {
        case .unavailable(let error):
            reporter.sendInterim(report(command, CommandOutcome(error)))
            return
        case .finished:
            log.add("\(name) came again, first answer sent again")
            reporter.sendAgain(command.id)
            return
        case .unfinished:
            finish(command, name, CommandOutcome(HubError(.cutShort)))
            return
        case .new:
            break
        }

        let isOldPlay = command.isPlay && command.sequence < store.lastPlaySequence
        do { try store.begin(command) }
        catch {
            errors.handle(error, during: "Recording command")
            reporter.sendInterim(report(command, CommandOutcome(error)))
            return
        }
        if command.hasExpiresAt, command.expiresAt.date < .now {
            finish(command, name, CommandOutcome(.expired, "The command came too late."))
            return
        }
        if isOldPlay {
            finish(command, name, CommandOutcome(.superseded, "A newer song was asked for."))
            return
        }

        log.add("\(name) received")
        let received = ContinuousClock.now
        let task = Task {
            guard !Task.isCancelled else { return }
            let result = await perform(command, name)
            guard !Task.isCancelled else { return }
            working[command.id] = nil
            finish(command, name, result, took: ContinuousClock.now - received)
        }
        working[command.id] = (task, nil)
    }

    func close() {
        for running in working.values { running.task.cancel() }
        working.removeAll()
        player.close()
    }

    private struct Answer {
        var outcome: CommandOutcome
        var payload: ResultReport.OneOf_Payload?

        init(_ outcome: CommandOutcome, _ payload: ResultReport.OneOf_Payload? = nil) {
            self.outcome = outcome
            self.payload = payload
        }

        init(_ change: LibraryChange) {
            self.init(CommandOutcome(.done, change.note), .playlistContents(change.contents))
        }
    }

    private func perform(_ command: DeviceCommand, _ name: String) async -> Answer {
        do {
            switch command.action {
            case .play(let run) where !run.afterCommandID.isEmpty:
                return Answer(await player.queue(run, commandID: command.id))
            case .play(let run):
                return Answer(await player.play(run, commandID: command.id) { [self] in
                    log.add("\(name) waiting for audio")
                    let interim = report(command, CommandOutcome(
                        .waitingForAudio, ErrorHandler.audioWait))
                    working[command.id]?.interim = interim
                    reporter.sendInterim(interim)
                })
            case .control(let control):
                return Answer(player.control(control.action))
            case .listLibrary:
                let playlists = try await library.list()
                return Answer(
                    CommandOutcome(.done),
                    .libraryPlaylists(.with { $0.playlists = playlists }))
            case .readLibraryPlaylist(let read):
                let contents = try await library.read(read.externalID)
                return Answer(CommandOutcome(.done), .playlistContents(contents))
            case .createLibraryPlaylist(let create):
                return Answer(try await library.create(name: create.name, catalogIDs: create.catalogIds))
            case .addToLibraryPlaylist(let add):
                return Answer(try await library.add(add.catalogIds, to: add.externalID))
            case nil:
                return Answer(CommandOutcome(HubError(.unknownCommand)))
            }
        } catch {
            return Answer(CommandOutcome(error))
        }
    }

    private func finish(_ command: DeviceCommand, _ name: String, _ outcome: CommandOutcome) {
        finish(command, name, Answer(outcome), took: .zero)
    }

    private func finish(_ command: DeviceCommand, _ name: String, _ answer: Answer, took: Duration) {
        let time = took.formatted(.units(allowed: [.seconds], fractionalPart: .show(length: 1)))
        let line = "\(name) \(answer.outcome.status.name) in \(time)"
        if let error = answer.outcome.error {
            errors.handle(error, during: line)
        } else {
            log.add(answer.outcome.message.isEmpty ? line : "\(line): \(answer.outcome.message)")
        }
        var result = report(command, answer.outcome)
        result.payload = answer.payload
        reporter.sendFinished(result)
    }

    private func report(_ command: DeviceCommand, _ outcome: CommandOutcome) -> ResultReport {
        .with {
            $0.deviceID = deviceID
            $0.commandID = command.id
            $0.status = outcome.status
            $0.message = outcome.message
        }
    }
}

private extension DeviceCommand {
    var isPlay: Bool {
        if case .play = action { true } else { false }
    }

    var kind: String {
        switch action {
        case .play(let run): run.afterCommandID.isEmpty ? "play" : "queue"
        case .control(let control): "\(control.action)"
        case .listLibrary: "list library"
        case .readLibraryPlaylist: "read playlist"
        case .createLibraryPlaylist: "create playlist"
        case .addToLibraryPlaylist: "add to playlist"
        case nil: "unknown command"
        }
    }
}

private extension CommandStatus {
    var name: String {
        switch self {
        case .done: "done"
        case .expired: "expired"
        case .superseded: "replaced"
        case .waitingForAudio: "waiting for audio"
        case .notAllowed: "not allowed"
        case .unavailable: "unavailable"
        case .failed: "failed"
        case .unspecified, .UNRECOGNIZED: "unknown"
        }
    }
}
