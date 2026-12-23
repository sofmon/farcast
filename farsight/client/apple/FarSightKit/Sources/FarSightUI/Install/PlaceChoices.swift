import SwiftUI
import FarSightCore

/// Where it runs: a map of the world, the places nearest a press each, and
/// every one in a list. It is picked and never typed (the operator's rule,
/// 2026-12-21).
struct PlaceChoices: View {
    let journey: InstallJourney
    @State private var map = RegionMapModel()
    @Environment(\.installSize) private var size
    @Environment(\.palette) private var palette

    private var draft: InstallDraft { journey.draft }

    var body: some View {
        if let catalogue = journey.offer?.catalogue {
            let regions = catalogue.sections.flatMap(\.regions)
            VStack(spacing: size.gap) {
                InstallPane(padding: 12, fills: size == .wide || !journey.listsPlaces) {
                    ZStack(alignment: .topTrailing) {
                        if journey.listsPlaces {
                            PlaceList(sections: catalogue.sections, selected: draft.regionID, pick: pick)
                                .padding(.top, size == .wide ? 0 : 34)
                        } else {
                            RegionMap(regions: regions, selected: draft.regionID, map: map, pick: choose)
                        }
                        Button {
                            journey.listsPlaces.toggle()
                            journey.picked[.place] = journey.listsPlaces ? "list" : nil
                        } label: {
                            Label(journey.listsPlaces ? "Map" : "List", systemImage: journey.listsPlaces ? "map" : "list.bullet")
                        }
                        .hudButton()
                        .padding(4)
                    }
                }
                .frame(height: size == .wide ? nil : journey.listsPlaces ? nil : size == .phone ? 190 : 290)
                if size == .wide || !journey.listsPlaces { near(regions) }
                if let region = catalogue.region(draft.regionID), region.access != .open {
                    InstallPane(padding: 14, fills: false) {
                        Toggle(isOn: Binding(get: { draft.restrictedAcknowledged }, set: { on in journey.model.edit { $0.draft.restrictedAcknowledged = on } })) {
                            Text(verbatim: "\(RegionWords.restricted). \(RegionWords.qualifies).").font(.title3)
                        }
                    }
                }
            }
        } else {
            InstallWaiting(journey: journey, text: "Reading the places…")
        }
    }

    private func choose(_ id: String) {
        journey.picked[.place] = nil
        journey.model.edit { $0.draft.pick(id) }
    }

    /// From a card or the list; the map then goes to a place out of sight. A
    /// dot pressed on the map is where the operator is looking already.
    private func pick(_ id: String) {
        choose(id)
        if let region = journey.offer?.catalogue.region(id) { map.reveal(region) }
    }

    /// The suggested place and the open ones nearest it, a press each.
    private func near(_ regions: [Region]) -> some View {
        let middle = regions.first { $0.id == journey.home }
        let close = middle.map { middle in
            regions.filter { $0.access == .open }.sorted { Self.span($0, middle) < Self.span($1, middle) }.prefix(4)
        } ?? []
        let tiles = ForEach(Array(close)) { region in
            InstallTile(padding: 14, isChosen: region.id == draft.regionID) { pick(region.id) } content: {
                VStack(alignment: .leading, spacing: 3) {
                    Text(verbatim: RegionWords.short(region)).font(.title3.weight(.semibold))
                    Text(verbatim: Display.name(region.country)).foregroundStyle(palette.secondaryText)
                }
                .lineLimit(1)
                .minimumScaleFactor(0.8)
            }
        }
        return Group {
            if size == .phone {
                LazyVGrid(columns: [GridItem(spacing: size.gap), GridItem()], spacing: size.gap) { tiles }
            } else {
                HStack(spacing: size.gap) { tiles }
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    /// Enough to order places by, and never shown.
    private static func span(_ a: Region, _ b: Region) -> Double {
        let rad = Double.pi / 180
        let (la, lb) = (Double(a.latitude) * rad, Double(b.latitude) * rad)
        return acos(min(max(sin(la) * sin(lb) + cos(la) * cos(lb) * cos(Double(a.longitude - b.longitude) * rad), -1), 1))
    }
}

/// Every place at once, in columns by continent: nothing to scroll.
struct PlaceList: View {
    let sections: [RegionCatalogue.Section]
    let selected: String
    let pick: (String) -> Void
    @Environment(\.palette) private var palette
    @Environment(\.installSize) private var size

    var body: some View {
        let columns = columns
        HStack(alignment: .top, spacing: size == .phone ? 0 : 14) {
            ForEach(columns.indices, id: \.self) { i in
                VStack(alignment: .leading, spacing: 1) {
                    ForEach(columns[i]) { section in
                        Text(verbatim: section.continent.rawValue)
                            .font(size == .phone ? .system(size: 14, weight: .semibold) : .callout.weight(.semibold))
                            .foregroundStyle(palette.secondaryText)
                            .lineLimit(1)
                            .padding(.leading, inset)
                            .padding(.bottom, 3)
                            .padding(.top, section.id == columns[i].first?.id ? 4 : 12)
                            .accessibilityAddTraits(.isHeader)
                        ForEach(section.regions) { region in row(region) }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .topLeading)
                // Read a continent at a time, and not across them.
                .accessibilityElement(children: .contain)
            }
        }
        .padding(.top, 4)
    }

    private func row(_ region: Region) -> some View {
        let isChosen = region.id == selected
        return Button { pick(region.id) } label: {
            HStack(spacing: 4) {
                Text(verbatim: RegionWords.short(region)).fontWeight(isChosen ? .semibold : .regular).lineLimit(1).minimumScaleFactor(0.75)
                if region.access != .open { Image(systemName: "diamond").font(.caption2).foregroundStyle(palette.warning) }
                Spacer(minLength: 0)
            }
            .font(size == .phone ? .system(size: 14) : .body)
            .padding(.horizontal, inset)
            .padding(.vertical, size == .phone ? 6.5 : 2)
            .fixedSize(horizontal: false, vertical: true)
            .background { if isChosen { Capsule().fill(palette.focus.opacity(0.35)) } }
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .help(RegionWords.spoken(region))
        .accessibilityLabel(Text(verbatim: RegionWords.spoken(region)))
        .accessibilityValue(Text(verbatim: RegionWords.state(region, selected: isChosen)))
    }

    private var inset: CGFloat { size == .phone ? 5 : 8 }

    /// Every continent, over three columns of about one length.
    private var columns: [[RegionCatalogue.Section]] {
        var columns: [[RegionCatalogue.Section]] = [[], [], []]
        for section in sections.sorted(by: { $0.regions.count > $1.regions.count }) {
            let shortest = columns.indices.min { Self.lines(columns[$0]) < Self.lines(columns[$1]) } ?? 0
            columns[shortest].append(section)
        }
        return columns
    }

    private static func lines(_ column: [RegionCatalogue.Section]) -> Int { column.reduce(0) { $0 + $1.regions.count + 2 } }
}
