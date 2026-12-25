import Foundation

/// Persisted server credentials. `deviceKey` is secret and must stay only in the Keychain and
/// request headers.
struct Pairing: Codable, Equatable, Sendable {
    var address: URL
    var deviceID: String
    var deviceKey: String
}

/// `musichub://pair?url=<address>&code=<code>`, as printed and drawn by `hub pair`.
struct PairingLink: Equatable {
    var address: URL
    var code: String

    init(address: URL, code: String) {
        self.address = address
        self.code = code
    }

    init?(_ url: URL) {
        guard url.scheme?.lowercased() == "musichub", url.host() == "pair",
            let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems,
            let address = items.first(where: { $0.name == "url" })?.value.flatMap(Self.address),
            let code = items.first(where: { $0.name == "code" })?.value.flatMap(Self.code)
        else { return nil }
        self.address = address
        self.code = code
    }

    /// Parses user input, including bare hostnames (defaulting to `https://`), into a base origin URL.
    static func address(_ text: String) -> URL? {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let full = text.contains("://") ? text : "https://\(text)"
        guard let parts = URLComponents(string: full),
            let scheme = parts.scheme?.lowercased(), ["https", "http"].contains(scheme),
            let host = parts.host, !host.isEmpty, !host.contains(" ")
        else { return nil }
        var base = URLComponents()
        base.scheme = scheme
        base.host = host
        base.port = parts.port
        return base.url
    }

    static func code(_ text: String) -> String? {
        let digits = text.filter { !$0.isWhitespace }
        return digits.count == 6 && digits.allSatisfy { ("0"..."9").contains($0) } ? digits : nil
    }
}
