import CoreGraphics

/// Plans every line that crosses an instance's wall, and places the hosts
/// and devices from the plan. `WorldGeometry` keeps what it gives; `Router`
/// draws it.
///
/// The rule, in two sentences. Every line that crosses a wall runs level at
/// its own app's height, and where a panel or a group's name stands in its
/// way it bends, in the gap before it, into the street above or below whose
/// way on to the wall is cheapest, then runs level again. Lines that share a
/// gate's band keep the order they arrive in, spaced `Metrics.lineSpread`
/// apart inside their own street, and each host and device stands level with
/// where its lines cross.
///
/// A street's cost is how far it is from the line's height, with three
/// weights: the street above costs half a panel more (so a row of panels
/// sends its lines below, and a small drag does not flip them), the strip
/// along the wall's foot a panel more, and each line its path would cross,
/// inside the walls or a device's climb, a panel more. A bend narrower than
/// a third of its climb costs three times what it lacks. A line weighs each
/// street with the cheapest way on from it, `Metrics.lookAhead` bends ahead.
/// Lines inside a wall are not planned: `Router.between` draws them, and the
/// plan steers round them.
///
/// It reads the world's arrays in order, never a dictionary's, and takes the
/// connections in order of id, and every tie breaks by name, then id, so
/// the plan is the same whatever order a snapshot lists its connections in.
struct LinePlanner {
    private(set) var plans: [String: WorldGeometry.LinePlan] = [:]
    private(set) var hosts: [String: CGRect] = [:]
    private(set) var devices: [String: CGRect] = [:]

    private typealias Bend = WorldGeometry.LinePlan.Bend

    /// Lines to one host arrive spread along its middle, at most this far
    /// apart from the first to the last.
    private static let hostArrivals = Metrics.host.height - 40
    /// Lines from one device leave it spread along its middle, at most this
    /// far apart from the first to the last.
    private static let deviceExits = Metrics.device.height - 60
    /// Two lines that cross this near an end they share are not counted as
    /// crossing: they meet there.
    private static let sharedEnd: CGFloat = 260
    /// The most bends a line plans; past them it runs on as it is.
    private static let mostBends = 12
    /// How many points along each segment a line is sampled at when a street
    /// is weighed by the lines it would cross.
    private static let innerSamples = 24, streetSamples = 16

    init(
        world: World,
        index: WorldIndex,
        apps: [String: CGRect],
        groups: [String: WorldGeometry.GroupFrame],
        territories: [String: WorldGeometry.Territory]
    ) {
        let spread = Metrics.lineSpread, panelHeight = Metrics.panel.height

        // The instances on the map, in the world's order, each with its
        // groups and apps in order.
        var instances: [Place] = []
        var placeOf: [String: Int] = [:]
        for instance in world.instances {
            guard let territory = territories[instance.id] else { continue }
            var groupsHere: [GroupPlace] = []
            var appsHere: [(id: String, rect: Block)] = []
            for group in instance.groups {
                guard let frame = groups[group.id] else { continue }
                groupsHere.append(GroupPlace(
                    frame: Block(frame.frame),
                    header: Block(frame.header),
                    name: Self.nameBlock(group, header: Block(frame.header))
                ))
                for app in group.apps {
                    if let rect = apps[app.id] { appsHere.append((app.id, Block(rect))) }
                }
            }
            let gate = territory.inGate
            let pad = spread / 2
            placeOf[instance.id] = instances.count
            instances.append(Place(
                id: instance.id,
                frame: Block(territory.frame),
                lo: gate.y0 + pad,
                hi: max(gate.y0 + pad, gate.y1 - pad),
                groups: groupsHere,
                apps: appsHere
            ))
        }

        // The connections in order of id.
        let connections = world.connections.stablySorted { Self.compare($0.id, $1.id) < 0 }

        // The lines that cross a wall: egress, from an app to its host, and a
        // device's line to an app, each in its app's own instance.
        var lines: [Line] = []
        for connection in connections {
            let isEgress: Bool
            switch connection.kind {
            case .egress: isEgress = true
            case .tunnel, .keeper: isEgress = false
            case .storage, .appToApp, .watch: continue
            }
            guard let instance = index.instanceID(of: connection), let place = placeOf[instance] else { continue }
            let appID: String, farID: String, farName: String
            if isEgress {
                guard let app = connection.from.appID, case .host(let id) = connection.to,
                      let host = index.hosts[id], territories[host.instanceID] != nil else { continue }
                (appID, farID, farName) = (app, id, host.name)
            } else {
                guard case .device(let id) = connection.from, let app = connection.to.appID,
                      let device = index.devices[id] else { continue }
                (appID, farID, farName) = (app, id, device.name)
            }
            guard index.instanceID(ofApp: appID) == instance, let rect = apps[appID] else { continue }
            lines.append(Line(
                connection: connection, isEgress: isEgress, place: place,
                app: appID, appRect: Block(rect), far: farID, farName: farName
            ))
        }

        // The height each line wants at its app: its middle, an app's
        // several lines spread at the pitch of what stands at their far ends
        // (hosts, devices), so those can stand level with them.
        var perApp: [[Int]] = []
        var perAppKey: [String: Int] = [:]
        for (i, line) in lines.enumerated() {
            let key = "\(line.isEgress ? "out" : "in")|\(line.app)"
            if let k = perAppKey[key] { perApp[k].append(i) } else { perAppKey[key] = perApp.count; perApp.append([i]) }
        }
        let room = panelHeight - 2 * spread
        for k in perApp.indices {
            perApp[k] = perApp[k].stablySorted { a, b in
                let byName = Self.compare(lines[a].farName, lines[b].farName)
                return byName != 0 ? byName < 0 : Self.compare(lines[a].id, lines[b].id) < 0
            }
            let list = perApp[k], n = list.count
            let pitch = lines[list[0]].isEgress
                ? Metrics.host.height + Metrics.hostGap : Metrics.device.height + Metrics.deviceGap
            let step = n > 1 ? min(pitch, room / CGFloat(n - 1)) : 0
            for (i, l) in list.enumerated() {
                let place = instances[lines[l].place]
                let yApp = lines[l].appRect.midY + (CGFloat(i) - CGFloat(n - 1) / 2) * step
                lines[l].want = min(max(yApp, place.lo), place.hi)
            }
        }

        // What a street choice is weighed against: the lines inside the
        // walls, which this does not move, and where each device's lines
        // climb if every line ran level (a device level with their mean).
        var inner: [Inner] = []
        for connection in connections where !connection.crossesWall {
            guard let a = connection.from.appID.flatMap({ apps[$0] }),
                  let b = connection.to.appID.flatMap({ apps[$0] }) else { continue }
            let points = Self.sampled([Router.between(a, b)], Self.innerSamples)
            inner.append(Inner(from: connection.from, to: connection.to, points: points, box: Box(points)))
        }
        var prelim: [String: [CGFloat]] = [:]
        for line in lines where !line.isEgress { prelim[line.far, default: []].append(line.want) }
        let climbs = lines.filter { !$0.isEgress }.map { line in
            let dy = Self.mean(prelim[line.far] ?? [line.want])
            return Climb(device: line.far, lo: min(dy, line.want), hi: max(dy, line.want))
        }

        // Each line's way from its app to its wall.
        let shared = Shared(instances: instances, inner: inner, climbs: climbs)
        for i in lines.indices { Self.trace(&lines[i], shared) }

        // Each band orders its lines as they arrive, then spaces them a line
        // spread apart inside their own streets where those hold them, and
        // closer, as a bundle, where they do not. Lines are taken in the
        // order they join their last street, farthest from the wall first;
        // one that joins a street another line already runs in stays on the
        // side it comes from, so neither crosses the other.
        for (p, place) in instances.enumerated() {
            for isEgress in [false, true] {
                let mine = lines.indices.filter { lines[$0].place == p && lines[$0].isEgress == isEgress }
                    .stablySorted { a, b in
                        let one = lines[a], other = lines[b]
                        if one.distance != other.distance { return one.distance > other.distance }
                        if one.previous != other.previous { return one.previous < other.previous }
                        if one.lane != other.lane { return one.lane < other.lane }
                        return Self.compare(one.id, other.id) < 0
                    }
                var order: [Int] = []
                for s in mine {
                    let S = lines[s]
                    let at = order.filter { f in
                        let F = lines[f]
                        func byLane() -> Bool { F.lane < S.lane || (F.lane == S.lane && Self.compare(F.id, S.id) < 0) }
                        guard F.outer.lo <= S.outer.hi && S.outer.lo <= F.outer.hi else { return byLane() }
                        // F is level in the street before S bends into it: S
                        // stays on the side it comes from. Else both bend
                        // together, and keep the order they had before.
                        let height = F.distance >= S.startDistance - 1e-6 ? F.lane : F.previous
                        if height != S.previous { return height < S.previous }
                        return byLane()
                    }.count
                    order.insert(s, at: at)
                }
                var items = order.map { l in
                    Item(want: lines[l].lane, inner: lines[l].inner, outer: lines[l].outer)
                }
                Self.space(&items, gap: spread, lo: place.lo, hi: place.hi)
                for (k, l) in order.enumerated() { lines[l].y = items[k].at }
            }
        }

        // Where each line meets its app: a line that runs level from it
        // leaves level with where it crosses; one that bends at once leaves
        // from the side it bends to; an app's lines leave in the order they
        // cross. A line that leaves from the top or bottom edge stands
        // `Metrics.sideExit` in from the corner, a line spread apart, the one
        // that climbs farthest outermost.
        for list in perApp {
            let first = lines[list[0]]
            let a = first.appRect, edge = first.isEgress ? a.maxX : a.x
            for side in [Bend.Side.top, .bottom] {
                let leaving = list.filter { lines[$0].bends.first?.side == side }.stablySorted { p, q in
                    let dy = side == .top ? lines[q].y - lines[p].y : lines[p].y - lines[q].y
                    return dy != 0 ? dy < 0 : Self.compare(lines[p].id, lines[q].id) < 0
                }
                for (i, l) in leaving.enumerated() {
                    lines[l].bends[0].startX = edge - lines[l].direction * min(Metrics.sideExit + CGFloat(i) * spread, a.w - spread)
                }
            }
            let level = list.filter { lines[$0].bends.first?.side == nil }
            var exits = level.map { l -> Item in
                let line = lines[l]
                guard let bend = line.bends.first else { return Item(want: line.y) }
                let target = line.bends.count == 1 ? line.y : bend.to
                let atOnce = abs(bend.startX - edge) < 1
                return Item(want: atOnce ? min(max(target, a.y + spread), a.maxY - spread) : line.want)
            }
            let sorted = Array(zip(level, exits)).stablySorted { p, q in
                let yp = lines[p.0].y, yq = lines[q.0].y
                return yp != yq ? yp < yq : Self.compare(lines[p.0].id, lines[q.0].id) < 0
            }
            exits = sorted.map(\.1)
            let lo = exits.reduce(a.y + spread) { min($0, $1.want) }
            let hi = exits.reduce(a.maxY - spread) { max($0, $1.want) }
            for l in list { lines[l].exit = a.midY }
            for k in exits.indices { exits[k].lo = lo; exits[k].hi = hi }
            if !exits.isEmpty, !Self.place(&exits, gap: spread) {
                Self.place(&exits, gap: exits.count > 1 ? max(0, (hi - lo) / CGFloat(exits.count - 1)) : 0)
            }
            for (k, pair) in sorted.enumerated() { lines[pair.0].exit = exits[k].at }
        }

        // Hosts stand level with the mean of their lines' crossings,
        // stacked so none overlap and none stands above its territory's top.
        // A host with no line goes below the rest. Lines to one host arrive
        // spread along it.
        var arrival = [CGFloat](repeating: 0, count: lines.count)
        // Each host's egress lines, in the lines' order.
        var egressTo: [String: [Int]] = [:]
        for l in lines.indices where lines[l].isEgress { egressTo[lines[l].far, default: []].append(l) }
        for place in instances {
            var items: [(host: Host, item: Item)] = [], rest: [Host] = []
            for host in world.hosts where host.instanceID == place.id {
                let mine = (egressTo[host.id] ?? []).stablySorted { a, b in
                    lines[a].y != lines[b].y ? lines[a].y < lines[b].y : Self.compare(lines[a].id, lines[b].id) < 0
                }
                let n = mine.count
                let step = n > 1 ? min(spread, Self.hostArrivals / CGFloat(n - 1)) : 0
                for (k, l) in mine.enumerated() { arrival[l] = (CGFloat(k) - CGFloat(n - 1) / 2) * step }
                if mine.isEmpty {
                    rest.append(host)
                } else {
                    let want = Self.mean(mine.map { lines[$0].y })
                    items.append((host, Item(want: want, lo: place.frame.y + Metrics.host.height / 2, hi: .infinity)))
                }
            }
            items = items.stablySorted { p, q in
                p.item.want != q.item.want ? p.item.want < q.item.want : Self.compare(p.host.name, q.host.name) < 0
            }
            var stack = items.map(\.item)
            Self.place(&stack, gap: Metrics.host.height + Metrics.hostGap)
            let x = place.frame.maxX + Metrics.hostOffset
            var bottom = stack.last.map { $0.at + Metrics.host.height / 2 } ?? place.frame.y - Metrics.hostGap
            for (k, entry) in items.enumerated() {
                hosts[entry.host.id] = CGRect(origin: CGPoint(x: x, y: stack[k].at - Metrics.host.height / 2), size: Metrics.host)
            }
            for host in rest.stablySorted(by: Self.byName) {
                hosts[host.id] = CGRect(origin: CGPoint(x: x, y: bottom + Metrics.hostGap), size: Metrics.host)
                bottom += Metrics.hostGap + Metrics.host.height
            }
        }

        // Devices stand in the column left of every wall, each level with
        // the mean of its lines' crossings, stacked so none overlap. A
        // device's lines leave it a line spread apart, in the order they
        // cross.
        if let left = instances.map(\.frame.x).min(), let top = instances.map(\.frame.y).min() {
            var items: [(device: Device, item: Item)] = [], rest: [Device] = []
            for device in world.devices {
                let ys = lines.filter { !$0.isEgress && $0.far == device.id }.map(\.y)
                if ys.isEmpty {
                    rest.append(device)
                } else {
                    items.append((device, Item(want: Self.mean(ys), lo: top + Metrics.device.height / 2, hi: .infinity)))
                }
            }
            items = items.stablySorted { p, q in
                p.item.want != q.item.want ? p.item.want < q.item.want : Self.compare(p.device.name, q.device.name) < 0
            }
            var stack = items.map(\.item)
            Self.place(&stack, gap: Metrics.device.height + Metrics.deviceGap)
            let x = left - Metrics.deviceOffset - Metrics.device.width
            var bottom = stack.last.map { $0.at + Metrics.device.height / 2 } ?? top - Metrics.deviceGap
            for (k, entry) in items.enumerated() {
                devices[entry.device.id] = CGRect(origin: CGPoint(x: x, y: stack[k].at - Metrics.device.height / 2), size: Metrics.device)
            }
            for device in rest.stablySorted(by: Self.byName) {
                devices[device.id] = CGRect(origin: CGPoint(x: x, y: bottom + Metrics.deviceGap), size: Metrics.device)
                bottom += Metrics.deviceGap + Metrics.device.height
            }
        }

        // The plans: each line from its app to its wall, the last bend
        // reaching the height it crosses at, and where it meets its host or
        // leaves its device.
        for (l, line) in lines.enumerated() {
            let outside: CGPoint
            if line.isEgress {
                guard let host = hosts[line.far] else { continue }
                outside = CGPoint(x: host.origin.x, y: host.origin.y + host.size.height / 2 + arrival[l])
            } else {
                guard let device = devices[line.far] else { continue }
                let mine = lines.indices.filter { !lines[$0].isEgress && lines[$0].far == line.far }.stablySorted { a, b in
                    lines[a].y != lines[b].y ? lines[a].y < lines[b].y : Self.compare(lines[a].id, lines[b].id) < 0
                }
                let n = mine.count, k = mine.firstIndex(of: l) ?? 0
                let step = n > 1 ? min(spread, Self.deviceExits / CGFloat(n - 1)) : 0
                outside = CGPoint(
                    x: device.origin.x + device.size.width,
                    y: device.origin.y + device.size.height / 2 + (CGFloat(k) - CGFloat(n - 1) / 2) * step
                )
            }
            var bends = line.bends
            if !bends.isEmpty { bends[bends.count - 1].to = line.y }
            // A line that leaves its app's top or bottom edge starts where
            // its first bend does.
            let start = bends.first.flatMap { $0.side == nil ? nil : CGPoint(x: $0.startX, y: $0.from) }
                ?? CGPoint(x: line.edge, y: line.exit)
            plans[line.id] = WorldGeometry.LinePlan(
                isEgress: line.isEgress,
                start: start,
                bends: bends,
                crossing: CGPoint(x: line.wallX, y: line.y),
                street: line.outer.lo...line.outer.hi,
                outside: outside
            )
        }
    }

    // MARK: - One line's way

    /// Plans `line`'s way from its app to its wall: its bends, the street it
    /// runs in at the wall (its lane), and the boxes it may be moved within
    /// when its band spaces its lines.
    private static func trace(_ line: inout Line, _ shared: Shared) {
        let clear = Metrics.lineClearance, spread = Metrics.lineSpread, panelHeight = Metrics.panel.height
        let place = shared.instances[line.place]
        let a = line.appRect, isEgress = line.isEgress, appID = line.app
        let dir: CGFloat = isEgress ? 1 : -1
        let wallX = dir > 0 ? place.frame.maxX : place.frame.x
        let edge = dir > 0 ? a.maxX : a.x
        let xLo = min(edge, wallX), xHi = max(edge, wallX)
        func across(_ r: Block) -> Bool { r.maxX > xLo && r.x < xHi }

        // What a line may not run or bend through: other panels, and group
        // headers, where a group's name stands. A bend may cross a header
        // (leaving or entering a group), but not where the name stands.
        var nextID = 0
        func identified(_ r: Block) -> Block {
            var r = r
            r.id = nextID
            nextID += 1
            return r
        }
        let panels = place.apps.filter { $0.id != appID }.map { identified($0.rect) }.filter(across)
        let headers = place.groups.map { identified($0.header) }.filter(across)
        let names = place.groups.map { identified($0.name) }.filter(across)
        let obstacles = panels + headers
        let solid = panels + names
        let lo = place.lo, hi = place.hi
        let others = isEgress ? shared.climbs : shared.climbs.filter { $0.device != line.far }
        // Which lines inside the walls share an end with this one, where
        // they meet rather than cross. Both ends of a line inside the walls
        // are apps, and this line's only app is its own.
        let ownEnd = [a]
        var sharesEnd = [Bool](repeating: false, count: shared.inner.count)
        for j in shared.innerAt[appID] ?? [] { sharesEnd[j] = true }

        // Along the line's way (rightward out, leftward in): a rect's near
        // and far edges, whether it reaches past x, whether p comes before q.
        func near(_ r: Block) -> CGFloat { dir > 0 ? r.x : r.maxX }
        func far(_ r: Block) -> CGFloat { dir > 0 ? r.maxX : r.x }
        func ahead(_ r: Block, _ x: CGFloat) -> Bool { dir > 0 ? r.maxX > x : r.x < x }
        func before(_ p: CGFloat, _ q: CGFloat) -> Bool { dir > 0 ? p < q : p > q }
        func inY(_ r: Block, _ y0: CGFloat, _ y1: CGFloat) -> Bool { r.y - clear < y1 && r.maxY + clear > y0 }
        // The first met; on a tie the higher, then the narrower.
        func first(of rects: [Block]) -> Block? {
            guard var best = rects.first else { return nil }
            for q in rects.dropFirst() where before(near(q), near(best))
                || (near(q) == near(best) && (q.y < best.y || (q.y == best.y && q.w < best.w))) {
                best = q
            }
            return best
        }

        // What stands across a column's width ahead of x, merged where less
        // than a street apart (no line passes there), and which of those
        // holds `o`.
        func column(_ o: Block, from x: CGFloat) -> (merged: [Span], at: Int?) {
            let spans = obstacles.filter { ahead($0, x) && $0.maxX > o.x && $0.x < o.maxX }
                .map { Span(lo: $0.y, hi: $0.maxY) }
                .sorted { $0.lo != $1.lo ? $0.lo < $1.lo : $0.hi < $1.hi }
            var merged: [Span] = []
            for span in spans {
                if let last = merged.last, span.lo < last.hi + Metrics.streetHeight {
                    merged[merged.count - 1].hi = max(last.hi, span.hi)
                } else {
                    merged.append(span)
                }
            }
            return (merged, merged.firstIndex { $0.lo <= o.y && $0.hi >= o.maxY })
        }

        // The street on each side of a column's cluster: the free gap next
        // to it, at least a street high within the band. The line runs a
        // lane into it from the cluster's side (or along its middle when
        // narrower), and steps off a group border it would run along,
        // keeping `borderClearance` from what bounds the street (the band's
        // own end bounds it at 0).
        func streets(_ o: Block, _ merged: [Span], _ k: Int) -> [Candidate] {
            let restLo = min(near(o), wallX), restHi = max(near(o), wallX)
            var borders: [CGFloat] = []
            for group in place.groups where group.frame.maxX > restLo && group.frame.x < restHi {
                borders.append(group.frame.y)
                borders.append(group.frame.maxY)
            }
            let border = Metrics.borderClearance
            func nearest(_ values: [CGFloat], to y: CGFloat) -> CGFloat? {
                guard var best = values.first else { return nil }
                for v in values.dropFirst() where abs(v - y) < abs(best - y) || (abs(v - y) == abs(best - y) && v < best) {
                    best = v
                }
                return best
            }
            func lane(_ y0: CGFloat, _ y1: CGFloat, _ m0: CGFloat, _ m1: CGFloat, up: Bool) -> CGFloat? {
                if y1 - y0 < Metrics.streetHeight { return nil }
                let off = min((y1 - y0) / 2, Metrics.lane)
                var y = up ? y1 - off : y0 + off
                if let b = nearest(borders.filter { abs($0 - y) < border }, to: y) {
                    let away = [b - border, b + border].filter { v in
                        v >= y0 + m0 - 1e-6 && v <= y1 - m1 + 1e-6
                            && !borders.contains { $0 != b && abs($0 - v) < border - 1e-6 }
                    }
                    guard let moved = nearest(away, to: y) else { return nil }
                    y = moved
                }
                return y
            }
            let cluster = merged[k]
            var found: [Candidate] = []
            let above = k > 0 ? merged[k - 1].hi : -CGFloat.infinity
            if let y = lane(max(above, lo), min(cluster.lo, hi), above >= lo ? border : 0, cluster.lo <= hi ? border : 0, up: true) {
                found.append(Candidate(y: y, bias: panelHeight / 2))
            }
            let below = k + 1 < merged.count ? merged[k + 1].lo : CGFloat.infinity
            if let y = lane(max(cluster.hi, lo), min(below, hi), cluster.hi >= lo ? border : 0, below <= hi ? border : 0, up: false) {
                found.append(Candidate(y: y, bias: 0))
            }
            return found
        }

        // What a street costs: how far it is, the up bias, the foot strip,
        // and a panel's height for each line its path would cross.
        func cost(_ first: Route.Segment, _ candidate: Candidate, _ h: CGFloat) -> CGFloat {
            let y = candidate.y
            // The path as far as the line runs level in that street.
            var stop = wallX
            for r in obstacles where inY(r, y, y) && !before(near(r), first.end.x) && before(near(r), stop) {
                stop = near(r)
            }
            let path = Self.sampled([first, Router.straight(first.end, CGPoint(x: stop, y: y))], Self.streetSamples)
            let box = Box(path)
            var n = 0
            // Most lines inside the walls lie wholly off the path, which
            // their boxes tell at once.
            var j = 0
            while j < shared.innerBoxes.count {
                let q = shared.innerBoxes[j]
                if !(box.x1 < q.x0 || q.x1 < box.x0 || box.y1 < q.y0 || q.y1 < box.y0),
                   Self.crosses(path, box, shared.inner[j].points, q, away: sharesEnd[j] ? ownEnd : []) {
                    n += 1
                }
                j += 1
            }
            if !isEgress { n += others.filter { y > $0.lo && y < $0.hi }.count }
            // The strip along the wall's foot, under the lowest groups, is a
            // last resort: a line there reads as running along the wall.
            let foot = y > place.frame.maxY - Metrics.territoryInset.bottom ? panelHeight : 0
            return abs(y - h) + candidate.bias + foot + panelHeight * CGFloat(n)
        }

        // The streets round o's column that the line can reach, each with
        // its cost, and what cut a bend short or shut a street.
        func attempt(_ o: Block, _ x: CGFloat, _ h: CGFloat, _ isFirst: Bool) -> (found: [Candidate], limits: [Block]) {
            let (merged, at) = column(o, from: x)
            var limits: [Block] = [], found: [Candidate] = []
            guard let k = at else { return (found, limits) }
            for var candidate in streets(o, merged, k) {
                let t0 = min(h, candidate.y), t1 = max(h, candidate.y)
                // The bend needs room free of panels and names: from where
                // those it runs beside end, to the first one in its way, and
                // no farther than o.
                var xa = x
                for r in solid where inY(r, t0, t1) && !before(x, near(r)) && ahead(r, x) {
                    xa = before(xa, far(r)) ? far(r) : xa
                }
                var xb = near(o)
                var cut: Block?
                for r in solid where inY(r, t0, t1) && !before(near(r), xa) && before(near(r), xb) {
                    xb = near(r)
                    cut = r
                }
                // Where the bend ends, the street must be open.
                let shut = obstacles.filter { inY($0, candidate.y, candidate.y) && !before(xb, near($0)) && ahead($0, xb) }
                if !shut.isEmpty {
                    if let cut { limits.append(cut) }
                    for r in shut where r != o { limits.append(r) }
                    continue
                }
                // A line that must leave its row does so as it leaves its
                // app, from the side it bends to; a later bend comes just
                // before the panel it avoids.
                let atOnce = isFirst && abs(xa - edge) < 1
                let from = atOnce ? min(max(candidate.y, a.y + spread), a.maxY - spread) : h
                let room = (xb - xa) * dir
                if room < Metrics.leastBend - 1e-6 {
                    if let cut { limits.append(cut) }
                    continue
                }
                // A bend narrower than a third of its climb costs three
                // times what it lacks, so a steep one is taken only when it
                // saves more.
                let steep = 3 * max(0, min(abs(candidate.y - from) / Metrics.bendSlope, Metrics.widestBend) - room)
                if atOnce {
                    candidate.xa = xa
                    candidate.xb = dir > 0 ? min(xb, xa + Metrics.widestBend) : max(xb, xa - Metrics.widestBend)
                } else {
                    candidate.xa = dir > 0 ? max(xa, xb - Metrics.widestBend) : min(xa, xb + Metrics.widestBend)
                    candidate.xb = xb
                }
                let shape = Router.bend(CGPoint(x: candidate.xa, y: from), CGPoint(x: candidate.xb, y: candidate.y))
                candidate.cost = cost(shape, candidate, h) + steep
                found.append(candidate)
            }
            return (found, limits)
        }

        // Leaving from the top or bottom edge: a quarter turn from the edge,
        // `Metrics.sideExit` in from the app's corner, to the street beside
        // the column of what stands flush against it.
        func sideExits(_ blockers: [Block], _ h: CGFloat) -> [Candidate] {
            guard let o = first(of: blockers) else { return [] }
            let (merged, at) = column(o, from: edge)
            guard let k = at else { return [] }
            var found: [Candidate] = []
            for street in streets(o, merged, k) {
                let top = street.y < a.y
                if !top && street.y <= a.maxY { continue }
                let ys = top ? a.y : a.maxY, xq = edge - dir * Metrics.sideExit
                let t0 = min(ys, street.y), t1 = max(ys, street.y)
                // The turn must be clear of the panels and names that stand
                // between the app's edge and its wall, and the street open
                // from the app's corner on. Only those are tested: a panel
                // directly above or below the app, reaching no nearer the
                // wall than the app's edge, is not, so the turn can cross
                // one.
                let x0 = dir > 0 ? xq - clear : edge, x1 = dir > 0 ? edge : xq + clear
                if solid.contains(where: { $0.maxX > x0 && $0.x < x1 && $0.y - clear < t1 && $0.maxY + clear > t0 }) { continue }
                if obstacles.contains(where: { inY($0, street.y, street.y) && !before(edge, near($0)) && ahead($0, edge) }) { continue }
                var candidate = street
                candidate.xa = xq
                candidate.xb = edge
                candidate.from = ys
                candidate.side = top ? .top : .bottom
                candidate.cost = cost(Router.corner(CGPoint(x: xq, y: ys), CGPoint(x: edge, y: street.y)), candidate, h)
                found.append(candidate)
            }
            return found
        }

        // The line's way to its wall from x at height h: at each panel in
        // its way, every street it can reach, weighed by its own cost and by
        // the cheapest way on from it (`Metrics.lookAhead` bends ahead; past
        // that, the cheaper street at once).
        func plan(_ x: CGFloat, _ h: CGFloat, _ isFirst: Bool, _ depth: Int) -> Way {
            // What stands ahead at this height (not what the line already
            // stands inside of, which no bend ahead can avoid).
            let blockers = obstacles.filter { !before(near($0), x) && inY($0, h, h) }
            if blockers.isEmpty || depth >= Self.mostBends { return Way(cost: 0, bends: [], lane: h) }
            // When neither street round the first can be reached because a
            // nearer panel cuts the bend short, the line goes round that
            // panel first.
            var next = first(of: blockers)
            var found: [Candidate] = []
            var tried: [Block] = [], limits: [Block] = []
            var tries = 0
            while tries < 4, let o = next {
                tried.append(o)
                let result = attempt(o, x, h, isFirst)
                found = result.found
                if !found.isEmpty { break }
                for q in result.limits where !limits.contains(q) { limits.append(q) }
                next = first(of: limits.filter { !tried.contains($0) })
                tries += 1
            }
            // A line that can reach no street round what is in its way from
            // its app leaves from its app's top or bottom edge. That is
            // most often where the app stands flush against it, with no
            // room to bend between them.
            if found.isEmpty && isFirst { found = sideExits(blockers, h) }
            // With none, it passes over the panel.
            guard let firstFound = found.first else {
                return Way(cost: Metrics.overPanelCost * panelHeight, bends: [], lane: h)
            }
            let weighed = depth < Metrics.lookAhead
                ? found : [found.dropFirst().reduce(firstFound) { $1.cost < $0.cost ? $1 : $0 }]
            var best: (total: CGFloat, candidate: Candidate, rest: Way)?
            for candidate in weighed {
                let rest = plan(candidate.xb, candidate.y, false, depth + 1)
                let total = candidate.cost + rest.cost
                if best.map({ total < $0.total - 1e-9 }) ?? true { best = (total, candidate, rest) }
            }
            guard let best else { return Way(cost: 0, bends: [], lane: h) }
            let c = best.candidate
            let bend = Bend(startX: c.xa, endX: c.xb, from: c.side != nil ? c.from : h, to: c.y, side: c.side)
            return Way(cost: best.total, bends: [bend] + best.rest.bends, lane: best.rest.lane)
        }

        let way = plan(edge, line.want, true, 0)
        var bends = way.bends
        let h = way.lane

        // Two bends the same way in a row become one, at the first, where
        // nothing stands in the way of the line at the second's height.
        for i in stride(from: bends.count - 2, through: 0, by: -1) {
            let b1 = bends[i], b2 = bends[i + 1]
            if Self.sign(b1.to - b1.from) != Self.sign(b2.to - b2.from) { continue }
            let t0 = min(b1.from, b2.to), t1 = max(b1.from, b2.to)
            let inBend = { (r: Block) in
                r.maxX > min(b1.startX, b1.endX) && r.x < max(b1.startX, b1.endX) && inY(r, t0, t1)
            }
            let onRun = { (r: Block) in
                r.maxX > min(b1.endX, b2.endX) && r.x < max(b1.endX, b2.endX) && inY(r, b2.to, b2.to)
            }
            if solid.contains(where: inBend) || obstacles.contains(where: onRun) { continue }
            let need = max(Metrics.leastBend, min(abs(b2.to - b1.from) / Metrics.bendSlope, Metrics.widestBend))
            if abs(b1.endX - b1.startX) < need - 1e-6 { continue }
            bends.replaceSubrange(i...(i + 1), with: [Bend(startX: b1.startX, endX: b1.endX, from: b1.from, to: b2.to, side: nil)])
        }

        // Where the last run starts, where it bends into it, from what
        // height, and the street around it: what it may be moved within
        // without meeting a panel or a name (outer), or a group border
        // (inner).
        let last = bends.last
        line.direction = dir
        line.wallX = wallX
        line.edge = edge
        line.bends = bends
        line.lane = h
        line.xs = last?.startX ?? edge
        line.xe = last?.endX ?? edge
        line.previous = last?.from ?? h
        let x0 = min(line.xs, wallX), x1 = max(line.xs, wallX)
        var top = lo, bottom = hi
        for r in obstacles where r.maxX > x0 && r.x < x1 {
            if r.maxY <= h {
                top = max(top, r.maxY + clear)
            } else if r.y >= h {
                bottom = min(bottom, r.y - clear)
            } else {
                top = max(top, h)
                bottom = min(bottom, h)
            }
        }
        if last == nil {
            top = max(top, a.y + spread)
            bottom = min(bottom, a.maxY - spread)
        }
        top = min(top, h)
        bottom = max(bottom, h)
        // Borders matter where the line runs level along them: its last run.
        let e0 = min(line.xe, wallX), e1 = max(line.xe, wallX)
        var borderAbove = -CGFloat.infinity, borderBelow = CGFloat.infinity
        for group in place.groups where group.frame.maxX > e0 && group.frame.x < e1 {
            for e in [group.frame.y, group.frame.maxY] {
                if e <= h { borderAbove = max(borderAbove, e) }
                if e >= h { borderBelow = min(borderBelow, e) }
            }
        }
        line.outer = Span(lo: top, hi: bottom)
        line.inner = Span(
            lo: min(h, max(top, borderAbove + Metrics.borderClearance)),
            hi: max(h, min(bottom, borderBelow - Metrics.borderClearance))
        )
    }

    // MARK: - Spacing

    /// Least-squares heights, in the given order, at least `gap` apart, each
    /// inside its own box `lo...hi`: pool adjacent violators on want - i·gap,
    /// then clip to the boxes tightened so they rise with i. False, and
    /// nothing placed, when the boxes cannot hold the order at that gap.
    @discardableResult
    private static func place(_ items: inout [Item], gap: CGFloat) -> Bool {
        let n = items.count
        var least = [CGFloat](repeating: 0, count: n), most = [CGFloat](repeating: 0, count: n)
        var r = -CGFloat.infinity
        for i in 0..<n {
            r = max(r, items[i].lo - CGFloat(i) * gap)
            least[i] = r
        }
        r = .infinity
        for i in stride(from: n - 1, through: 0, by: -1) {
            r = min(r, items[i].hi - CGFloat(i) * gap)
            most[i] = r
        }
        for i in 0..<n where least[i] > most[i] + 1e-6 { return false }
        var blocks: [(sum: CGFloat, count: Int)] = []
        for i in 0..<n {
            blocks.append((items[i].want - CGFloat(i) * gap, 1))
            while blocks.count > 1 {
                let b = blocks[blocks.count - 1], a = blocks[blocks.count - 2]
                if a.sum / CGFloat(a.count) <= b.sum / CGFloat(b.count) { break }
                blocks[blocks.count - 2] = (a.sum + b.sum, a.count + b.count)
                blocks.removeLast()
            }
        }
        var i = 0
        for block in blocks {
            for _ in 0..<block.count {
                items[i].at = min(max(block.sum / CGFloat(block.count), least[i]), most[i]) + CGFloat(i) * gap
                i += 1
            }
        }
        return true
    }

    /// Spaces a band's lines, in order, `gap` apart: inside their inner
    /// boxes, else their outer boxes, else their outer boxes closer together
    /// (more lines than a street holds run closer in it, as a bundle, rather
    /// than out over the panels), else anywhere in the band, only when the
    /// order itself cannot be kept in the boxes.
    private static func space(_ items: inout [Item], gap: CGFloat, lo: CGFloat, hi: CGFloat) {
        guard !items.isEmpty else { return }
        for k in items.indices { items[k].lo = items[k].inner.lo; items[k].hi = items[k].inner.hi }
        if place(&items, gap: gap) { return }
        for k in items.indices { items[k].lo = items[k].outer.lo; items[k].hi = items[k].outer.hi }
        if place(&items, gap: gap) { return }
        // The widest gap at which the boxes hold the order.
        var widest = CGFloat.infinity
        for i in items.indices {
            for j in items.indices where j > i {
                widest = min(widest, (items[j].hi - items[i].lo) / CGFloat(j - i))
            }
        }
        if widest > 1, place(&items, gap: min(widest, gap)) { return }
        for k in items.indices { items[k].lo = lo; items[k].hi = hi }
        place(&items, gap: items.count > 1 ? min(gap, max(0, (hi - lo) / CGFloat(items.count - 1))) : gap)
    }

    // MARK: - Crossing tests

    /// The segments' points at `n` steps each, the first point once.
    private static func sampled(_ segments: [Route.Segment], _ n: Int) -> [CGPoint] {
        var points: [CGPoint] = []
        for (k, segment) in segments.enumerated() {
            for i in (k == 0 ? 0 : 1)...n { points.append(segment.point(at: CGFloat(i) / CGFloat(n))) }
        }
        return points
    }

    /// Where segment ab meets segment cd, if it does.
    private static func hit(_ a: CGPoint, _ b: CGPoint, _ c: CGPoint, _ d: CGPoint) -> CGPoint? {
        let r = (b.x - a.x) * (d.y - c.y) - (b.y - a.y) * (d.x - c.x)
        if abs(r) < 1e-9 { return nil }
        let t = ((c.x - a.x) * (d.y - c.y) - (c.y - a.y) * (d.x - c.x)) / r
        let u = ((c.x - a.x) * (b.y - a.y) - (c.y - a.y) * (b.x - a.x)) / r
        if t < 0 || t > 1 || u < 0 || u > 1 { return nil }
        return CGPoint(x: a.x + t * (b.x - a.x), y: a.y + t * (b.y - a.y))
    }

    /// Whether polyline p crosses polyline q anywhere but near an end they
    /// share (`away`). Only pieces whose boxes come within `slack` of each
    /// other are tested: two that stand farther apart cannot meet, so this
    /// gives what testing every pair would, much sooner, as a street is
    /// weighed against every line inside the walls. The answer is whether
    /// any pair meets away from the ends, so the order pairs are tested in
    /// does not change it.
    private static func crosses(_ p: [CGPoint], _ pBox: Box, _ q: [CGPoint], _ qBox: Box, away: [Block]) -> Bool {
        if pBox.x1 < qBox.x0 || qBox.x1 < pBox.x0 || pBox.y1 < qBox.y0 || qBox.y1 < pBox.y0 { return false }
        // Plain loops and comparisons: this runs for every street weighed,
        // and a debug build calls generic `min`, `max` and range iteration.
        let slack: CGFloat = 1e-3
        // A line inside the walls is long, and a street's path short: first
        // the pieces of q that come near p at all.
        let px0 = pBox.x0 - slack, px1 = pBox.x1 + slack, py0 = pBox.y0 - slack, py1 = pBox.y1 + slack
        var nearP: [Int] = []
        var j = 1
        while j < q.count {
            let c = q[j - 1], d = q[j]
            if !((c.x < px0 && d.x < px0) || (c.x > px1 && d.x > px1) || (c.y < py0 && d.y < py0) || (c.y > py1 && d.y > py1)) {
                nearP.append(j)
            }
            j += 1
        }
        if nearP.isEmpty { return false }
        var i = 1
        while i < p.count {
            let a = p[i - 1], b = p[i]
            i += 1
            let x0 = (a.x < b.x ? a.x : b.x) - slack, x1 = (a.x < b.x ? b.x : a.x) + slack
            let y0 = (a.y < b.y ? a.y : b.y) - slack, y1 = (a.y < b.y ? b.y : a.y) + slack
            if x1 < qBox.x0 || qBox.x1 < x0 || y1 < qBox.y0 || qBox.y1 < y0 { continue }
            var k = 0
            while k < nearP.count {
                let c = q[nearP[k] - 1], d = q[nearP[k]]
                k += 1
                if (c.x < x0 && d.x < x0) || (c.x > x1 && d.x > x1) || (c.y < y0 && d.y < y0) || (c.y > y1 && d.y > y1) { continue }
                guard let x = hit(a, b, c, d) else { continue }
                let nearEnd = away.contains { r in
                    x.x > r.x - sharedEnd && x.x < r.maxX + sharedEnd && x.y > r.y - sharedEnd && x.y < r.maxY + sharedEnd
                }
                if !nearEnd { return true }
            }
        }
        return false
    }

    // MARK: - Small things

    /// Where a group's name stands in its header, as drawn at
    /// `Metrics.labelScale`: names are drawn at a fixed size on screen, so
    /// this is an estimate of the header font's width, not a measurement.
    private static func nameBlock(_ group: AppGroup, header: Block) -> Block {
        let text = group.isSystem ? "FarCast" : "\(group.namespace)  \(group.source)"
        let width = (20 + CGFloat(text.utf16.count) * 12 * 0.56) / Metrics.labelScale
        return Block(x: header.x, y: header.y, w: min(width, header.w), h: header.h)
    }

    /// -1, 0 or 1 as `a` sorts before, with or after `b`, by UTF-16 code
    /// unit, the order ids and names are compared in.
    static func compare(_ a: String, _ b: String) -> Int {
        var i = a.utf16.makeIterator(), j = b.utf16.makeIterator()
        while true {
            switch (i.next(), j.next()) {
            case (nil, nil): return 0
            case (nil, _): return -1
            case (_, nil): return 1
            case let (x?, y?): if x != y { return x < y ? -1 : 1 }
            }
        }
    }

    private static func byName<T: Named>(_ p: T, _ q: T) -> Bool {
        let byName = compare(p.name, q.name)
        return byName != 0 ? byName < 0 : compare(p.id, q.id) < 0
    }

    private static func mean(_ values: [CGFloat]) -> CGFloat {
        values.reduce(0, +) / CGFloat(values.count)
    }

    private static func sign(_ v: CGFloat) -> Int { v > 0 ? 1 : v < 0 ? -1 : 0 }
}

// MARK: - The planner's values

/// A rectangle as the planner reads it. Two are told apart by which one they
/// are, not where they are, since two panels may share a frame.
private struct Block: Equatable {
    var id = -1
    var x: CGFloat, y: CGFloat, w: CGFloat, h: CGFloat

    init(x: CGFloat, y: CGFloat, w: CGFloat, h: CGFloat) {
        (self.x, self.y, self.w, self.h) = (x, y, w, h)
    }

    init(_ rect: CGRect) {
        self.init(x: rect.origin.x, y: rect.origin.y, w: rect.size.width, h: rect.size.height)
    }

    var maxX: CGFloat { x + w }
    var maxY: CGFloat { y + h }
    var midY: CGFloat { y + h / 2 }

    static func == (a: Block, b: Block) -> Bool { a.id == b.id }
}

/// A height range.
private struct Span {
    var lo: CGFloat
    var hi: CGFloat
}

/// The points' bounding box.
private struct Box {
    var x0 = CGFloat.infinity, y0 = CGFloat.infinity, x1 = -CGFloat.infinity, y1 = -CGFloat.infinity

    init(_ points: [CGPoint]) {
        for p in points {
            x0 = min(x0, p.x)
            y0 = min(y0, p.y)
            x1 = max(x1, p.x)
            y1 = max(y1, p.y)
        }
    }
}

/// An instance as the planner reads it: its wall, the heights its band's
/// lines cross at (`lo...hi`), and its groups and apps in the world's order.
private struct Place {
    let id: String
    let frame: Block
    let lo: CGFloat
    let hi: CGFloat
    let groups: [GroupPlace]
    let apps: [(id: String, rect: Block)]
}

private struct GroupPlace {
    let frame: Block
    let header: Block
    /// Where its name stands in its header.
    let name: Block
}

/// A line inside a wall, sampled.
private struct Inner {
    let from: Endpoint
    let to: Endpoint
    let points: [CGPoint]
    let box: Box
}

/// Where a device's line would climb in the corridor if every line ran
/// level: from its own height to its device's, level with their mean.
private struct Climb {
    let device: String
    let lo: CGFloat
    let hi: CGFloat
}

/// What every line's trace reads.
private struct Shared {
    let instances: [Place]
    let inner: [Inner]
    let climbs: [Climb]
    /// The inner lines' boxes, in the same order.
    let innerBoxes: [Box]
    /// Which inner lines end at each app, by their indices.
    let innerAt: [String: [Int]]

    init(instances: [Place], inner: [Inner], climbs: [Climb]) {
        self.instances = instances
        self.inner = inner
        self.climbs = climbs
        innerBoxes = inner.map(\.box)
        var innerAt: [String: [Int]] = [:]
        for (j, line) in inner.enumerated() {
            for id in [line.from.appID, line.to.appID].compactMap({ $0 }) where innerAt[id]?.last != j {
                innerAt[id, default: []].append(j)
            }
        }
        self.innerAt = innerAt
    }
}

/// A street a line can bend into, and the bend that takes it there.
private struct Candidate {
    /// The street's lane: the height the line runs at in it.
    var y: CGFloat
    /// The street above costs more than the one below.
    var bias: CGFloat
    var xa: CGFloat = 0
    var xb: CGFloat = 0
    /// For a side exit, the app's edge it leaves from.
    var from: CGFloat = 0
    var side: WorldGeometry.LinePlan.Bend.Side?
    var cost: CGFloat = 0
}

/// A line's way from some point on to its wall: its bends, the street it
/// ends in, and what that costs.
private struct Way {
    let cost: CGFloat
    let bends: [WorldGeometry.LinePlan.Bend]
    let lane: CGFloat
}

/// One height to place among others: where it wants to be, its box, and
/// where it was placed.
private struct Item {
    var want: CGFloat
    var lo: CGFloat = 0
    var hi: CGFloat = 0
    var inner = Span(lo: 0, hi: 0)
    var outer = Span(lo: 0, hi: 0)
    var at: CGFloat = 0
}

/// One line that crosses a wall, as it is planned.
private struct Line {
    let connection: Connection
    let isEgress: Bool
    /// Its instance, as an index into the planner's places.
    let place: Int
    let app: String
    let appRect: Block
    /// Its host's or device's id and name.
    let far: String
    let farName: String

    var id: String { connection.id }
    /// The height it wants at its app.
    var want: CGFloat = 0
    /// 1 for egress, traced rightward; -1 for a device's line, traced
    /// leftward from its app.
    var direction: CGFloat = 0
    var wallX: CGFloat = 0
    var edge: CGFloat = 0
    var bends: [WorldGeometry.LinePlan.Bend] = []
    /// The street it runs in at its wall, before its band spaces it.
    var lane: CGFloat = 0
    /// Where its last bend starts and ends, and the height it leaves.
    var xs: CGFloat = 0
    var xe: CGFloat = 0
    var previous: CGFloat = 0
    var outer = Span(lo: 0, hi: 0)
    var inner = Span(lo: 0, hi: 0)
    /// Where it crosses its wall.
    var y: CGFloat = 0
    /// Where it meets its app's edge.
    var exit: CGFloat = 0

    init(connection: Connection, isEgress: Bool, place: Int, app: String, appRect: Block, far: String, farName: String) {
        self.connection = connection
        self.isEgress = isEgress
        self.place = place
        self.app = app
        self.appRect = appRect
        self.far = far
        self.farName = farName
    }

    /// How far its last bend ends, and starts, from its wall.
    var distance: CGFloat { abs(wallX - xe) }
    var startDistance: CGFloat { abs(wallX - xs) }
}

private protocol Named {
    var id: String { get }
    var name: String { get }
}

extension Host: Named {}
extension Device: Named {}

extension Array {
    /// Sorted by `less`, keeping the order of the elements neither sorts
    /// before: a stable sort.
    func stablySorted(by less: (Element, Element) -> Bool) -> [Element] {
        enumerated()
            .sorted { a, b in less(a.element, b.element) || (!less(b.element, a.element) && a.offset < b.offset) }
            .map(\.element)
    }
}
