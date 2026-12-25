import AVFoundation
import SwiftUI

enum ScannerState {
    case waiting, scanning, denied, unavailable

    mutating func recoveredAccess(_ granted: Bool) -> Bool {
        guard self == .denied, granted else { return false }
        self = .waiting
        return true
    }

    func shouldPrepare(manual: Bool, problem: String?) -> Bool {
        !manual && problem == nil && self != .denied
    }
}

struct PairingView: View {
    @Bindable var pairing: PairingModel
    @Environment(\.scenePhase) private var phase
    @ScaledMetric(relativeTo: .title2) private var boxHeight: CGFloat = 56
    @FocusState private var field: Field?
    private enum Field { case address, code }
    @State private var manual = false
    @State private var scanner = ScannerState.waiting
    private var unavailable: Bool { scanner == .denied || scanner == .unavailable }
    private var denied: Bool { scanner == .denied }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            if !manual {
                ZStack {
                    if !unavailable { Color.black.opacity(0.8) }
                    #if DEBUG && targetEnvironment(simulator)
                        if DemoRail.enabled { DeskCamera() }
                    #endif
                    if scanner == .scanning && phase == .active && !pairing.isPairing && pairing.problem == nil {
                        CodeScanner { text in
                            scanner = .waiting
                            Task { await pairing.use(scanned: text) }
                        } onFailure: { error in
                            scanner = .unavailable
                            pairing.show(error)
                        }
                    }
                    if unavailable {
                        Label("Camera unavailable", systemImage: "video.slash")
                            .font(.headline).padding().background(.regularMaterial, in: .capsule)
                    } else if scanner != .scanning && pairing.problem != nil {
                        Button("Scan Again") {
                            pairing.clearProblem()
                            scanner = .scanning
                        }.buttonStyle(.borderedProminent)
                    } else if scanner != .scanning && !demo {
                        ProgressView().tint(.white).accessibilityLabel("Opening camera")
                    }
                }.frame(maxWidth: .infinity).frame(height: unavailable ? 108 : 268).clipShape(.rect(cornerRadius: 28))
                    .overlay {
                        if !unavailable { ScanCorners() }
                    }
            }
            SceneTitle(manual ? "Enter the Code" : "Connect Your Server")
            if manual || unavailable {
                Text("Run `hub pair` on your server for the address and six-digit code.")
            } else {
                Text("Run `hub pair` on your server, then point the camera at the code.")
            }
            if manual { fields }
            if let problem = pairing.problem, !denied || manual {
                Text(problem).font(.callout)
            }
            if manual {
                SceneButton("Connect", busy: pairing.isPairing) {
                    field = nil
                    Task { await pairing.connect() }
                }.disabled(pairing.address.isEmpty || pairing.code.count != 6)
                if !unavailable {
                    Button("Scan Instead") {
                        field = nil
                        manual = false
                        pairing.clearProblem()
                    }.sceneLink()
                }
            } else if pairing.isPairing {
                ProgressView("Connecting…")
            } else {
                if denied {
                    Link("Allow Camera in Settings", destination: URL(string: UIApplication.openSettingsURLString)!)
                }
                Button("Enter Code Instead") {
                    manual = true
                    pairing.clearProblem()
                    field = .address
                }.sceneLink()
            }
        }
        .task(id: phase == .active ? manual : nil) {
            guard !demo, phase == .active, !pairing.isPairing else { return }
            let granted = AVCaptureDevice.authorizationStatus(for: .video) == .authorized
            if scanner.recoveredAccess(granted), !manual { pairing.clearProblem() }
            guard scanner.shouldPrepare(manual: manual, problem: pairing.problem) else { return }
            do {
                try await CodeScanner.prepare()
                if !Task.isCancelled {
                    scanner = .scanning
                }
            } catch {
                if !Task.isCancelled {
                    scanner = HubError(error).reason == .phone(.cameraNotAllowed) ? .denied : .unavailable
                    pairing.show(error)
                }
            }
        }
        .background {
            if manual {
                LinearGradient(
                    colors: [.clear, Color(uiColor: .systemBackground).opacity(0.97)],
                    startPoint: .top, endPoint: UnitPoint(x: 0.5, y: 0.25)
                )
                .padding(.horizontal, -24).padding(.top, -120).padding(.bottom, -32)
            }
        }
    }

    private var demo: Bool {
        #if DEBUG && targetEnvironment(simulator)
            DemoRail.enabled
        #else
            false
        #endif
    }

    private var fields: some View {
        VStack(spacing: 16) {
            TextField("Server address", text: $pairing.address, prompt: Text(verbatim: "music.example.com"))
                .keyboardType(.URL).textContentType(.URL).textInputAutocapitalization(.never)
                .autocorrectionDisabled().padding().pairingField(active: field == .address)
                .focused($field, equals: .address).submitLabel(.next).onSubmit { field = .code }
            TextField("", text: $pairing.code).accessibilityLabel("Six-digit code")
                .accessibilityValue(Text(verbatim: pairing.code.map(String.init).joined(separator: ", ")))
                .textContentType(.oneTimeCode).keyboardType(.numberPad)
                .foregroundStyle(.clear).tint(.clear)
                .focused($field, equals: .code)
                .frame(height: max(56, boxHeight))
                .overlay {
                    HStack(spacing: 8) {
                        ForEach(0..<6) { index in
                            let active = field == .code && index == min(5, pairing.code.count)
                            Text(String(pairing.code.dropFirst(index).prefix(1)))
                                .font(.title2.monospacedDigit().bold()).lineLimit(1).minimumScaleFactor(0.5)
                                .frame(maxWidth: .infinity, maxHeight: .infinity)
                                .pairingField(active: active)
                        }
                    }.allowsHitTesting(false).accessibilityHidden(true)
                }
                .onChange(of: pairing.code) { _, value in
                    pairing.code = String(value.filter { $0.isASCII && $0.isNumber }.prefix(6))
                }
        }.disabled(pairing.isPairing)
    }
}

extension View {
    fileprivate func pairingField(active: Bool) -> some View {
        let shape = RoundedRectangle(cornerRadius: 12)
        return background(Color(uiColor: .secondarySystemBackground), in: shape)
            .overlay {
                shape.stroke(active ? Color.accentColor : .secondary.opacity(0.65), lineWidth: active ? 2 : 1)
            }
    }
}
