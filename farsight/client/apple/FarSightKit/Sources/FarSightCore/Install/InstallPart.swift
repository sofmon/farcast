/// What one yes installs, in the order of farcast's cost lines. The operator agrees to
/// all of it at once, and is shown what each part does and costs (the
/// operator's decision, 2026-12-22): a FarCast without one of them is not
/// one, so none is asked about by itself.
public enum InstallPart: Int, Sendable, Equatable, Hashable, CaseIterable, Identifiable {
    case cluster
    /// The tunnel's public address, on its load balancer.
    case address
    case fatline
    case shrike
    case technocore
    case datasphere

    public var id: Int { rawValue }

    /// The line of farcast's floor that pays for it, by farcast's name; nil
    /// for Shrike, which is counted in FatLine's.
    public var floorLine: String? {
        switch self {
        case .cluster: "cluster"
        case .address: "carrier"
        case .fatline: "fatline"
        case .shrike: nil
        case .technocore: "technocore"
        case .datasphere: "keyholder"
        }
    }

    /// farcast's word for it where a document names an instance's parts: its
    /// floor line's, and FatLine's for Shrike, which runs in FatLine's Pod
    /// and is there or missing with it. The reader has a word there too, and
    /// no part here: it is a right to look, and nothing that comes up.
    var word: String { floorLine ?? "fatline" }

    /// The parts that farcast saw up as an install ended. One that starts
    /// yet, or that is there and locked, is not among them: no warning is
    /// asked, since only this says how each of them stands.
    static func up(_ result: ResultDocument) -> Set<InstallPart> {
        Set(allCases.filter { part in result.parts.contains { $0.name == part.word && $0.state == .up } })
    }

    /// The parts an instance's listing says it has: every one that farcast
    /// does not list as missing. Only where farcast does not say are its
    /// components gone by, which are recorded before they are applied and so
    /// stand for a part whose deploy failed too.
    static func up(_ instance: InstanceListing) -> Set<InstallPart> {
        guard instance.status == .running || instance.status == .unreachable else { return [] }
        if let missing = instance.missing { return Set(allCases.filter { !missing.contains($0.word) }) }
        var up: Set<InstallPart> = [.cluster]
        if instance.components[.boundary] == true {
            up.formUnion([.address, .fatline])
            // Shrike rides FatLine's Pod and the record says nothing of it
            // by itself, so it is missing only where that is said.
            if instance.components[.monitor] != false { up.insert(.shrike) }
        }
        if instance.components[.kernel] == true { up.insert(.technocore) }
        if instance.components[.storage] == true { up.insert(.datasphere) }
        return up
    }
}

/// Something a whole FarCast has, and this one was not given.
public enum InstallLack: Sendable, Equatable, Hashable {
    case part(InstallPart)
    /// This Mac's right to look, which is no part of it.
    case reader
    /// farcast names something this build has no word for.
    case other

    /// What `result` says was not made, in the order of the parts: what
    /// farcast lists as missing, and every part it does not say is there. An
    /// install that ends so is not finished, whatever else is up.
    static func all(_ result: ResultDocument) -> [InstallLack] {
        let words = Set((result.missing ?? []) + result.parts.filter { $0.state == .missing || $0.state == .unknown }.map(\.name))
        let known = Set(InstallPart.allCases.map(\.word) + ["reader"])
        return InstallPart.allCases.filter { words.contains($0.word) }.map { .part($0) }
            + (words.contains("reader") ? [.reader] : [])
            + (words.isSubset(of: known) ? [] : [.other])
    }
}

extension InstallPart {
    /// The part that farcast makes at `phase`, said of `part`; nil where it
    /// only prepares, or is about the reader. The two are asked together:
    /// most phases come once for each of several parts.
    static func made(at phase: ProgressPhase, of part: ProgressEvent.Part?) -> InstallPart? {
        switch (phase, part) {
        case (.clusterCreate, nil), (.clusterWait, nil), (.registry, nil), (.health, nil): .cluster
        // Of an install gone on with, farcast dials the tunnel that is there
        // already, and says it of no part.
        case (.loadBalancerWait, .fatLine), (.warmUp, .fatLine), (.warmUp, nil): .address
        case (_, .fatLine): .fatline
        case (_, .shrike): .shrike
        case (_, .technoCore): .technocore
        case (_, .dataSphere): .datasphere
        case (_, .reader), (_, nil): nil
        }
    }

    /// The parts that are up once `phase`, said of `part`, is over: the last
    /// one farcast has for each. An address is up once something answers at
    /// it, and DataSphere once it is open: one that only answers holds no key
    /// yet, and stores nothing.
    static func up(after phase: ProgressPhase, of part: ProgressEvent.Part?) -> Set<InstallPart> {
        switch (phase, part) {
        case (.health, nil): [.cluster]
        case (.rolloutWait, .fatLine): [.fatline, .shrike]
        case (.warmUp, .fatLine): [.address]
        case (.rolloutWait, .technoCore): [.technocore]
        case (.storageUnseal, .dataSphere): [.datasphere]
        default: []
        }
    }
}
