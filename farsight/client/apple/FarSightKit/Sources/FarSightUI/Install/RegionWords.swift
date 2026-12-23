import FarSightCore

/// What the map, the list and the help say of a region, all in
/// the same words. What farcast's catalogue says is escaped, as every string
/// from outside the app is.
enum RegionWords {
    static func place(_ region: Region) -> String { Display.name(region.place) }

    /// The place alone, for the map: "Dallas" of "Dallas, Texas".
    static func short(_ region: Region) -> String {
        Display.name(region.place.split(separator: ",").first.map(String.init) ?? region.place)
    }

    /// The place and its country, for whoever does not know the place. One
    /// that is both is said once.
    static func named(_ region: Region) -> String {
        region.place == region.country ? place(region) : "\(place(region)), \(Display.name(region.country))"
    }

    static func spoken(_ region: Region) -> String {
        "\(named(region)), \(Display.name(region.id))"
    }

    static func state(_ region: Region, selected: Bool) -> String {
        ((selected ? ["selected"] : []) + (region.access == .open ? [] : [restricted.lowercased()])).joined(separator: ", ")
    }

    /// Several regions under the pointer, and what a press does there.
    static func crowd(_ count: Int) -> String { "\(count) regions here" }
    static let closer = "Click to zoom in"

    static let restricted = "Invoiced billing only"
    static let qualifies = "My billing qualifies"

    static func warning(_ region: Region) -> String {
        "Google opens \(place(region)) only to customers on invoiced billing, or buying through its reseller there. "
            + "Google decides who may use it, not FarCast."
    }
}
