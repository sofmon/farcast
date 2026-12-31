/// The only addresses the wizard hands to the operator's own browser: fixed,
/// with no project, account or instance in any of them (§4 S4, §6).
public enum ConsoleAddress: String, Sendable, Equatable, Hashable, CaseIterable {
    /// Cloud Shell, with its terminal alone. Its ephemeral mode would keep
    /// the setup out of the shell's history, and stays out of the address
    /// until a walk shows a setup end complete in it (Q2; §4 S4, the note of
    /// 2026-12-27).
    case cloudShell = "https://shell.cloud.google.com/?show=terminal"
    case billing = "https://console.cloud.google.com/billing"
    case projects = "https://console.cloud.google.com/cloud-resource-manager"
}

/// Hands an address to the operator's browser. It takes one of the wizard's
/// own and no other, so nothing that farcast, a provider or a paste says can
/// become a page that FarCast opens.
@MainActor
public protocol AddressOpener {
    /// Whether the system took the address. Where it did not, the operator is
    /// shown the address, to open it themselves.
    func open(_ address: ConsoleAddress) -> Bool
}
