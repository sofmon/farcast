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
    /// The yes itself fails, before anything is made.
    case refusedAtOnce
    case createUnfinished
    case createFails
    case clusterUnreachable
    /// The cluster and the tunnel come up, and TechnoCore does not.
    case kernelStalls
    case storageLate
    /// All of it is made, and farcast could not open the storage.
    case storageLocked
    /// The run ends while it opens the storage, and its answer never
    /// arrives.
    case openingStops
    /// A removal stops half way: an install's before it erased all of it, a
    /// FarCast's after its cluster was deleted.
    case removalStops
    /// A removal is done, and its answer never arrives.
    case removalUnheard
    /// The storage of a FarCast to be removed holds data, and its plan says
    /// so.
    case dataStored
    /// It holds data that nobody could count for the plan, so the removal is
    /// refused before it deletes anything.
    case dataUncounted
    /// Something is stored while the removal runs, and farcast finds it once
    /// the cluster is gone.
    case dataFoundLate
    /// Something is already in the first place chosen for a copy of the storage
    /// keys.
    case copyPlaceTaken
    /// The first copy of the storage keys cannot be written whole.
    case copyFails
    case unfinishedInstalls
    /// Another farcast is at work: on an install that is listed so from the
    /// start, and on whatever is agreed to first under a name after it. It
    /// ends well each time, and does what was asked of the one refused.
    case anotherAtWork
    /// FarCasts that this Mac lists and cannot simply finish: made with a
    /// key that Google made, or on another Mac; and two that an entry beside
    /// them must not hide.
    case madeElsewhere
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
        case .refusedAtOnce: "Google cannot be reached when you say yes"
        case .createUnfinished: "The cluster is not ready in time"
        case .createFails: "The cluster fails"
        case .clusterUnreachable: "The cluster is made but cannot be reached"
        case .kernelStalls: "TechnoCore does not start in time"
        case .storageLate: "DataSphere does not answer in time"
        case .storageLocked: "DataSphere stays locked"
        case .openingStops: "The answer is lost while DataSphere is opened"
        case .removalStops: "A removal stops half way"
        case .removalUnheard: "The answer of a removal is lost"
        case .dataStored: "A FarCast to be removed has stored data"
        case .dataUncounted: "Nobody can count what a FarCast to be removed has stored"
        case .dataFoundLate: "Stored data is found while a FarCast is removed"
        case .copyPlaceTaken: "The place for a copy of the storage keys is taken"
        case .copyFails: "A copy of the storage keys fails"
        case .unfinishedInstalls: "Unfinished installs are on this Mac"
        case .anotherAtWork: "Another farcast is at work at the same time"
        case .madeElsewhere: "FarCasts here were made on another Mac, or another way"
        case .noFarcast: "FarCast must first be shown where farcast is"
        }
    }
}
