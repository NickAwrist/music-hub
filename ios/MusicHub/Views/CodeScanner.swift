import AVFoundation
import SwiftUI
import VisionKit

struct CodeScanner: UIViewControllerRepresentable {
    let onScan: (String) -> Void
    let onFailure: (HubError) -> Void

    /// Checks scanner support and requests camera access, throwing `HubError` on failure.
    static func prepare() async throws(HubError) {
        guard DataScannerViewController.isSupported else { throw HubError(.cannotScan) }
        guard await AVCaptureDevice.requestAccess(for: .video) else { throw HubError(.cameraNotAllowed) }
        guard DataScannerViewController.isAvailable else { throw HubError(.cameraUnavailable) }
    }

    func makeUIViewController(context: Context) -> DataScannerViewController {
        let scanner = DataScannerViewController(
            recognizedDataTypes: [.barcode(symbologies: [.qr])], isHighlightingEnabled: true)
        scanner.delegate = context.coordinator
        do {
            try scanner.startScanning()
        } catch {
            // Defer state mutation until after the current SwiftUI view update pass.
            Task { onFailure(HubError(.cameraUnavailable, cause: error)) }
        }
        return scanner
    }

    func updateUIViewController(_ scanner: DataScannerViewController, context: Context) {}

    static func dismantleUIViewController(_ scanner: DataScannerViewController, coordinator: Coordinator) {
        scanner.stopScanning()
    }

    func makeCoordinator() -> Coordinator { Coordinator(onScan: onScan) }

    @MainActor
    final class Coordinator: NSObject, DataScannerViewControllerDelegate {
        private let onScan: (String) -> Void
        private var isDone = false

        init(onScan: @escaping (String) -> Void) { self.onScan = onScan }

        func dataScanner(
            _ scanner: DataScannerViewController, didAdd added: [RecognizedItem], allItems: [RecognizedItem]
        ) {
            for case .barcode(let code) in added where !isDone {
                guard let text = code.payloadStringValue else { continue }
                isDone = true
                onScan(text)
            }
        }
    }
}
