import Foundation

enum CoverRequest {
    static func make(_ url: URL, pairing: Pairing?) -> URLRequest? {
        if let scheme = url.scheme {
            guard ["https", "http"].contains(scheme.lowercased()), url.host != nil else { return nil }
            return URLRequest(url: url)
        }
        guard let pairing, url.absoluteString.wholeMatch(of: /\/covers\/[a-zA-Z0-9_-]+\.(jpg|jpeg|png)/) != nil
        else { return nil }
        var request = URLRequest(url: pairing.address.appendingPathComponent(String(url.absoluteString.dropFirst())))
        request.setValue("Bearer \(pairing.deviceKey)", forHTTPHeaderField: "Authorization")
        return request
    }
}

final class NoCoverRedirect: NSObject, URLSessionTaskDelegate {
    func urlSession(
        _ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void
    ) {
        completionHandler(nil)
    }
}
