import Foundation
import Security

/// Stores `Pairing` in the Keychain with `AfterFirstUnlockThisDeviceOnly` so background reconnects
/// work while locked and credentials never leave this device.
struct PairingStore {
    var service = Bundle.main.bundleIdentifier! + ".pairing"

    var deleteItem: (CFDictionary) -> OSStatus = { SecItemDelete($0) }

    private var item: [CFString: Any] {
        [kSecClass: kSecClassGenericPassword, kSecAttrService: service, kSecAttrAccount: "hub"]
    }

    /// Returns nil if unpaired. Throws `phoneLocked` before the first unlock after a restart, when
    /// the Keychain cannot be read.
    func load() throws(HubError) -> Pairing? {
        var query = item
        query[kSecReturnData] = true
        var found: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &found)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = found as? Data else { throw HubError(keychain: status) }
        return try Self.decode(data)
    }

    static func decode(_ data: Data) throws(HubError) -> Pairing {
        do { return try JSONDecoder().decode(Pairing.self, from: data) }
        catch { throw HubError(.keychain, cause: error) }
    }

    func save(_ pairing: Pairing) throws {
        let values: [CFString: Any] = [
            kSecValueData: try JSONEncoder().encode(pairing),
            kSecAttrAccessible: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
        ]
        // Update in place so the existing pairing stays intact if saving fails.
        var status = SecItemUpdate(item as CFDictionary, values as CFDictionary)
        if status == errSecItemNotFound {
            status = SecItemAdd(item.merging(values) { $1 } as CFDictionary, nil)
        }
        guard status == errSecSuccess else {
            throw HubError(keychain: status)
        }
    }

    func clear() throws(HubError) {
        let status = deleteItem(item as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw HubError(keychain: status) }
    }
}
