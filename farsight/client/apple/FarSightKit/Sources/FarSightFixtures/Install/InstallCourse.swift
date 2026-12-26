/// A course of events the prototype plays: what the provider and the cluster
/// do while the operator goes through the wizard. Each trouble meets the
/// first install that comes to it; one that passes does so when tried again.
public enum InstallCourse: String, Sendable, Equatable, Hashable, CaseIterable, Identifiable {
    case smooth
    case slowCertificates
    case neverSettles
    case anotherSetup
    case readerRefused
    case planChanges
    case createUnfinished
    case createFails
    case clusterUnreachable
    case storageLate
    case unfinishedInstalls
    /// The app has not been told yet which copy of farcast to use, and shows
    /// what it found on a made-up Mac.
    case noFarcast

    public var id: String { rawValue }

    /// In the operator's words, for the prototype's menu.
    public var title: String {
        switch self {
        case .smooth: "Everything goes well"
        case .slowCertificates: "Google takes a while to accept the certificates"
        case .neverSettles: "Google does not accept the setup in time"
        case .anotherSetup: "Google holds another setup"
        case .readerRefused: "Google refuses this Mac at the cost question"
        case .planChanges: "Something changes before you confirm"
        case .createUnfinished: "The cluster is not ready in time"
        case .createFails: "The cluster fails"
        case .clusterUnreachable: "The cluster is made but cannot be reached"
        case .storageLate: "DataSphere does not answer in time"
        case .unfinishedInstalls: "Unfinished installs are on this Mac"
        case .noFarcast: "FarCast must first be shown where farcast is"
        }
    }
}
