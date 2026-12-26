import Foundation

/// What farcast tells the install wizard, as values in the shape
/// docs/design/install-wizard-design.md §5 proposes. Four of its documents
/// are written and decoded, by `CLIDocuments` (CLIInstallDocuments.swift):
/// the check, the setup, the result and the abandon's. A plan's decoder
/// comes with the Go vector that settles its wire form (§11, W5). The wizard
/// runs farcast at W10: until then a fixture makes every one of them.

/// The prices farcast's figures are modelled on: one region's, on one day.
public struct PricingBasis: Sendable, Equatable {
    public var region: String
    /// "2026-06".
    public var asOf: String

    public init(region: String, asOf: String) {
        self.region = region
        self.asOf = asOf
    }
}

/// `install --check` alone: what the wizard opens its form on (§5.2).
public struct InstallOffer: Sendable, Equatable {
    public var catalogue: RegionCatalogue
    public var floor: InstallFloor
    /// Three amounts. None is a default: the limit has none.
    public var costChoicesCents: [Int]
    /// A name free on this Mac; nil where farcast found none.
    public var suggestedName: String?

    public init(catalogue: RegionCatalogue, floor: InstallFloor, costChoicesCents: [Int], suggestedName: String?) {
        self.catalogue = catalogue
        self.floor = floor
        self.costChoicesCents = costChoicesCents
        self.suggestedName = suggestedName
    }
}

/// What an instance costs a month with no application on it, in farcast's
/// own figures.
public struct InstallFloor: Sendable, Equatable {
    public struct Line: Sendable, Equatable, Identifiable {
        /// farcast's name for it, "carrier".
        public var name: String
        public var monthCents: Int
        /// Whether TechnoCore counts it against the limit.
        public var metered: Bool
        public var id: String { name }

        public init(name: String, monthCents: Int, metered: Bool) {
            self.name = name
            self.monthCents = monthCents
            self.metered = metered
        }
    }

    public var lines: [Line]
    public var totalCents: Int
    /// The part of the total TechnoCore counts against the limit.
    public var meteredCents: Int
    public var pricing: PricingBasis

    public init(lines: [Line], totalCents: Int, meteredCents: Int, pricing: PricingBasis) {
        self.lines = lines
        self.totalCents = totalCents
        self.meteredCents = meteredCents
        self.pricing = pricing
    }
}

/// Where the instance's project comes from: a new one the setup makes, or
/// one the operator has.
public enum InstallProject: Sendable, Equatable {
    case new
    case existing(String)
}

/// What a fresh install is asked for.
public struct InstallInputs: Sendable, Equatable {
    public var cloud: CloudProvider
    public var name: String
    public var project: InstallProject
    public var region: String
    public var costLimitCents: Int

    public init(cloud: CloudProvider, name: String, project: InstallProject, region: String, costLimitCents: Int) {
        self.cloud = cloud
        self.name = name
        self.project = project
        self.region = region
        self.costLimitCents = costLimitCents
    }
}

/// `install --check` with inputs: farcast's verdict on each (§5.2).
public struct InstallCheck: Sendable, Equatable {
    /// Where the name stands on this Mac.
    public enum NameState: Sendable, Equatable {
        case free
        case reservedPrefix
        case notAName
        /// An instance's record, a pending install or a device add holds it,
        /// or what is left of one.
        case taken
    }

    public enum ProjectState: Sendable, Equatable {
        case new
        case fine
        case notAProject
    }

    public enum LimitState: Sendable, Equatable {
        case fine
        /// No amount, or none above zero.
        case notALimit
    }

    public var name: NameState
    public var project: ProjectState
    public var limit: LimitState
    /// The project already holds an instance or a pending install on this
    /// Mac. A warning.
    public var projectInUse: Bool
    /// The limit is under the floor. A warning.
    public var belowFloor: Bool
    /// The region is not the one farcast's prices are for.
    public var pricedElsewhere: Bool

    public init(
        name: NameState = .free, project: ProjectState = .new, limit: LimitState = .fine, projectInUse: Bool = false,
        belowFloor: Bool = false, pricedElsewhere: Bool = false
    ) {
        self.name = name
        self.project = project
        self.limit = limit
        self.projectInUse = projectInUse
        self.belowFloor = belowFloor
        self.pricedElsewhere = pricedElsewhere
    }

    /// Nothing refused: a warning is no refusal.
    public var isAccepted: Bool {
        name == .free && project != .notAProject && limit == .fine
    }

    /// What the operator is told once before going on.
    public var warns: Bool {
        projectInUse || belowFloor
    }
}

/// `install --setup-only` and its re-show (§5.3): the setup a project Owner
/// pastes into Cloud Shell, and the line it must bring back. Public material
/// only.
public struct SetupDocument: Sendable, Equatable {
    public var name: String
    public var project: String
    public var origin: ProjectOrigin
    public var region: String
    public var costLimitCents: Int
    /// The setup itself, and its SHA-256 in hex.
    public var block: String
    public var blockSHA256: String
    /// This Mac's public certificates, PEM.
    public var readerCertificate: String
    public var writerCertificate: String
    /// The line the setup prints when it ends, its number empty: the block
    /// reads the project's number only when it runs.
    public var expect: SetupLines.SetupLine

    public init(
        name: String, project: String, origin: ProjectOrigin, region: String, costLimitCents: Int,
        block: String, blockSHA256: String, readerCertificate: String, writerCertificate: String, expect: SetupLines.SetupLine
    ) {
        self.name = name
        self.project = project
        self.origin = origin
        self.region = region
        self.costLimitCents = costLimitCents
        self.block = block
        self.blockSHA256 = blockSHA256
        self.readerCertificate = readerCertificate
        self.writerCertificate = writerCertificate
        self.expect = expect
    }
}

/// `install`'s own result: the instance as the run left it. What the wizard
/// says of an instance after that comes from the listing.
public struct ResultDocument: Sendable, Equatable {
    /// One part of a whole FarCast, by farcast's word for it, the reader and
    /// any newer one among them (`InstallPart.word`).
    public struct Part: Sendable, Equatable {
        public enum State: Sendable, Equatable {
            case up
            /// It was put there, and was not seen ready before the run ended;
            /// or storage is open on a part of its key holder alone.
            case starting
            /// Storage's key holder answers and none of it is open: nothing
            /// can be stored until the operator unseals it.
            case sealed
            /// Not there, or its last deploy failed.
            case missing
            /// A state this FarCast does not know.
            case unknown
        }

        public var name: String
        public var state: State

        public init(name: String, state: State) {
            self.name = name
            self.state = state
        }
    }

    public var name: String
    public var region: String
    /// `running`: a cluster that was made and did not answer comes back as
    /// a `clusterUnreachable` failure, and never as a result.
    public var status: Instance.Status
    /// The prices farcast's figures are for, where they are not the
    /// instance's own region's; nil where they are.
    public var pricing: PricingBasis?
    /// In farcast's own order; empty from a farcast that did not say.
    public var parts: [Part]
    /// Where the instance is reached, its load balancer's; nil where it has
    /// none, or farcast did not say.
    public var address: String?
    /// The parts the instance still lacks, in the words and by the rule of
    /// `InstanceListing.missing`; nil where farcast did not say.
    public var missing: [String]?

    public init(
        name: String, region: String, status: Instance.Status, pricing: PricingBasis? = nil, parts: [Part] = [],
        address: String? = nil, missing: [String]? = nil
    ) {
        self.name = name
        self.region = region
        self.status = status
        self.pricing = pricing
        self.parts = parts
        self.address = address
        self.missing = missing
    }
}

/// `install --abandon`'s own result, printed before the pending install is
/// removed from this Mac, so that its teardown is never lost: whether it all
/// went is the listing's to say.
public struct AbandonDocument: Sendable, Equatable {
    public var name: String
    public var teardown: Teardown
    /// This Mac's keys were not whole, so the block may leave the pool and
    /// some of its providers at the provider.
    public var mayLeaveThePool: Bool
    /// The writer's key was one the provider made, on the fallback route. The
    /// teardown deletes it with its account, but a file of it, if one was
    /// downloaded, is the operator's to delete, and farcast cannot see it.
    public var mayLeaveAKeyFile: Bool

    public init(name: String, teardown: Teardown, mayLeaveThePool: Bool = false, mayLeaveAKeyFile: Bool = false) {
        self.name = name
        self.teardown = teardown
        self.mayLeaveThePool = mayLeaveThePool
        self.mayLeaveAKeyFile = mayLeaveAKeyFile
    }
}

/// Whether the setup made the project for this instance.
public enum ProjectOrigin: Sendable, Equatable {
    case setup
    case given
}

/// The commands the wizard plans and then confirms by digest.
public enum PlanCommand: Sendable, Equatable, Hashable, CaseIterable {
    /// `install`: a verified pending install, or a record whose install did
    /// not finish. One plan with one digest, over the cluster and every part
    /// of FarCast it lacks, as §7 asks farcast for.
    case install
    case abandon
    case release
}

/// What a command would do, which changes nothing until its digest is
/// confirmed (ADR 0021 decision 6; §5.6, §5.7, §5.11).
public struct PlanDocument: Sendable, Equatable {
    public var command: PlanCommand
    public var instance: String
    public var digest: String
    public var project: String
    public var region: String
    public var cluster: String
    /// In the plan's order.
    public var facts: [PlanFact]
    /// Why it cannot be confirmed; empty when it can.
    public var blocks: [InstallFailure]

    public init(
        command: PlanCommand, instance: String, digest: String, project: String, region: String, cluster: String,
        facts: [PlanFact], blocks: [InstallFailure] = []
    ) {
        self.command = command
        self.instance = instance
        self.digest = digest
        self.project = project
        self.region = region
        self.cluster = cluster
        self.facts = facts
        self.blocks = blocks
    }

    public var isConfirmable: Bool { blocks.isEmpty }

    /// Its cost fact, if it has one.
    public var cost: CostFact? {
        for case .cost(let cost) in facts { return cost }
        return nil
    }

    /// The teardown it carries: an abandon's and a release's.
    public var teardown: Teardown? {
        for case .teardown(let teardown) in facts { return teardown }
        return nil
    }
}

/// One thing a plan states.
public enum PlanFact: Sendable, Equatable {
    case cost(CostFact)
    /// The setup the plan is bound to.
    case setup(blockSHA256: String, origin: ProjectOrigin)
    /// A call at the provider.
    case cloud(service: String, action: String, target: String)
    case region(id: String, inCatalogue: Bool)
    case identityRoute(IdentityRoute)
    /// A component's image, pushed to the instance's own registry.
    case image(component: String)
    /// Something made on this Mac.
    case mint(String)
    /// An object written to the cluster.
    case write(kind: String, namespace: String, name: String)
    /// What the instance's reader may do.
    case readerMayRead([String])
    /// The storage is opened: the working keys of `applications`, as
    /// "<namespace>/<application>", go from this Mac into the memory of
    /// `component`'s copies in the cluster. None where there is no
    /// application yet.
    case unseal(component: String, replicas: Int, applications: [String])
    case teardown(Teardown)
    /// What it erases from this Mac.
    case erases([String])
    /// What nobody can read again after it.
    case unreadable([String])
    /// A sentence of farcast's own.
    case notice(String)
}

/// What a plan costs each month, and against what (`plan/facts.go`).
public struct CostFact: Sendable, Equatable {
    public struct Standing: Sendable, Equatable {
        public var what: String
        public var monthCents: Int
        /// The line of farcast's floor it is, by farcast's name; nil from a
        /// farcast that does not say.
        public var name: String?

        public init(what: String, monthCents: Int, name: String? = nil) {
            self.what = what
            self.monthCents = monthCents
            self.name = name
        }
    }

    public var limitCents: Int
    /// What this command adds, a month.
    public var standing: [Standing]
    public var floorCents: Int
    public var belowFloor: Bool
    public var pricing: PricingBasis

    public init(limitCents: Int, standing: [Standing], floorCents: Int, belowFloor: Bool, pricing: PricingBasis) {
        self.limitCents = limitCents
        self.standing = standing
        self.floorCents = floorCents
        self.belowFloor = belowFloor
        self.pricing = pricing
    }
}

/// What removes the setup from the provider: a block for a project Owner to
/// paste, or why there is none.
public enum Teardown: Sendable, Equatable {
    case block(text: String, sha256: String)
    /// The setup was never shown, so nothing of it is anywhere.
    case neverShown(reason: String)
    /// This Mac no longer knows what the setup was. If it was pasted, what
    /// it made is still at the provider, and is removed by hand.
    case idsGone(reason: String)

    /// Why there is no block; nil when there is.
    public var reason: String? {
        switch self {
        case .block: nil
        case .neverShown(let reason), .idsGone(let reason): reason
        }
    }
}

/// Why a run ended without its document: farcast's kind and its own words,
/// which never quote a line or name an ID (§5.9).
public struct InstallFailure: Error, Sendable, Equatable {
    public enum Kind: Sendable, Equatable, Hashable, CaseIterable {
        /// The pasted line is not this install's.
        case lineRefused
        /// The provider holds another setup. Final.
        case setupMismatch
        case nameTaken
        case installPending
        /// The entry is not at the state the run needs.
        case installState
        /// What is left of a pending install names none: only its removal is
        /// left.
        case pendingUnrecorded
        /// The plan's facts moved between its review and its confirm.
        case planChanged
        /// farcast stopped waiting for the cluster, which may still come.
        case createUnfinished
        /// A cluster of the install's name is there that install cannot
        /// finish: in an error state, or with other logging or another node
        /// account than install asks for.
        case clusterFailed
        case clusterUnreachable
        case credentialRefused
        case credentialMissing
        case forbidden
        case timeout
        case `internal`
    }

    public var kind: Kind
    public var message: String
    /// The line's field, for `lineRefused`.
    public var field: SetupLineField?

    public init(kind: Kind, message: String, field: SetupLineField? = nil) {
        self.kind = kind
        self.message = message
        self.field = field
    }

    /// The name was taken since farcast's check of the form.
    public var isOfTheName: Bool { [.nameTaken, .installPending, .pendingUnrecorded].contains(kind) }
}

/// `farcast instances`, as the wizard's first screen lists it: from this
/// Mac's files alone.
public struct InstallListing: Sendable, Equatable {
    public var instances: [InstanceListing]
    public var pending: [PendingInstall]

    public init(instances: [InstanceListing] = [], pending: [PendingInstall] = []) {
        self.instances = instances
        self.pending = pending
    }
}
