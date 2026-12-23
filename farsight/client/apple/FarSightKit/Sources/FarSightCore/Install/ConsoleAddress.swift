/// The only addresses the wizard hands to the operator's own browser: fixed,
/// with no project, account or instance in any of them (§4 S4, §6).
public enum ConsoleAddress: String, Sendable, Equatable, Hashable, CaseIterable {
    /// Cloud Shell, in its ephemeral mode with its terminal alone: whether
    /// the setup runs whole there is for a free walk to say (Q2, W8).
    case cloudShell = "https://shell.cloud.google.com/?ephemeral=true&show=terminal"
    case billing = "https://console.cloud.google.com/billing"
    case projects = "https://console.cloud.google.com/cloud-resource-manager"
}
