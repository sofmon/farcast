#if os(macOS)
import AppKit
import FarSightCore

/// The operator's own browser, the one macOS opens a web address with. This
/// is the only place where the app hands an address to the system. The
/// install wizard's window takes it once it runs farcast; the prototype opens
/// nothing.
struct SystemAddressOpener: AddressOpener {
    func open(_ address: ConsoleAddress) -> Bool {
        guard let url = URL(string: address.rawValue) else { return false }
        return NSWorkspace.shared.open(url)
    }
}
#endif
