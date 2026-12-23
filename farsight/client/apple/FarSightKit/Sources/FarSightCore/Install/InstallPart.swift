/// What one yes installs, in the order it comes up. The operator agrees to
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

    /// The parts an instance's listing says it has.
    static func up(_ instance: InstanceListing) -> Set<InstallPart> {
        guard instance.status == .running || instance.status == .unreachable else { return [] }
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

extension InstallPhase {
    /// The parts that are up once this step is over.
    var brings: [InstallPart] {
        switch self {
        case .health: [.cluster]
        case .loadBalancerWait: [.address]
        case .warmUp: [.fatline, .shrike]
        case .rolloutWait: [.technocore]
        case .storageWait: [.datasphere]
        case .verifyTokens, .verifyReadBack, .handOff, .writerOpen, .clusterCreate, .clusterWait, .registry, .mint, .push, .deploy,
             .clusterReadWait, .grant, .probeWait: []
        }
    }
}
