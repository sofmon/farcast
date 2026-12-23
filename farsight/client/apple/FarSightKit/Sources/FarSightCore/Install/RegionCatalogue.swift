/// The regions the install wizard offers, as farcast lists them: the offer
/// of `farcast install --check` alone (docs/design/install-wizard-design.md
/// §5.12). The app holds no list of its own, asks no server for one, and
/// takes no typed region: a region newer than the catalogue is a terminal's.
public struct RegionCatalogue: Sendable, Equatable {
    /// The day the list was checked against the provider's pages,
    /// "2026-12-22".
    public var asOf: String
    /// farcast's default region, selected when the time zone gives none.
    public var defaultID: String
    public var regions: [Region]

    public init(asOf: String, defaultID: String, regions: [Region]) {
        self.asOf = asOf
        self.defaultID = defaultID
        self.regions = regions
    }

    public func region(_ id: String) -> Region? {
        regions.first { $0.id == id }
    }

    /// One continent of the list beside the map.
    public struct Section: Sendable, Equatable, Identifiable {
        public var continent: Continent
        /// Alphabetical by place.
        public var regions: [Region]
        public var id: Continent { continent }
    }

    /// The list beside the map: the continents that hold a region, in
    /// `Continent`'s order, places alphabetical within each.
    public var sections: [Section] {
        Continent.allCases.compactMap { continent in
            let held = regions.filter { $0.continent == continent }
                .sorted { ($0.place, $0.id) < ($1.place, $1.id) }
            return held.isEmpty ? nil : Section(continent: continent, regions: held)
        }
    }

    /// The region selected when the wizard opens, and why it was: the one
    /// the catalogue gives for this Mac's time zone, or its default when it
    /// lists no such time zone. A restricted region is never one of them.
    public func suggestion(timeZone: String) -> RegionSuggestion {
        if let region = regions.first(where: { $0.access == .open && $0.timeZones.contains(timeZone) }) {
            return RegionSuggestion(id: region.id, reason: .timeZone)
        }
        return RegionSuggestion(id: defaultID, reason: .catalogueDefault)
    }
}

/// The region selected before the operator picks one.
public struct RegionSuggestion: Sendable, Equatable {
    public enum Reason: Sendable, Equatable {
        case timeZone
        case catalogueDefault
    }

    public var id: String
    public var reason: Reason

    public init(id: String, reason: Reason) {
        self.id = id
        self.reason = reason
    }
}

/// One region of the catalogue.
public struct Region: Sendable, Equatable, Identifiable {
    /// The provider's public name for it, "europe-west4".
    public var id: String
    /// The provider's own name for where it is, "Eemshaven".
    public var place: String
    public var country: String
    public var continent: Continent
    /// Whole degrees, about 100 km: an area, never a site.
    public var latitude: Int
    public var longitude: Int
    public var access: Access
    /// The time zones whose suggestion it is.
    public var timeZones: [String]

    public enum Access: Sendable, Equatable {
        case open
        /// Only customers on invoiced billing, or buying through the
        /// provider's reseller. farcast warns on it and never refuses, so
        /// the wizard takes it once the operator says their billing
        /// qualifies.
        case invoicedBillingOnly
    }

    public init(
        id: String, place: String, country: String, continent: Continent,
        latitude: Int, longitude: Int, access: Access = .open, timeZones: [String] = []
    ) {
        self.id = id
        self.place = place
        self.country = country
        self.continent = continent
        self.latitude = latitude
        self.longitude = longitude
        self.access = access
        self.timeZones = timeZones
    }
}

/// The six groups the list is in, in its order.
public enum Continent: String, Sendable, Equatable, Hashable, CaseIterable {
    case africa = "Africa"
    case asiaPacific = "Asia Pacific"
    case europe = "Europe"
    case middleEast = "Middle East"
    case northAmerica = "North America"
    case southAmerica = "South America"
}
