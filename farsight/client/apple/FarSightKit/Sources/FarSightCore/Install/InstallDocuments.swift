import Foundation

/// What farcast tells the install wizard, as values in the shape
/// docs/design/install-wizard-design.md §5 gives them. `CLIDocuments` decodes
/// the check, the setup, the result and the abandon's
/// (CLIInstallDocuments.swift), a plan (CLIPlanDocument.swift), and what a
/// release came to (CLIReleaseDocument.swift). A plan has the shape of
/// farcast's own vectors of it (farsight/cli/internal/cli/testdata/plan):
/// every fact that an install's, an abandon's or a release's states has a
/// place here, because one yes covers all of them. In the prototype a fixture
/// makes each one.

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
    /// Whether the farcast that answered can make FarCast's own parts, which
    /// an install needs, by the rule its plan goes by. The plan would say so
    /// only after the setup was pasted at the provider.
    public enum Ability: Sendable, Equatable, CaseIterable {
        /// It carries the parts, as a release does.
        case carried
        /// It carries them, and is no release that may push them.
        case notRelease
        /// It carries none, and compiles them from a checkout that it found.
        /// It also needs a usable Go for that, which the check does not try.
        case fromCheckout
        /// It carries none, and found no checkout to compile them from.
        case noSource
        /// It said nothing of it, or a word this build does not know.
        case unknown

        /// The app installs with a farcast that carries the parts and with no
        /// other. One that cannot install still reads an instance as well.
        public var canInstall: Bool { self == .carried }
    }

    public var catalogue: RegionCatalogue
    public var floor: InstallFloor
    /// Three amounts. None is a default: the limit has none.
    public var costChoicesCents: [Int]
    /// A name free on this Mac; nil where farcast found none.
    public var suggestedName: String?
    /// Whether this farcast can install.
    public var ability: Ability

    public init(catalogue: RegionCatalogue, floor: InstallFloor, costChoicesCents: [Int], suggestedName: String?, ability: Ability) {
        self.catalogue = catalogue
        self.floor = floor
        self.costChoicesCents = costChoicesCents
        self.suggestedName = suggestedName
        self.ability = ability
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
    /// of FarCast it lacks (§5.14).
    case install
    /// `install --abandon`.
    case abandon
    /// `release`, and whether with `--delete-data`: the consent to lose what
    /// the instance's storage holds, without which farcast deletes no bucket
    /// that holds anything (§5.11). Each of the two has a digest of its own.
    case release(deletesData: Bool)

    /// By hand, since a case with a value has none of its own: both releases.
    public static let allCases: [PlanCommand] = [.install, .abandon, .release(deletesData: false), .release(deletesData: true)]

    /// A release, whatever becomes of its data.
    public var isRelease: Bool { if case .release = self { true } else { false } }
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

    /// The teardown it states: an abandon's, whole, and a release's, by its
    /// hash alone.
    public var teardown: Teardown? {
        for case .teardown(let teardown, _, _) in facts { return teardown }
        return nil
    }

    /// Its teardown may leave the pool and some of its providers, since this
    /// Mac's keys were not whole.
    public var mayLeaveThePool: Bool {
        for case .teardown(_, let isPartial, _) in facts { return isPartial }
        return false
    }

    /// What it erases from this Mac, in farcast's order.
    public var erased: [EraseItem] {
        for case .erases(let items) in facts { return items }
        return []
    }

    /// What it found in the instance's storage; nil where it does not say.
    public var storedData: StoredData? {
        for case .storedData(_, let data) in facts { return data }
        return nil
    }

    /// Whether it deletes anything at the provider. A release that was
    /// stopped after its last delete there has only this Mac left to clear.
    public var deletesAtTheProvider: Bool {
        facts.contains { if case .cloud(_, let action, _) = $0 { action.hasPrefix("delete_") } else { false } }
    }

    /// What nobody can read again once it is done. farcast states each thing
    /// it deletes and what the storage holds, and no fact of its says what
    /// that comes to. So the app works it out here, in one place, and where
    /// farcast could not look it says so and never "nothing".
    public var losses: [PlanLoss] {
        let deletes = Set(facts.compactMap { if case .cloud(_, let action, _) = $0 { action } else { nil } })
        var losses: [PlanLoss] = []
        if deletes.contains("delete_cluster") { losses.append(.applicationsFiles) }
        if deletes.contains("delete_repository") { losses.append(.images) }
        switch storedData {
        case .empty: break
        // A release that keeps the data looks again, and stops where it finds
        // some.
        case .notCounted: if command == .release(deletesData: true) { losses.append(.storageNotCounted) }
        case .holdsData: losses.append(.storage)
        // farcast cannot find the bucket, so it deletes none. If one is
        // there, only the keys that this erases open it.
        case .noBucket, .gone: if erased.contains(.storageKeys) { losses.append(.storageNotFound) }
        case nil: if deletes.contains("delete_bucket") { losses.append(.storage) }
        }
        return losses
    }
}

/// Something nobody can read again after a plan is done.
public enum PlanLoss: Sendable, Equatable, CaseIterable {
    /// What the applications keep in the cluster.
    case applicationsFiles
    /// The instance's image registry, its builds included.
    case images
    /// All that the encrypted storage holds.
    case storage
    /// Whatever the encrypted storage holds: farcast could not count it.
    case storageNotCounted
    /// Whatever a bucket still holds that farcast cannot find: the keys that
    /// open it are erased.
    case storageNotFound
}

/// How farcast writes an object to the cluster. Its one other way takes one
/// away, and no command that the app runs has it in its plan.
public enum WriteMethod: String, Sendable, Equatable, CaseIterable {
    /// Made, or brought to what farcast writes where it is there.
    case apply
    /// Made, and refused where it is there.
    case create
    /// Made, and left as it is where it is there.
    case createIfMissing = "create_if_missing"
    /// Put in the place of the one that is there.
    case replace
}

/// One thing a plan states. Every fact that an install's, an abandon's and a
/// release's holds in farcast's vectors has a case, and so has the change of
/// TechnoCore's limit, which an install can hold and no vector does.
public enum PlanFact: Sendable, Equatable {
    case cost(CostFact)
    /// The setup the plan is bound to.
    case setup(blockSHA256: String, origin: ProjectOrigin)
    /// A call at the provider.
    case cloud(service: String, action: String, target: String)
    case region(id: String, inCatalogue: Bool)
    /// How the provider lets this Mac's writer in.
    case identityRoute(IdentityRoute)
    /// The image a component runs from.
    case image(ImageFact)
    /// Something made on this Mac.
    case mint(String)
    /// An object written to the cluster.
    case write(kind: String, namespace: String, name: String, method: WriteMethod = .apply)
    /// What the instance's reader may do in the cluster.
    case readerMayRead([String])
    /// What the instance's reader is given at the provider.
    case readerGrant(ReaderGrantFact)
    /// What a component is given at the provider.
    case grant(GrantFact)
    case kernelSettings(KernelSettingsFact)
    /// The kernel's limit changes, and what that would do.
    case costLimit(CostLimitFact)
    /// Which of the storage keys DataSphere may hold.
    case pin(PinFact)
    /// A component that runs already is started again. `because` is
    /// farcast's own reason.
    case restart(component: String, because: String)
    /// The storage is opened: the working keys of `applications`, as
    /// "<namespace>/<application>", go from this Mac into the memory of
    /// `component`'s copies in the cluster. None where no application has
    /// working keys yet.
    case unseal(component: String, replicas: Int, applications: [String])
    /// What a release found in the instance's bucket. `bucket` is "" where
    /// the record names none.
    case storedData(bucket: String, StoredData)
    case keepers(here: KeeperHere, elsewhere: [KeeperDevice])
    /// What removes the setup. A partial one may leave the pool and some of
    /// its providers. `origin` is nil where farcast knows nothing of the
    /// setup any more.
    case teardown(Teardown, isPartial: Bool = false, origin: ProjectOrigin? = nil)
    /// What it erases from this Mac.
    case erases([EraseItem])
    /// A sentence of farcast's own.
    case notice(String)
}

/// What a plan costs each month, and against what (`plan/facts.go`).
public struct CostFact: Sendable, Equatable {
    public struct Standing: Sendable, Equatable {
        public var what: String
        public var monthCents: Int
        /// The most it can cost, where the cluster gives no burst and the
        /// part is billed for all that it may use; nil where it has one
        /// price.
        public var maxMonthCents: Int?
        /// The line of farcast's floor it is, by farcast's name; nil from a
        /// farcast that does not say.
        public var name: String?

        public init(what: String, monthCents: Int, maxMonthCents: Int? = nil, name: String? = nil) {
            self.what = what
            self.monthCents = monthCents
            self.maxMonthCents = maxMonthCents
            self.name = name
        }
    }

    public var limitCents: Int
    /// What this command adds, a month.
    public var standing: [Standing]
    /// All of `standing`, by farcast's own sum: the app adds up no money.
    public var standingCents: Int
    /// The most all of `standing` can cost, by farcast's sum; nil where no
    /// line of it has a most, and where farcast does not say.
    public var standingMaxCents: Int?
    /// What a whole FarCast costs with no application on it.
    public var floorCents: Int
    public var belowFloor: Bool
    public var pricing: PricingBasis

    public init(
        limitCents: Int, standing: [Standing], standingCents: Int, standingMaxCents: Int? = nil, floorCents: Int, belowFloor: Bool,
        pricing: PricingBasis
    ) {
        self.limitCents = limitCents
        self.standing = standing
        self.standingCents = standingCents
        self.standingMaxCents = standingMaxCents
        self.floorCents = floorCents
        self.belowFloor = belowFloor
        self.pricing = pricing
    }
}

/// The image a component runs from, and where it comes from.
public struct ImageFact: Sendable, Equatable {
    /// farcast's words for it. An unknown one is refused by whoever decodes
    /// the plan, because the yes rests on it.
    public enum Action: String, Sendable, Equatable, CaseIterable {
        /// One the operator named.
        case named
        /// One that the record names.
        case recorded
        case buildSource = "build_source"
        /// One the operator built, which stays.
        case keepOperator = "keep_operator"
        case keepDevelopment = "keep_development"
        /// This farcast's own, which the registry has already.
        case reuse
        case push
        /// This farcast's own, in the place of another image under its name.
        case pushOverForeign = "push_over_foreign"
        case buildDevelopment = "build_development"
    }

    public var component: String
    public var action: Action
    /// The image itself, by its digest where it has one.
    public var target: String
    /// It takes the place of one that another version of farcast deployed.
    /// The yes is the consent to that, so it is said.
    public var replacesOtherVersion: Bool

    public init(component: String, action: Action = .push, target: String = "", replacesOtherVersion: Bool = false) {
        self.component = component
        self.action = action
        self.target = target
        self.replacesOtherVersion = replacesOtherVersion
    }
}

/// What the instance's reader is given on one thing at the provider.
public struct ReaderGrantFact: Sendable, Equatable {
    /// farcast's word for the thing: "repository" or "bucket".
    public var resource: String
    public var target: String
    /// Who gets it, as the provider names them.
    public var member: String
    public var roles: [String]

    public init(resource: String, target: String, member: String, roles: [String]) {
        self.resource = resource
        self.target = target
        self.member = member
        self.roles = roles
    }
}

/// What a component of FarCast's is given on one thing at the provider.
public struct GrantFact: Sendable, Equatable {
    /// Whether the provider holds it. `unknown` where farcast could not read
    /// that.
    public enum State: String, Sendable, Equatable, CaseIterable {
        case present
        case missing
        case unknown
    }

    /// farcast's word for the grant: "bucket", or "push".
    public var name: String
    public var target: String
    /// Whose it is, as "<namespace>/<name>".
    public var serviceAccount: String
    /// Who gets it, by an ID that the cluster gives and no other instance
    /// has; "" before the project's number is known.
    public var principal: String
    public var roles: [String]
    public var state: State
    /// The name every instance in the project shares, which older grants
    /// went to; "" before the project's number is known.
    public var sharedPrincipal: String
    /// Whether that shared name holds the right too.
    public var shared: State
    /// farcast gives the grant itself. Where it does not, a human does.
    public var applies: Bool

    public init(
        name: String, target: String, serviceAccount: String, principal: String = "", roles: [String], state: State,
        sharedPrincipal: String = "", shared: State = .missing, applies: Bool
    ) {
        self.name = name
        self.target = target
        self.serviceAccount = serviceAccount
        self.principal = principal
        self.roles = roles
        self.state = state
        self.sharedPrincipal = sharedPrincipal
        self.shared = shared
        self.applies = applies
    }
}

/// How TechnoCore runs. Its times are whole seconds, and 0 is its own
/// default.
public struct KernelSettingsFact: Sendable, Equatable {
    /// It changes the size of applications by itself.
    public var adapts: Bool
    public var adaptCooldownSeconds: Int
    public var intervalSeconds: Int
    /// The namespaces it meters.
    public var namespaces: [String]
    /// The reader whose rights follow those namespaces; "" for none.
    public var reader: String
    /// Where the reader is given them now.
    public var readerBindingsCreated: [String]

    public init(
        adapts: Bool = false, adaptCooldownSeconds: Int = 0, intervalSeconds: Int = 0, namespaces: [String], reader: String = "",
        readerBindingsCreated: [String] = []
    ) {
        self.adapts = adapts
        self.adaptCooldownSeconds = adaptCooldownSeconds
        self.intervalSeconds = intervalSeconds
        self.namespaces = namespaces
        self.reader = reader
        self.readerBindingsCreated = readerBindingsCreated
    }
}

/// The limit that TechnoCore keeps changes. An install states it where the
/// cluster's own limit is not the one it would set.
public struct CostLimitFact: Sendable, Equatable {
    /// What is known of the limit TechnoCore has.
    public enum Kernel: String, Sendable, Equatable, CaseIterable {
        case read
        /// The instance has no kernel.
        case none
        case unknown
    }

    /// What is known of the spending that counts against it.
    public enum Counted: String, Sendable, Equatable, CaseIterable {
        case read
        /// There is nothing to count yet.
        case nothing
        /// TechnoCore last looked too long ago.
        case stale
        case unread
    }

    public var kernel: Kernel
    /// The amounts are farcast's own text, such as "200.00": the app reads
    /// no number out of them. "" unless `kernel` is `read`.
    public var oldAmount: String
    public var newAmount: String
    /// The one this Mac's record has.
    public var recordedAmount: String
    public var counted: Counted
    /// When TechnoCore last looked, where that is too long ago.
    public var lookedAt: String
    /// How full the new limit is, by farcast's word, for everything and for
    /// the applications; "" unless `counted` is `read`.
    public var level: String
    public var appsLevel: String
    public var closesPublic: Bool
    public var publicStaysClosed: Bool
    public var stopsApplications: Bool

    public init(
        kernel: Kernel, oldAmount: String = "", newAmount: String, recordedAmount: String = "", counted: Counted, lookedAt: String = "",
        level: String = "", appsLevel: String = "", closesPublic: Bool = false, publicStaysClosed: Bool = false, stopsApplications: Bool = false
    ) {
        self.kernel = kernel
        self.oldAmount = oldAmount
        self.newAmount = newAmount
        self.recordedAmount = recordedAmount
        self.counted = counted
        self.lookedAt = lookedAt
        self.level = level
        self.appsLevel = appsLevel
        self.closesPublic = closesPublic
        self.publicStaysClosed = publicStaysClosed
        self.stopsApplications = stopsApplications
    }
}

/// The IDs of the storage keys that DataSphere must hold, and of those it may
/// hold no more. An ID opens nothing.
public struct PinFact: Sendable, Equatable {
    public var require: [String]
    public var retired: [String]
    /// What the pin in the cluster asks for and this one does not.
    public var lowering: [String]
    /// It takes the place of one that could not be read.
    public var repairing: Bool

    public init(require: [String] = [], retired: [String] = [], lowering: [String] = [], repairing: Bool = false) {
        self.require = require
        self.retired = retired
        self.lowering = lowering
        self.repairing = repairing
    }
}

/// What a release found in the instance's bucket. It never says how much: an
/// application writes, and a plan with a count could not be confirmed.
public enum StoredData: Sendable, Equatable, CaseIterable {
    /// Why nobody could count it. Neither stops a release: a cluster that
    /// bills must never wait for a reader.
    public enum Uncounted: String, Sendable, Equatable, CaseIterable {
        case readerNotGranted = "reader_not_granted"
        case readerFailed = "reader_failed"
    }

    /// The record names no bucket.
    case noBucket
    case empty
    case holdsData
    case notCounted(Uncounted)
    /// The recorded bucket is no longer there.
    case gone

    public static let allCases: [StoredData] = [.noBucket, .empty, .holdsData] + Uncounted.allCases.map(notCounted) + [.gone]
}

/// What becomes of a keeper on this Mac.
public enum KeeperHere: String, Sendable, Equatable, CaseIterable {
    /// Its keys are wiped, and its own log is kept.
    case wipe
    /// Kept: a bucket that farcast cannot find may hold data that only its
    /// keys open.
    case keep
    /// Nothing proves that it is this instance's.
    case untouched
    /// There is none.
    case none
}

/// Another device that holds the instance's keys, which a release cannot
/// reach. A revoked one is among them: revoking does not reach it either.
public struct KeeperDevice: Sendable, Equatable {
    public var device: String
    public var isRevoked: Bool

    public init(device: String, isRevoked: Bool = false) {
        self.device = device
        self.isRevoked = isRevoked
    }
}

/// What a removal erases from this Mac, by farcast's word for it. It is a
/// code so that the app says it in its own words, and an unknown one is
/// refused by whoever decodes the plan.
public enum EraseItem: String, Sendable, Equatable, CaseIterable {
    case readerKeys = "reader_keys"
    case writerKeys = "writer_keys"
    /// farcast's copy of a key that the provider made.
    case googleMadeKey = "google_made_key"
    case pendingInstall = "pending_install"
    case uploadedReaderKey = "uploaded_reader_key"
    /// The master keys, which alone open what the instance stores.
    case storageKeys = "storage_keys"
    case tunnelKeys = "tunnel_keys"
    /// The keys of the account at the certificate authority.
    case accountKeys = "account_keys"
    case keeperBundle = "keeper_bundle"
    case instanceRecord = "instance_record"
}

/// What removes the setup from the provider: a block for a project Owner to
/// paste, or why there is none.
public enum Teardown: Sendable, Equatable {
    case block(text: String, sha256: String)
    /// There is a block, and a release's plan holds its hash alone: pasted
    /// before the deletes, it would remove the account that makes them. The
    /// release's own result has it.
    case hashOnly(sha256: String)
    /// The setup was never shown, so nothing of it is anywhere.
    case neverShown(reason: String)
    /// This Mac no longer knows what the setup was. If it was pasted, what
    /// it made is still at the provider, and is removed by hand.
    case idsGone(reason: String)
    /// The instance's record names nothing that a setup made.
    case notRecorded

    /// Why there is no block; nil when there is.
    public var reason: String? {
        switch self {
        case .block, .hashOnly: nil
        case .neverShown(let reason), .idsGone(let reason): reason
        case .notRecorded: "The record of this instance names nothing that a setup made in Google."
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
        /// The plan's facts moved between its review and its confirm, and
        /// nothing was done; or while an install was carried out, which stops
        /// there with what it made by then up. The steps it came to say which.
        case planChanged
        /// farcast stopped waiting for the cluster, which may still come.
        case createUnfinished
        /// farcast stopped waiting for a part it had put on the cluster.
        case rolloutStalled
        /// The tunnel did not answer in time.
        case tunnelUnreachable
        /// The install's own cluster, as far as farcast can tell, is one that
        /// it cannot finish: in an error state, or with other logging than
        /// install asks for. Only a plan says it: a create that failed comes
        /// back as `internal`, and the next plan finds this.
        case clusterFailed
        /// A cluster of the install's name is there that this install did not
        /// make. farcast leaves it alone. Where this one has asked for its own
        /// cluster, a release of it would delete that one, since it goes by
        /// the name; where it has not, removing it deletes no cluster. A plan
        /// says it, and a create that met one.
        case clusterForeign
        case clusterUnreachable
        case credentialRefused
        case credentialMissing
        /// This Mac's certificate has ended, so the provider takes it no
        /// more.
        case credentialExpired
        case forbidden
        /// The cluster answered, and refused what it was asked for.
        case clusterRejected
        /// The instance's storage holds data, which nobody agreed to lose.
        case bucketHoldsData
        /// Another farcast on this Mac is still at work on the instance. This
        /// one did nothing; that one finishes, and records what it did.
        case runInProgress
        /// farcast knows nothing of that name on this Mac.
        case notFound
        /// This farcast is older or newer than what the instance holds. It
        /// says nothing of the app and its farcast.
        case versionSkew
        /// What farcast keeps on this Mac of the instance cannot be gone by:
        /// a file it cannot read, or a record that misses what was made.
        case recordUnreadable
        case timeout
        /// farcast took the run for one it was not made for, and did
        /// nothing (its exit 2). It says so in no document, so whoever runs
        /// it does.
        case usage
        /// farcast could not be started, so nothing was done.
        case notStarted
        /// farcast ended, and its answer could not be read: what was asked
        /// may have been done.
        case answerUnread
        /// The farcast that answered is not of this app's own build, or one of
        /// the two cannot say. It is the app that says so, and goes by
        /// nothing such a farcast printed.
        case otherCommit
        case `internal`
    }

    public var kind: Kind
    public var message: String
    /// The line's field, for `lineRefused`.
    public var field: SetupLineField?
    /// What farcast printed where a confirm's answer could not be taken; nil
    /// where nothing came, or where the refusal is all there was.
    public var answer: UnreadAnswer?

    public init(kind: Kind, message: String, field: SetupLineField? = nil, answer: UnreadAnswer? = nil) {
        self.kind = kind
        self.message = message
        self.field = field
        self.answer = answer
    }

    /// The name was taken since farcast's check of the form.
    public var isOfTheName: Bool { [.nameTaken, .installPending, .pendingUnrecorded].contains(kind) }
}

/// What farcast printed as a confirm ended, as it came, where the app could
/// not take it for the answer. A release's result holds the only copy there is
/// of the text that takes the setup out, so what came of it is kept and shown
/// to the operator as farcast's own words, and never read by the app.
///
/// No description of it, and no mirror, shows what it holds.
public struct UnreadAnswer: Sendable, Equatable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    public let text: String

    /// Nil where nothing was printed but blanks.
    public init?(_ stdout: Data) {
        let text = String(decoding: stdout, as: UTF8.self)
        guard text.contains(where: { !$0.isWhitespace }) else { return nil }
        self.text = text
    }

    public var description: String { "what farcast printed (not shown)" }
    public var debugDescription: String { description }
    public var customMirror: Mirror { Mirror(self, children: []) }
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
