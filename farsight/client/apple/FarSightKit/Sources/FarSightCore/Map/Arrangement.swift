import CoreGraphics

/// Where things sit on the map, in cells: each group's origin cell in its
/// instance's grid and each app's cell counted from it. Only groups and
/// apps are arranged — territories, gates, hosts and devices follow from
/// them, and the grid itself from the window (`WorldGeometry.grids`), so
/// windows of any size read one arrangement the same way and no resize can
/// make two things overlap.
///
/// The operator moves groups and apps, by whole cells. FarSight moves one
/// only to keep two things from overlapping when it loads a layout
/// (`completed`) — because the world changed, or because a saved layout
/// overlaps, as two windows' drops can make it. A drag itself is never
/// second-guessed, only refused. A client keeps the arrangement on its
/// device for now. ADR 0021 gives layout state to the FarSight server, so
/// it is to move there once that server exists.
public struct Arrangement: Codable, Sendable, Equatable {
    /// A cell of an instance's grid, or a step between two: a column and a
    /// row, either of which may be negative.
    public struct Cell: Codable, Hashable, Sendable {
        public var col: Int
        public var row: Int

        public init(col: Int, row: Int) {
            self.col = col
            self.row = row
        }

        public static let zero = Cell(col: 0, row: 0)

        public static func + (a: Cell, b: Cell) -> Cell {
            Cell(col: a.col + b.col, row: a.row + b.row)
        }

        public static func - (a: Cell, b: Cell) -> Cell {
            Cell(col: a.col - b.col, row: a.row - b.row)
        }
    }

    /// The cells a group's apps take, from its least column and row to its
    /// greatest, as one box.
    public typealias Box = (min: Cell, max: Cell)

    /// Group id → the cell its apps' offsets are counted from (its origin),
    /// in its instance's grid.
    public var groupOrigins: [String: Cell]
    /// App id → its offset from its group's origin, in cells.
    public var appOffsets: [String: Cell]

    public init(groupOrigins: [String: Cell] = [:], appOffsets: [String: Cell] = [:]) {
        self.groupOrigins = groupOrigins
        self.appOffsets = appOffsets
    }

    /// How many cells across a group's apps stand in the standard
    /// arrangement, and how many an instance's groups fill before the next
    /// row of groups begins.
    public static let across = 3

    /// An instance's room key: the key its room's cell is kept under, which
    /// is its system group's id, `<instance>/farcast-system`. `WorldIndex`
    /// holds every valid instance to exactly one system group with that id.
    public static func roomKey(_ instanceID: String) -> String {
        "\(instanceID)/\(Instance.systemNamespace)"
    }

    /// The arrangement a first look gets. In each instance the groups stand
    /// in the world's order, left to right, a row of groups wrapping before
    /// it would pass `across` cells; a group's apps stand in rows of up to
    /// `across`, and the next row of groups begins under the tallest group
    /// of the row before. FarCast's own components have no place. Each
    /// instance's room key (`roomKey`) holds its grid's first cell, where
    /// its first group stands: an instance with no applications keeps a
    /// room of one cell there.
    public static func standard(for world: World) -> Arrangement {
        var result = Arrangement()
        for instance in world.instances {
            result.groupOrigins[roomKey(instance.id)] = .zero
            var col = 0, row = 0, shelf = 0
            for group in instance.groups where !group.isSystem {
                let wide = max(1, min(group.apps.count, across))
                let rows = max(1, (group.apps.count + wide - 1) / wide)
                if col > 0 && col + wide > across {
                    row += shelf
                    col = 0
                    shelf = 0
                }
                result.groupOrigins[group.id] = Cell(col: col, row: row)
                for (i, app) in group.apps.enumerated() {
                    result.appOffsets[app.id] = Cell(col: i % wide, row: i / wide)
                }
                col += wide
                shelf = max(shelf, rows)
            }
        }
        return result
    }

    /// This arrangement for `world`.
    ///
    /// What it already places keeps its cell. What it lacks goes where
    /// nothing is: a new app to the right of its group's apps, on their top
    /// row; a new group below its instance's groups, at their left edge. An
    /// app on a sibling's cell moves to the right of its group's apps, on
    /// their top row; a group whose cells overlap another group's moves
    /// below its instance's groups. Where a group or app that comes back
    /// finds its place taken, the world's order decides which one moves:
    /// the one later in it. Entries for groups and apps the world no longer
    /// has are kept, so a layout survives an instance being away.
    ///
    /// Instances stack in the world's order and never share rows, so no
    /// instance moves for another. Only the world's first instance may have
    /// rows above its grid's first: in any other, a group reaching above
    /// it first moves down by as few rows as bring it to the first.
    ///
    /// FarCast's own components have no place. An instance with no
    /// applications keeps its room (`roomKey`), and an instance whose room
    /// is kept is never new: when its applications arrive, they take the
    /// fallback's packing, moved so its first group stands where the room
    /// stood.
    public func completed(for world: World, from fallback: Arrangement) -> Arrangement {
        var result = self
        for (position, instance) in world.instances.enumerated() {
            let groups = instance.groups.filter { !$0.isSystem }
            let room = Self.roomKey(instance.id)
            if groups.isEmpty {
                if result.groupOrigins[room] == nil {
                    result.groupOrigins[room] = fallback.groupOrigins[room] ?? .zero
                }
                continue
            }
            var changed = Set<String>()
            // A former room: none of its groups has a place yet, its room
            // has one. Its groups take the fallback's packing, shifted so
            // the first the fallback places stands at the room's cell.
            if let anchor = result.groupOrigins[room], !groups.contains(where: { result.groupOrigins[$0.id] != nil }) {
                let shift = groups.lazy.compactMap { fallback.groupOrigins[$0.id] }.first.map { anchor - $0 }
                for group in groups {
                    changed.insert(group.id)
                    if let origin = fallback.groupOrigins[group.id], let shift {
                        result.groupOrigins[group.id] = origin + shift
                    } else {
                        result.groupOrigins[group.id] = anchor
                    }
                }
            }
            // Rows above the grid's first belong to the instance above.
            if position > 0 {
                for group in groups {
                    guard let origin = result.groupOrigins[group.id] else { continue }
                    let top = result.box(of: group, origin: origin).min.row
                    if top < 0 {
                        result.groupOrigins[group.id] = origin + Cell(col: 0, row: -top)
                        changed.insert(group.id)
                    }
                }
            }
            var placed: Box? = groups.compactMap { group in
                result.groupOrigins[group.id].map { result.box(of: group, origin: $0) }
            }.reduce(nil) { Self.union($0, $1) }

            for group in groups {
                if result.groupOrigins[group.id] == nil {
                    changed.insert(group.id)
                    if let placed {
                        result.groupOrigins[group.id] = Cell(col: placed.min.col, row: placed.max.row + 1)
                    } else {
                        result.groupOrigins[group.id] = fallback.groupOrigins[group.id] ?? .zero
                    }
                }
                let known = group.apps.compactMap { result.appOffsets[$0.id] }
                var next = (known.map(\.col).max() ?? -1) + 1
                let row = known.map(\.row).min() ?? 0
                for app in group.apps where result.appOffsets[app.id] == nil {
                    changed.insert(group.id)
                    if known.isEmpty {
                        result.appOffsets[app.id] = fallback.appOffsets[app.id] ?? Cell(col: next, row: row)
                    } else {
                        result.appOffsets[app.id] = Cell(col: next, row: row)
                        next += 1
                    }
                }
                if result.unstackApps(of: group) { changed.insert(group.id) }
                if let origin = result.groupOrigins[group.id] {
                    placed = Self.union(placed, result.box(of: group, origin: origin))
                }
            }
            result.unstack(instance, moving: changed)
        }
        return result
    }

    /// Moves apps of `group` off each other: each app on a cell an app
    /// before it takes goes to the right of the group's apps, on their top
    /// row. Returns whether any moved.
    mutating func unstackApps(of group: AppGroup) -> Bool {
        let all = group.apps.compactMap { appOffsets[$0.id] }
        // Movers go right of every app of the group, not only those placed
        // so far, so none lands on a sibling that was never in the way.
        var right = all.map(\.col).max() ?? 0
        let top = all.map(\.row).min() ?? 0
        var taken = Set<Cell>()
        var moved = false
        for app in group.apps {
            guard var cell = appOffsets[app.id] else { continue }
            if taken.contains(cell) {
                right += 1
                cell = Cell(col: right, row: top)
                appOffsets[app.id] = cell
                moved = true
            }
            taken.insert(cell)
        }
        return moved
    }

    /// Moves groups of `instance` off each other: each group whose cells
    /// overlap those of one placed before it goes below all of them, at
    /// their left edge. Groups in `moving` are placed last, so they are the
    /// ones that move. FarCast's own group has no place, so it is left out.
    mutating func unstack(_ instance: Instance, moving: Set<String>) {
        let groups = instance.groups.filter { !$0.isSystem }
        let order = groups.filter { !moving.contains($0.id) } + groups.filter { moving.contains($0.id) }
        // Movers go below every group of the instance, not only those placed
        // so far, so none lands on a group that was never in the way.
        var all: Box? = groups.compactMap { group in groupOrigins[group.id].map { box(of: group, origin: $0) } }
            .reduce(nil) { Self.union($0, $1) }
        var boxes: [Box] = []
        for group in order {
            guard let origin = groupOrigins[group.id] else { continue }
            var box = box(of: group, origin: origin)
            if let bound = all, boxes.contains(where: { Self.overlap($0, box) }) {
                let shift = Cell(col: bound.min.col - box.min.col, row: bound.max.row + 1 - box.min.row)
                groupOrigins[group.id] = origin + shift
                box = (box.min + shift, box.max + shift)
                all = Self.union(bound, box)
            }
            boxes.append(box)
        }
    }

    /// Whether this arrangement has anything a drop must not cause: two
    /// apps of an instance on one cell, two groups of an instance whose
    /// cells overlap, or a group reaching above its grid's first row in any
    /// instance but the world's first, where its rows would lie in the
    /// instance above. It needs no geometry: two groups' frames overlap
    /// exactly where their cells do.
    public func hasConflicts(for world: World) -> Bool {
        for (position, instance) in world.instances.enumerated() {
            var cells = Set<Cell>()
            var boxes: [Box] = []
            for group in instance.groups where !group.isSystem {
                let origin = groupOrigins[group.id] ?? .zero
                for app in group.apps where !cells.insert(origin + (appOffsets[app.id] ?? .zero)).inserted {
                    return true
                }
                let box = box(of: group, origin: origin)
                if position > 0 && box.min.row < 0 { return true }
                if boxes.contains(where: { Self.overlap($0, box) }) { return true }
                boxes.append(box)
            }
        }
        return false
    }

    /// The cells `group`'s apps take with its origin at `origin`, as one
    /// box; a group with no apps takes its origin's cell.
    public func box(of group: AppGroup, origin: Cell) -> Box {
        let cells = group.apps.map { origin + (appOffsets[$0.id] ?? .zero) }
        guard let first = cells.first else { return (origin, origin) }
        return cells.dropFirst().reduce((first, first)) { box, cell in
            (Cell(col: min(box.min.col, cell.col), row: min(box.min.row, cell.row)),
             Cell(col: max(box.max.col, cell.col), row: max(box.max.row, cell.row)))
        }
    }

    /// The box round both, or the one given.
    static func union(_ a: Box?, _ b: Box) -> Box {
        guard let a else { return b }
        return (Cell(col: min(a.min.col, b.min.col), row: min(a.min.row, b.min.row)),
                Cell(col: max(a.max.col, b.max.col), row: max(a.max.row, b.max.row)))
    }

    /// Whether two boxes share a cell.
    static func overlap(_ a: Box, _ b: Box) -> Bool {
        a.min.col <= b.max.col && b.min.col <= a.max.col && a.min.row <= b.max.row && b.min.row <= a.max.row
    }
}
