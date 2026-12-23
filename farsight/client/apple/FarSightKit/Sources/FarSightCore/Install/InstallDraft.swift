/// The wizard's one form (S2): where the instance runs, its name, its
/// project and its limit. Everything the app can offer is chosen, not typed;
/// what is typed is typed by choice (the operator's rule, 2026-12-21).
public struct InstallDraft: Sendable, Equatable {
    /// Why the region is the one selected.
    public enum RegionReason: Sendable, Equatable {
        case suggested(RegionSuggestion.Reason)
        case picked
    }

    /// The limit, which has no default: none until the operator says one.
    public enum Cost: Sendable, Equatable {
        case notChosen
        /// One of farcast's amounts, in cents.
        case amount(Int)
        /// The exception, as typed, in dollars.
        case other(String)
    }

    /// The project, a new one unless the operator says otherwise.
    public enum Project: Sendable, Equatable {
        case new
        /// As pasted.
        case existing(String)
    }

    /// Where it is to run: none until the operator says, since it is theirs
    /// to say who holds their data and bills them.
    public var cloud: CloudProvider?
    /// "" until the offer comes.
    public private(set) var regionID = ""
    public private(set) var regionReason: RegionReason = .suggested(.catalogueDefault)
    /// Said for the selected region alone: selecting another takes it back.
    public var restrictedAcknowledged = false
    public var name = ""
    public var project: Project = .new
    public var cost: Cost = .notChosen

    public init() {}

    /// Selects a region the operator picked on the map or in the list.
    public mutating func pick(_ id: String) {
        guard id != regionID || regionReason != .picked else { return }
        if id != regionID { restrictedAcknowledged = false }
        regionID = id
        regionReason = .picked
    }

    /// Selects the region the wizard opens on.
    mutating func suggest(_ suggestion: RegionSuggestion) {
        regionID = suggestion.id
        regionReason = .suggested(suggestion.reason)
        restrictedAcknowledged = false
    }

    // MARK: - What is still to be said

    /// One thing the form still needs, in its order down the screen.
    public enum Need: Sendable, Equatable, Hashable, CaseIterable {
        /// A cloud FarCast can be installed on.
        case cloud
        case region
        /// The region takes only some customers, and the operator has not
        /// said they are one.
        case acknowledgement
        case name
        case project
        case cost
    }

    /// What Continue waits for; empty when the form is whole.
    public func needs(in catalogue: RegionCatalogue) -> [Need] {
        var needs: [Need] = cloud?.isReady == true ? [] : [.cloud]
        if let region = catalogue.region(regionID) {
            if region.access != .open, !restrictedAcknowledged { needs.append(.acknowledgement) }
        } else {
            needs.append(.region)
        }
        if nameProblem != nil { needs.append(.name) }
        if projectProblem != nil { needs.append(.project) }
        if costLimitCents == nil { needs.append(.cost) }
        return needs
    }

    /// The form as farcast is asked it; nil while it needs something.
    public func inputs(in catalogue: RegionCatalogue) -> InstallInputs? {
        guard needs(in: catalogue).isEmpty, let cloud, let costLimitCents else { return nil }
        let project: InstallProject = switch project {
        case .new: .new
        case .existing(let text): .existing(Self.trimmed(text))
        }
        return InstallInputs(cloud: cloud, name: name, project: project, region: regionID, costLimitCents: costLimitCents)
    }

    // MARK: - The name

    public enum NameProblem: Sendable, Equatable {
        case empty
        /// It begins "farcast-", which FarCast puts on the instance's own
        /// resources itself.
        case reservedPrefix
        case shape
    }

    /// farcast's own rule (`InstanceName`), checked as it is typed.
    public var nameProblem: NameProblem? {
        if name.isEmpty { return .empty }
        if name.utf8.starts(with: "farcast-".utf8) { return .reservedPrefix }
        return InstanceName.isReadable(name) ? nil : .shape
    }

    // MARK: - The project

    public enum ProjectProblem: Sendable, Equatable {
        case empty
        /// Digits alone: the project's number.
        case number
        /// Spaces or capitals: the project's name.
        case displayName
        case shape
    }

    /// What is wrong with a pasted project; nil for a new one, or an ID.
    public var projectProblem: ProjectProblem? {
        guard case .existing(let text) = project else { return nil }
        let id = Self.trimmed(text)
        if id.isEmpty { return .empty }
        if SetupLines.matches(.project, id) { return nil }
        if id.utf8.allSatisfy({ (UInt8(ascii: "0")...UInt8(ascii: "9")).contains($0) }) { return .number }
        if id.contains(where: { $0.isWhitespace || $0.isUppercase }) { return .displayName }
        return .shape
    }

    // MARK: - The limit

    /// The limit in cents; nil until one is chosen, or while the typed one
    /// is no positive amount.
    public var costLimitCents: Int? {
        switch cost {
        case .notChosen: nil
        case .amount(let cents): cents
        case .other(let text): Self.cents(text)
        }
    }

    /// Dollars as typed, "150" or "149.50", a leading "$" allowed: nil for
    /// anything else, for nothing, and past what a world's figures hold.
    static func cents(_ text: String) -> Int? {
        var text = trimmed(text)
        if text.hasPrefix("$") { text = trimmed(String(text.dropFirst())) }
        let parts = text.split(separator: ".", omittingEmptySubsequences: false)
        guard (1...2).contains(parts.count), (1...10).contains(parts[0].utf8.count) else { return nil }
        let digits = UInt8(ascii: "0")...UInt8(ascii: "9")
        guard parts.allSatisfy({ $0.utf8.allSatisfy(digits.contains) }), let dollars = Int(parts[0]) else { return nil }
        var cents = 0
        if parts.count == 2 {
            guard (1...2).contains(parts[1].utf8.count), let rest = Int(parts[1]) else { return nil }
            cents = parts[1].utf8.count == 1 ? rest * 10 : rest
        }
        let total = dollars * 100 + cents
        return (1...World.maxCents).contains(total) ? total : nil
    }

    private static func trimmed(_ text: String) -> String {
        let scalars = text.drop(while: \.isWhitespace)
        return String(scalars.reversed().drop(while: \.isWhitespace).reversed())
    }
}
