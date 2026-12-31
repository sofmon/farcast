import Foundation

// `farcast install`'s five JSON documents as the wire carries them, schema
// 2: mirrors of the Go types in farsight/cli/internal/cli (installcheck.go,
// installsetup.go, installverify.go, install.go, installabandon.go), by the
// rules of
// WireDocuments.swift. Here an array that may be absent or null is an
// optional, which the mapping reads as none.
//
// Only what the wizard shows or rests on is decoded. Of the rest, a cluster's
// endpoint, a registry's address and a path on this Mac have no place in the
// app; a setup's console steps come with the console route. The address in a
// result is the load balancer's, which the instance is reached at.

// MARK: - farcast install --check

/// `installCheck`: the offer always, and the verdicts where an input was
/// given. farcast always writes `own_parts`; without it the offer is read, and
/// nothing is installed on it.
struct WireInstallCheck: Decodable {
    /// `checkOwnParts`: a word mapped by a table (`CLIDocuments.ability`).
    struct OwnParts: Decodable {
        let verdict: String
    }

    let farcast: WireStamp
    let ownParts: OwnParts?
    let catalogue: WireCatalogue
    let floor: WireInstallFloor
    let costChoices: [Int]?
    let suggestedName: String?
    let check: WireVerdicts?

    enum CodingKeys: String, CodingKey {
        case farcast
        case ownParts = "own_parts"
        case catalogue, floor
        case costChoices = "cost_choices"
        case suggestedName = "suggested_name"
        case check
    }
}

/// `checkCatalogue`. Its `services` are not decoded: every region listed has
/// them all.
struct WireCatalogue: Decodable {
    let asOf: String
    let defaultID: String
    let regions: [WireRegion]?

    enum CodingKeys: String, CodingKey {
        case asOf = "as_of"
        case defaultID = "default"
        case regions
    }
}

/// `checkRegion`: `continent` and `access` are words mapped by tables
/// (`CLIDocuments.continent`, `access`).
struct WireRegion: Decodable {
    let id: String
    let place: String
    let country: String
    let continent: String
    let lat: Int
    let lon: Int
    let access: String
    let timeZones: [String]?

    enum CodingKeys: String, CodingKey {
        case id, place, country, continent, lat, lon, access
        case timeZones = "time_zones"
    }
}

/// `pricingBasis`.
struct WirePricing: Decodable {
    let region: String
    let asOf: String

    enum CodingKeys: String, CodingKey {
        case region
        case asOf = "as_of"
    }
}

/// `checkFloor`.
struct WireInstallFloor: Decodable {
    struct Line: Decodable {
        let name: String
        let monthCents: Int
        let metered: Bool

        enum CodingKeys: String, CodingKey {
            case name
            case monthCents = "month_cents"
            case metered
        }
    }

    let lines: [Line]?
    let totalCents: Int
    let meteredCents: Int
    let currency: String
    let pricing: WirePricing

    enum CodingKeys: String, CodingKey {
        case lines
        case totalCents = "total_cents"
        case meteredCents = "metered_cents"
        case currency, pricing
    }
}

/// `checkVerdicts`: the inputs that were given, and those alone.
struct WireVerdicts: Decodable {
    /// `nameVerdict`: `state` only where the verdict is `ok`. What a pending
    /// install of that name is at is not decoded: the listing says it.
    struct Name: Decodable {
        let verdict: String
        let state: String?
    }

    /// `projectVerdict`: on a project the setup makes too, whose ID is not
    /// drawn yet, so its `in_use` is false.
    struct Project: Decodable {
        let verdict: String
        let inUse: Bool

        enum CodingKeys: String, CodingKey {
            case verdict
            case inUse = "in_use"
        }
    }

    /// `regionVerdict`, which never refuses. Its warnings and access are not
    /// decoded: the wizard takes a region only from the catalogue, which
    /// carries each one's access already.
    struct Region: Decodable {
        let pricedElsewhere: Bool

        enum CodingKeys: String, CodingKey { case pricedElsewhere = "priced_elsewhere" }
    }

    struct Limit: Decodable {
        let verdict: String
        let belowFloor: Bool

        enum CodingKeys: String, CodingKey {
            case verdict
            case belowFloor = "below_floor"
        }
    }

    let name: Name?
    let project: Project?
    let region: Region?
    let costLimit: Limit?

    enum CodingKeys: String, CodingKey {
        case name, project, region
        case costLimit = "cost_limit"
    }
}

// MARK: - farcast install --setup-only

/// `installSetup`. Not decoded: the entry's `state`, which the listing says;
/// `expect.bare_number`, since the wizard takes the line alone; and `guide`,
/// the console steps.
struct WireInstallSetup: Decodable {
    struct Expect: Decodable {
        let line: WireSetupLine
    }

    struct Anchor: Decodable {
        let role: String
        let pem: String
    }

    let farcast: WireStamp
    let name: String
    let project: String
    let projectOrigin: String
    let region: String
    let costLimit: WireCostLimit
    let route: String
    let expect: Expect
    let anchors: [Anchor]?
    let block: String
    let sha256: String

    enum CodingKeys: String, CodingKey {
        case farcast, name, project
        case projectOrigin = "project_origin"
        case region
        case costLimit = "cost_limit"
        case route, expect, anchors, block, sha256
    }
}

/// `setupExpectLine`: "" for a field this setup's line does not have, and
/// for the number, which the line brings back.
struct WireSetupLine: Decodable {
    let project: String
    let number: String
    let pool: String
    let readerProvider: String
    let writerProvider: String
    let readerAccount: String
    let writerAccount: String
    let nodeAccount: String

    enum CodingKeys: String, CodingKey {
        case project, number, pool
        case readerProvider = "reader_provider"
        case writerProvider = "writer_provider"
        case readerAccount = "reader_account"
        case writerAccount = "writer_account"
        case nodeAccount = "node_account"
    }
}

// MARK: - farcast install --verify-only

/// `installVerified`. Its `settled` is not decoded: the wizard shows how
/// long a step has run, by its own clock.
struct WireInstallVerified: Decodable {
    let farcast: WireStamp
    let name: String
    let state: String
}

// MARK: - farcast install, and --abandon

/// `installResult`. Its `cost_limit` is not decoded: it is dollars there,
/// and the listing's is the record's own. `parts`, `address` and `missing`
/// are absent from a farcast before the one plan of a whole FarCast, and
/// `address` also where there is no load balancer.
struct WireInstallResult: Decodable {
    /// `name` is taken word for word, as `missing`'s are; `state` is mapped
    /// by `CLIDocuments.partState`.
    struct Part: Decodable {
        let name: String
        let state: String
    }

    let farcast: WireStamp
    let name: String
    let region: String
    let status: String
    let pricing: WirePricing?
    let parts: [Part]?
    let address: String?
    let missing: [String]?
}

/// `installAbandonResult`.
struct WireInstallAbandon: Decodable {
    struct Block: Decodable {
        let block: String
        let sha256: String
    }

    let farcast: WireStamp
    let name: String
    let abandoned: Bool
    let teardown: Block?
    let partial: Bool?
    /// Why there is no `teardown`, absent beside one: a word mapped by
    /// `CLIDocuments.teardown`.
    let noTeardown: String?
    let googleMadeKey: Bool?

    enum CodingKeys: String, CodingKey {
        case farcast, name, abandoned, teardown, partial
        case noTeardown = "no_teardown"
        case googleMadeKey = "google_made_key"
    }
}
