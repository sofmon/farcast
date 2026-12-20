import CoreGraphics

/// Plans every line that crosses an instance's wall, and places the hosts
/// and devices from the plan. `WorldGeometry` keeps what it gives; `Router`
/// draws it.
///
/// The rule, in two sentences. Every egress line runs level at its own
/// app's height, and where a panel or a group's name stands in its way it
/// bends, in the gap before it, into the street above or below whose way on
/// to the wall is cheapest, then runs level again. Lines that share a gate's
/// band keep the order they arrive in, spaced `MapMetrics.lineSpread` apart
/// inside their own street, and each host and device stands level with
/// where its lines cross.
///
/// A street's cost is how far it is from the line's height, with three
/// weights: the street above costs half a panel more (so a row of panels
/// sends its lines below, and a small drag does not flip them), the strip
/// along the wall's foot a panel more, and each line inside the walls its
/// path would cross a panel more. A bend narrower than a third of its climb
/// costs three times what it lacks. A line weighs each street with the
/// cheapest way on from it, `MapMetrics.lookAhead` bends ahead. Lines inside a
/// wall are not planned: `Router.between` draws them, and the plan steers
/// round them.
///
/// A device's line, the tunnel or a keeper's, is not traced: it crosses its
/// IN band in a slot, ordered by where its device stands, and ends
/// `MapMetrics.gateArrival` past the wall.
///
/// It reads the world's arrays in order, never a dictionary's, and takes the
/// connections in order of id, and every tie breaks by name, then id, so
/// the plan is the same whatever order a snapshot lists its connections in.
struct LinePlanner {
    private(set) var plans: [String: WorldGeometry.LinePlan] = [:]
    private(set) var hosts: [String: CGRect] = [:]
    private(set) var devices: [String: CGRect] = [:]

    private typealias Bend = WorldGeometry.LinePlan.Bend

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
        territories: [String: WorldGeometry.Territory],
        metrics: MapMetrics
    ) {
        let spread = metrics.lineSpread, panelHeight = metrics.panel.height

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
                    name: Self.nameBlock(group, header: Block(frame.header), labelScale: metrics.labelScale)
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
                gateTop: gate.y0,
                gateFoot: gate.y1,
                groups: groupsHere,
                apps: appsHere
            ))
        }

        // The connections in order of id.
        let connections = world.connections.stablySorted { Self.compare($0.id, $1.id) < 0 }

        // The lines that cross a wall: egress, from an app to its host, in
        // its app's own instance; and a device's line into an instance,
        // which needs its device and the instance's wall, not its app's
        // panel.
        var lines: [Line] = []
        var deviceLines: [DeviceLine] = []
        for connection in connections {
            switch connection.kind {
            case .egress:
                guard let instance = index.instanceID(of: connection), let place = placeOf[instance],
                      let app = connection.from.appID, case .host(let id) = connection.to,
                      let host = index.hosts[id], territories[host.instanceID] != nil,
                      let rect = apps[app] else { continue }
                lines.append(Line(
                    connection: connection, place: place, app: app, appRect: Block(rect), far: id, farName: host.name
                ))
            case .tunnel, .keeper:
                guard let instance = index.instanceID(of: connection), let place = placeOf[instance],
                      case .device(let id) = connection.from, let device = index.devices[id] else { continue }
                deviceLines.append(DeviceLine(
                    connection: connection, place: place, device: id, deviceName: device.name,
                    isOperatorTunnel: device.role == .operator && connection.kind == .tunnel
                ))
            case .storage, .appToApp, .watch:
                continue
            }
        }

        // The height each line wants at its app: its middle, an app's
        // several lines spread at the pitch of the hosts at their far ends,
        // so those can stand level with them.
        var perApp: [[Int]] = []
        var perAppKey: [String: Int] = [:]
        for (i, line) in lines.enumerated() {
            if let k = perAppKey[line.app] { perApp[k].append(i) } else { perAppKey[line.app] = perApp.count; perApp.append([i]) }
        }
        let room = panelHeight - 2 * spread
        for k in perApp.indices {
            perApp[k] = perApp[k].stablySorted { a, b in
                let byName = Self.compare(lines[a].farName, lines[b].farName)
                return byName != 0 ? byName < 0 : Self.compare(lines[a].id, lines[b].id) < 0
            }
            let list = perApp[k], n = list.count
            let pitch = metrics.host.height + metrics.hostGap
            let step = n > 1 ? min(pitch, room / CGFloat(n - 1)) : 0
            for (i, l) in list.enumerated() {
                let place = instances[lines[l].place]
                let yApp = lines[l].appRect.midY + (CGFloat(i) - CGFloat(n - 1) / 2) * step
                lines[l].want = min(max(yApp, place.lo), place.hi)
            }
        }

        // What a street choice is weighed against: the lines inside the
        // walls, which this does not move.
        var inner: [Inner] = []
        for connection in connections where !connection.crossesWall {
            guard let a = connection.from.appID.flatMap({ apps[$0] }),
                  let b = connection.to.appID.flatMap({ apps[$0] }) else { continue }
            let points = Self.sampled([Router.between(a, b, reach: metrics.runReach)], Self.innerSamples)
            inner.append(Inner(from: connection.from, to: connection.to, points: points, box: Box(points)))
        }

        // Each line's way from its app to its wall; then each instance's
        // lines again, farthest from the wall first, each weighing its
        // streets also by the lines of its band traced before it, so a line
        // does not climb across a street those already run in.
        let shared = Shared(instances: instances, inner: inner, metrics: metrics)
        for i in lines.indices { Self.trace(&lines[i], shared, earlier: []) }
        for p in instances.indices {
            let mine = lines.indices.filter { lines[$0].place == p }.stablySorted { a, b in
                let one = lines[a], other = lines[b]
                if one.distance != other.distance { return one.distance > other.distance }
                return Self.compare(one.id, other.id) < 0
            }
            var earlier: [Traced] = []
            for l in mine {
                Self.trace(&lines[l], shared, earlier: earlier)
                let points = Self.sampled(Self.way(lines[l], metrics: metrics), Self.innerSamples)
                earlier.append(Traced(app: lines[l].app, street: lines[l].outer, points: points, box: Box(points)))
            }
        }

        // Each band orders its lines as they arrive, then spaces them a line
        // spread apart inside their own streets where those hold them, and
        // closer, as a bundle, where they do not. Lines are taken in the
        // order they join their last street, farthest from the wall first;
        // one that joins a street another line already runs in stays on the
        // side it comes from, so neither crosses the other.
        for (p, place) in instances.enumerated() {
            let mine = lines.indices.filter { lines[$0].place == p }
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
                Item(want: lines[l].lane, inner: lines[l].inner, outer: lines[l].outer, gap: lines[l].gap)
            }
            Self.space(
                &items, gap: spread, lo: place.lo, hi: place.hi,
                reach: metrics.streetHeight, slack: metrics.lineClearance - metrics.gapClearance
            )
            for (k, l) in order.enumerated() {
                lines[l].y = items[k].at
                // A line that joined a bundle in a gap runs in the gap.
                if let gap = items[k].gap, lines[l].gap == nil {
                    lines[l].gap = gap
                    lines[l].outer = gap
                    lines[l].inner = gap
                }
            }
        }

        // Where each line meets its app: a line that runs level from it
        // leaves level with where it crosses; one that bends at once leaves
        // from the side it bends to; an app's lines leave in the order they
        // cross. A line that leaves from the top or bottom edge stands
        // `MapMetrics.sideExit` in from the corner, a line spread apart, the one
        // that climbs farthest outermost.
        for list in perApp {
            let a = lines[list[0]].appRect, edge = a.maxX
            for side in [Bend.Side.top, .bottom] {
                let leaving = list.filter { lines[$0].bends.first?.side == side }.stablySorted { p, q in
                    let dy = side == .top ? lines[q].y - lines[p].y : lines[p].y - lines[q].y
                    return dy != 0 ? dy < 0 : Self.compare(lines[p].id, lines[q].id) < 0
                }
                for (i, l) in leaving.enumerated() {
                    lines[l].bends[0].startX = edge - min(metrics.sideExit + CGFloat(i) * spread, a.w - spread)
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
            // A line that runs level from its app to its wall leaves at the
            // very height it crosses at, not one the spacing's sums leave a
            // rounding off it.
            for (k, pair) in sorted.enumerated() {
                let line = lines[pair.0]
                lines[pair.0].exit = line.bends.isEmpty && abs(exits[k].at - line.y) < 1e-6 ? line.y : exits[k].at
            }
        }

        // Hosts stand level with the mean of their lines' crossings,
        // stacked so none overlap and none stands above its territory's top.
        // A host with no line goes below the rest. Lines to one host arrive
        // spread along it.
        var arrival = [CGFloat](repeating: 0, count: lines.count)
        // Each host's lines, in the lines' order.
        var egressTo: [String: [Int]] = [:]
        for l in lines.indices { egressTo[lines[l].far, default: []].append(l) }
        for place in instances {
            var items: [(host: Host, item: Item)] = [], rest: [Host] = []
            for host in world.hosts where host.instanceID == place.id {
                let mine = (egressTo[host.id] ?? []).stablySorted { a, b in
                    lines[a].y != lines[b].y ? lines[a].y < lines[b].y : Self.compare(lines[a].id, lines[b].id) < 0
                }
                let n = mine.count
                let step = n > 1 ? min(spread, metrics.hostArrivals / CGFloat(n - 1)) : 0
                for (k, l) in mine.enumerated() { arrival[l] = (CGFloat(k) - CGFloat(n - 1) / 2) * step }
                if mine.isEmpty {
                    rest.append(host)
                } else {
                    let want = Self.mean(mine.map { lines[$0].y })
                    items.append((host, Item(want: want, lo: place.frame.y + metrics.host.height / 2, hi: .infinity)))
                }
            }
            items = items.stablySorted { p, q in
                p.item.want != q.item.want ? p.item.want < q.item.want : Self.compare(p.host.name, q.host.name) < 0
            }
            var stack = items.map(\.item)
            Self.place(&stack, gap: metrics.host.height + metrics.hostGap)
            let x = place.frame.maxX + metrics.hostOffset
            var bottom = stack.last.map { $0.at + metrics.host.height / 2 } ?? place.frame.y - metrics.hostGap
            for (k, entry) in items.enumerated() {
                hosts[entry.host.id] = CGRect(origin: CGPoint(x: x, y: stack[k].at - metrics.host.height / 2), size: metrics.host)
            }
            for host in rest.stablySorted(by: Self.byName) {
                hosts[host.id] = CGRect(origin: CGPoint(x: x, y: bottom + metrics.hostGap), size: metrics.host)
                bottom += metrics.hostGap + metrics.host.height
            }
        }

        // Devices stand in the column left of every wall. Each instance's
        // device lines cross its IN band in slots, in the order their
        // devices stand when every line crosses at the first; then each
        // device stands level with the mean of its lines' crossings.
        if let left = instances.map(\.frame.x).min(), let top = instances.map(\.frame.y).min() {
            Self.slot(&deviceLines, instances: instances, devices: world.devices, left: left, top: top, metrics: metrics)
            devices = Self.standDevices(Self.crossings(deviceLines), devices: world.devices, left: left, top: top, metrics: metrics)
        }

        // The plans: each egress line from its app to its wall, the last
        // bend reaching the height it crosses at, and where it meets its
        // host.
        for (l, line) in lines.enumerated() {
            guard let host = hosts[line.far] else { continue }
            let outside = CGPoint(x: host.origin.x, y: host.origin.y + host.size.height / 2 + arrival[l])
            var bends = line.bends
            if !bends.isEmpty { bends[bends.count - 1].to = line.y }
            // A line that leaves its app's top or bottom edge starts where
            // its first bend does.
            let start = bends.first.flatMap { $0.side == nil ? nil : CGPoint(x: $0.startX, y: $0.from) }
                ?? CGPoint(x: line.edge, y: line.exit)
            plans[line.id] = WorldGeometry.LinePlan(
                isEgress: true,
                start: start,
                bends: bends,
                crossing: CGPoint(x: line.wallX, y: line.y),
                street: line.outer.lo...line.outer.hi,
                outside: outside
            )
        }

        // Each device's line from `MapMetrics.gateArrival` past its wall, level
        // to its crossing, and where it leaves its device: a device's lines
        // leave it a line spread apart, in the order they cross.
        for line in deviceLines {
            guard let device = devices[line.device] else { continue }
            let mine = deviceLines.filter { $0.device == line.device }.stablySorted { a, b in
                a.y != b.y ? a.y < b.y : Self.compare(a.id, b.id) < 0
            }
            let n = mine.count, k = mine.firstIndex { $0.id == line.id } ?? 0
            let step = n > 1 ? min(spread, metrics.deviceExits / CGFloat(n - 1)) : 0
            let wall = instances[line.place].frame.x
            plans[line.id] = WorldGeometry.LinePlan(
                isEgress: false,
                start: CGPoint(x: wall + metrics.gateArrival, y: line.y),
                bends: [],
                crossing: CGPoint(x: wall, y: line.y),
                street: line.y...line.y,
                outside: CGPoint(
                    x: device.origin.x + device.size.width,
                    y: device.origin.y + device.size.height / 2 + (CGFloat(k) - CGFloat(n - 1) / 2) * step
                )
            )
        }
    }

    // MARK: - Lines into an instance

    /// Where each instance's device lines cross its IN band (§5.3). They
    /// take its slots in the order their devices stand when every line
    /// crosses at the first slot; ties go to the operator's tunnel, then by
    /// device name, then id.
    private static func slot(
        _ lines: inout [DeviceLine], instances: [Place], devices: [Device], left: CGFloat, top: CGFloat, metrics: MapMetrics
    ) {
        for l in lines.indices { lines[l].y = instances[lines[l].place].gateTop + metrics.slotFirst }
        let provisional = standDevices(crossings(lines), devices: devices, left: left, top: top, metrics: metrics)
        for (p, place) in instances.enumerated() {
            let mine = lines.indices.filter { lines[$0].place == p }.stablySorted { a, b in
                let one = lines[a], other = lines[b]
                let ya = provisional[one.device]?.midY ?? 0, yb = provisional[other.device]?.midY ?? 0
                if ya != yb { return ya < yb }
                if one.isOperatorTunnel != other.isOperatorTunnel { return one.isOperatorTunnel }
                let byName = compare(one.deviceName, other.deviceName)
                return byName != 0 ? byName < 0 : compare(one.id, other.id) < 0
            }
            for (k, y) in slots(mine.count, top: place.gateTop, foot: place.gateFoot, metrics: metrics).enumerated() {
                lines[mine[k]].y = y
            }
        }
    }

    /// The heights `n` lines cross a band at, top to bottom: the first
    /// `MapMetrics.slotFirst` below the band's top, the rest
    /// `MapMetrics.slotPitch` apart. Where the last would come nearer the
    /// band's foot than `MapMetrics.slotEnd`, the step shrinks to fit, never
    /// under a line spread; where even that does not fit, the first rises
    /// to `MapMetrics.slotEnd` below the top; and where that does not either,
    /// the lines spread evenly over the band, half a line spread in from its
    /// ends. A single line that does not fit at the first slot crosses at
    /// the last place that keeps `MapMetrics.slotEnd` from the foot, never
    /// higher than `MapMetrics.slotEnd` below the top.
    static func slots(_ n: Int, top: CGFloat, foot: CGFloat, metrics: MapMetrics) -> [CGFloat] {
        guard n > 0 else { return [] }
        let bottom = foot - metrics.slotEnd
        if n == 1 { return [min(top + metrics.slotFirst, max(top + metrics.slotEnd, bottom))] }
        let gaps = CGFloat(n - 1)
        func step(from first: CGFloat) -> CGFloat {
            max(metrics.lineSpread, min(metrics.slotPitch, (bottom - first) / gaps))
        }
        func fits(_ first: CGFloat, _ step: CGFloat) -> Bool { first + step * gaps <= bottom + 1e-6 }
        var first = top + metrics.slotFirst, pitch = step(from: first)
        if !fits(first, pitch) {
            first = top + metrics.slotEnd
            pitch = step(from: first)
        }
        if !fits(first, pitch) {
            first = top + metrics.lineSpread / 2
            pitch = max(0, (foot - metrics.lineSpread / 2 - first) / gaps)
        }
        return (0..<n).map { first + pitch * CGFloat($0) }
    }

    /// Each device's lines' crossings, in the lines' order.
    private static func crossings(_ lines: [DeviceLine]) -> [String: [CGFloat]] {
        var ys: [String: [CGFloat]] = [:]
        for line in lines { ys[line.device, default: []].append(line.y) }
        return ys
    }

    /// Devices stand in the column left of every wall, each level with the
    /// mean of its lines' crossings (`ys`, by device), stacked so none
    /// overlap and none stands above the highest wall. A device with no
    /// line goes below the rest.
    private static func standDevices(
        _ ys: [String: [CGFloat]], devices: [Device], left: CGFloat, top: CGFloat, metrics: MapMetrics
    ) -> [String: CGRect] {
        var rects: [String: CGRect] = [:]
        var items: [(device: Device, item: Item)] = [], rest: [Device] = []
        for device in devices {
            if let mine = ys[device.id], !mine.isEmpty {
                items.append((device, Item(want: mean(mine), lo: top + metrics.device.height / 2, hi: .infinity)))
            } else {
                rest.append(device)
            }
        }
        items = items.stablySorted { p, q in
            p.item.want != q.item.want ? p.item.want < q.item.want : compare(p.device.name, q.device.name) < 0
        }
        var stack = items.map(\.item)
        place(&stack, gap: metrics.device.height + metrics.deviceGap)
        let x = left - metrics.deviceOffset - metrics.device.width
        var bottom = stack.last.map { $0.at + metrics.device.height / 2 } ?? top - metrics.deviceGap
        for (k, entry) in items.enumerated() {
            rects[entry.device.id] = CGRect(origin: CGPoint(x: x, y: stack[k].at - metrics.device.height / 2), size: metrics.device)
        }
        for device in rest.stablySorted(by: Self.byName) {
            rects[device.id] = CGRect(origin: CGPoint(x: x, y: bottom + metrics.deviceGap), size: metrics.device)
            bottom += metrics.deviceGap + metrics.device.height
        }
        return rects
    }

    // MARK: - One line's way

    /// Plans `line`'s way from its app rightward to its wall: its bends, the
    /// street it runs in at the wall (its lane), and the boxes it may be
    /// moved within when its band spaces its lines. `earlier` are the ways
    /// of lines of its band already traced, which a street's way costs a
    /// panel's height more for each it would cross.
    private static func trace(_ line: inout Line, _ shared: Shared, earlier: [Traced]) {
        let metrics = shared.metrics
        let clear = metrics.lineClearance, spread = metrics.lineSpread, panelHeight = metrics.panel.height
        let place = shared.instances[line.place]
        let a = line.appRect, appID = line.app
        let wallX = place.frame.maxX, edge = a.maxX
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
        // Which lines inside the walls share an end with this one, where
        // they meet rather than cross. Both ends of a line inside the walls
        // are apps, and this line's only app is its own.
        let ownEnd = [a]
        var sharesEnd = [Bool](repeating: false, count: shared.inner.count)
        for j in shared.innerAt[appID] ?? [] { sharesEnd[j] = true }

        // Along the line's way, rightward: a rect's near and far edges,
        // whether it reaches past x, whether p comes before q.
        func near(_ r: Block) -> CGFloat { r.x }
        func far(_ r: Block) -> CGFloat { r.maxX }
        func ahead(_ r: Block, _ x: CGFloat) -> Bool { r.maxX > x }
        func before(_ p: CGFloat, _ q: CGFloat) -> Bool { p < q }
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
            let spans = obstacles.filter { ahead($0, x) && $0.maxX > min(o.x, x) && $0.x < o.maxX }
                .map { Span(lo: $0.y, hi: $0.maxY) }
                .sorted { $0.lo != $1.lo ? $0.lo < $1.lo : $0.hi < $1.hi }
            var merged: [Span] = []
            for span in spans {
                if let last = merged.last, span.lo < last.hi + metrics.streetHeight {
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
        // own end bounds it at 0). Of the two places a border clearance
        // either side of that border, it takes, among those that keep these
        // clearances, the one inside none of the frames whose borders it
        // steps off, so a line between two groups' rows runs between their
        // frames; where there is none, the one outside the frame whose
        // border it is; where both lie inside that frame, the nearer.
        func streets(_ o: Block, _ merged: [Span], _ k: Int, from x: CGFloat) -> [Candidate] {
            let restLo = min(x, near(o), wallX), restHi = max(near(o), wallX)
            var borders: [CGFloat] = []
            var frames: [Span] = []
            for group in place.groups where group.frame.maxX > restLo && group.frame.x < restHi {
                borders.append(group.frame.y)
                borders.append(group.frame.maxY)
                frames.append(Span(lo: group.frame.y, hi: group.frame.maxY))
            }
            let border = metrics.borderClearance
            func nearest(_ values: [CGFloat], to y: CGFloat) -> CGFloat? {
                guard var best = values.first else { return nil }
                for v in values.dropFirst() where abs(v - y) < abs(best - y) || (abs(v - y) == abs(best - y) && v < best) {
                    best = v
                }
                return best
            }
            func lane(_ y0: CGFloat, _ y1: CGFloat, _ m0: CGFloat, _ m1: CGFloat, up: Bool) -> CGFloat? {
                if y1 - y0 < metrics.streetHeight { return nil }
                let off = min((y1 - y0) / 2, metrics.lane)
                var y = up ? y1 - off : y0 + off
                if let b = nearest(borders.filter { abs($0 - y) < border }, to: y) {
                    let away = [b - border, b + border].filter { v in
                        v >= y0 + m0 - 1e-6 && v <= y1 - m1 + 1e-6
                            && !borders.contains { $0 != b && abs($0 - v) < border - 1e-6 }
                    }
                    let outside = away.filter { v in !frames.contains { $0.lo < v && v < $0.hi } }
                    // Where both lie inside some frame, the one outside the
                    // frame whose border it is, so it does not run along
                    // inside that frame's edge.
                    let owners = frames.filter { abs($0.lo - b) < 1e-9 || abs($0.hi - b) < 1e-9 }
                    let offOwner = away.filter { v in !owners.contains { $0.lo < v && v < $0.hi } }
                    guard let moved = nearest(!outside.isEmpty ? outside : !offOwner.isEmpty ? offOwner : away, to: y) else { return nil }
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
        // and a panel's height for each line its path would cross: a line
        // inside the walls, or one of its band traced before it.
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
                   Self.crosses(path, box, shared.inner[j].points, q, away: sharesEnd[j] ? ownEnd : [], sharedEnd: metrics.sharedEnd) {
                    n += 1
                }
                j += 1
            }
            // A line whose street this one would run in, its band keeps
            // apart from it, each on the side it comes from; two lines from
            // one app meet where they leave it.
            for other in earlier
                where !(other.street.lo - 1e-6 <= y && y <= other.street.hi + 1e-6)
                && !(box.x1 < other.box.x0 || other.box.x1 < box.x0 || box.y1 < other.box.y0 || other.box.y1 < box.y0)
                && Self.crosses(path, box, other.points, other.box, away: other.app == appID ? ownEnd : [], sharedEnd: metrics.sharedEnd) {
                n += 1
            }
            // The strip along the wall's foot, under the lowest groups, is a
            // last resort: a line there reads as running along the wall.
            let foot = y > place.frame.maxY - metrics.territoryInset.bottom ? panelHeight : 0
            return abs(y - h) + candidate.bias + foot + panelHeight * CGFloat(n)
        }

        // The streets round o's column that the line can reach, each with
        // its cost, and what cut a bend short or shut a street.
        func attempt(_ o: Block, _ x: CGFloat, _ h: CGFloat, _ isFirst: Bool) -> (found: [Candidate], limits: [Block]) {
            let (merged, at) = column(o, from: x)
            var limits: [Block] = [], found: [Candidate] = []
            guard let k = at else { return (found, limits) }
            for var candidate in streets(o, merged, k, from: x) {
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
                let room = xb - xa
                if room < metrics.leastBend - 1e-6 {
                    if let cut { limits.append(cut) }
                    continue
                }
                // A bend narrower than a third of its climb costs three
                // times what it lacks, so a steep one is taken only when it
                // saves more.
                let steep = 3 * max(0, min(abs(candidate.y - from) / MapMetrics.bendSlope, metrics.widestBend) - room)
                if atOnce {
                    candidate.xa = xa
                    candidate.xb = min(xb, xa + metrics.widestBend)
                } else {
                    candidate.xa = max(xa, xb - metrics.widestBend)
                    candidate.xb = xb
                }
                let shape = Router.bend(CGPoint(x: candidate.xa, y: from), CGPoint(x: candidate.xb, y: candidate.y))
                candidate.cost = cost(shape, candidate, h) + steep
                found.append(candidate)
            }
            return (found, limits)
        }

        // Leaving from the top or bottom edge: a quarter turn from the edge,
        // `MapMetrics.sideExit` in from the app's corner, to the street beside
        // the column of what stands flush against it.
        func sideExits(_ blockers: [Block], _ h: CGFloat) -> [Candidate] {
            guard let o = first(of: blockers) else { return [] }
            let (merged, at) = column(o, from: edge)
            guard let k = at else { return [] }
            var found: [Candidate] = []
            for street in streets(o, merged, k, from: edge) {
                let top = street.y < a.y
                if !top && street.y <= a.maxY { continue }
                let ys = top ? a.y : a.maxY, xq = edge - metrics.sideExit
                let t0 = min(ys, street.y), t1 = max(ys, street.y)
                // The turn must be clear of the panels and names that stand
                // between the app's edge and its wall, and the street open
                // from the app's corner on. Only those are tested: a panel
                // directly above or below the app, reaching no nearer the
                // wall than the app's edge, is not, so the turn can cross
                // one.
                let x0 = xq - clear, x1 = edge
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
        // the cheapest way on from it (`MapMetrics.lookAhead` bends ahead; past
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
                return Way(cost: MapMetrics.overPanelCost * panelHeight, bends: [], lane: h)
            }
            let weighed = depth < MapMetrics.lookAhead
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
            let need = max(metrics.leastBend, min(abs(b2.to - b1.from) / MapMetrics.bendSlope, metrics.widestBend))
            if abs(b1.endX - b1.startX) < need - 1e-6 { continue }
            bends.replaceSubrange(i...(i + 1), with: [Bend(startX: b1.startX, endX: b1.endX, from: b1.from, to: b2.to, side: nil)])
        }

        // Where the last run starts, where it bends into it, from what
        // height, and the street around it: what it may be moved within
        // without meeting a panel or a name (outer), or a group border
        // (inner).
        let last = bends.last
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
            lo: min(h, max(top, borderAbove + metrics.borderClearance)),
            hi: max(h, min(bottom, borderBelow - metrics.borderClearance))
        )
        line.gap = nil
        // A line in the gap between the frames of two neighbouring rows,
        // narrower than a street, or in the strip under the lowest frame
        // inside its wall's foot inset, runs inside it, centred with the
        // lines that share it: the gap, a gap clearance in from each border
        // (the strip down to its band's end), is both its boxes, and its
        // middle the line's lane, so its band spaces them evenly across it
        // and none runs on a border. The frames that bound it are those
        // along its street, from where its last bend starts; it lies in a
        // frame only where one stands along its last run, not where one
        // stands beside the bend before it alone.
        let along = place.groups.map(\.frame).filter { $0.maxX > x0 && $0.x < x1 }
        let inFrame = along.contains { $0.maxX > e0 && $0.x < e1 && $0.y < h && h < $0.maxY }
        let ceiling = along.map(\.maxY).filter { $0 <= h }.max()
        let floor = along.map(\.y).filter { $0 >= h }.min()
        if last != nil, !inFrame, let ceiling, (floor ?? hi) - ceiling < metrics.streetHeight {
            let gap = Span(lo: ceiling + metrics.gapClearance, hi: floor.map { $0 - metrics.gapClearance } ?? hi)
            if gap.lo <= gap.hi {
                line.lane = (gap.lo + gap.hi) / 2
                line.outer = gap
                line.inner = gap
                line.gap = gap
            }
        }
    }

    // MARK: - Spacing

    /// Least-squares heights, in the given order, at least `gap` apart, each
    /// inside its own box `lo...hi`.
    @discardableResult
    private static func place(_ items: inout [Item], gap: CGFloat) -> Bool {
        place(&items, offsets: (0..<items.count).map { CGFloat($0) * gap })
    }

    /// Least-squares heights, in the given order, each inside its own box
    /// `lo...hi`, item i at least `offsets[i] - offsets[i - 1]` below the
    /// one before: pool adjacent violators on want - offset, then clip to
    /// the boxes tightened so they rise with i. False, and nothing placed,
    /// when the boxes cannot hold the order at those gaps.
    @discardableResult
    private static func place(_ items: inout [Item], offsets: [CGFloat]) -> Bool {
        let n = items.count
        var least = [CGFloat](repeating: 0, count: n), most = [CGFloat](repeating: 0, count: n)
        var r = -CGFloat.infinity
        for i in 0..<n {
            r = max(r, items[i].lo - offsets[i])
            least[i] = r
        }
        r = .infinity
        for i in stride(from: n - 1, through: 0, by: -1) {
            r = min(r, items[i].hi - offsets[i])
            most[i] = r
        }
        for i in 0..<n where least[i] > most[i] + 1e-6 { return false }
        var blocks: [(sum: CGFloat, count: Int)] = []
        for i in 0..<n {
            blocks.append((items[i].want - offsets[i], 1))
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
                items[i].at = min(max(block.sum / CGFloat(block.count), least[i]), most[i]) + offsets[i]
                i += 1
            }
        }
        return true
    }

    /// Spaces a band's lines, in order, `gap` apart: inside their inner
    /// boxes, else their outer boxes. Where the band's lines cannot all be
    /// spaced so, each run of lines that could come within `gap` of each
    /// other is spaced by itself the same way, else in its outer boxes
    /// closer together; else the whole band's outer boxes closer together
    /// (more lines than a street holds run closer in it, as a bundle, rather
    /// than out over the panels); else anywhere in the band, only when the
    /// order itself cannot be kept in the boxes.
    ///
    /// Lines in one gap between two frames (`Item.gap`), and the lines next
    /// to them in the order that join them (their streets hold the gap, but
    /// for `slack` at either end, and their lanes lie within `reach` of it),
    /// are a bundle: spaced evenly across the gap, `gap` apart or as near as
    /// fills it, centred, in every step but the last.
    private static func space(_ items: inout [Item], gap: CGFloat, lo: CGFloat, hi: CGFloat, reach: CGFloat, slack: CGFloat) {
        guard !items.isEmpty else { return }
        func same(_ a: Span?, _ b: Span?) -> Bool {
            guard let a, let b else { return false }
            return abs(a.lo - b.lo) < 1e-9 && abs(a.hi - b.hi) < 1e-9
        }
        // Lines next to a bundle join it where their streets hold its gap,
        // but for `slack` at either end (a street ends a line clearance
        // from a frame's header or panel, a gap a gap clearance from its
        // border), and they would run within `reach` of it.
        func joins(_ item: Item, _ g: Span) -> Bool {
            item.gap == nil && item.outer.lo <= g.lo + slack + 1e-9 && g.hi - slack <= item.outer.hi + 1e-9
                && item.want > g.lo - reach && item.want < g.hi + reach
        }
        for k in items.indices {
            guard let g = items[k].gap, k == 0 || !same(items[k - 1].gap, g) else { continue }
            var j = k - 1
            while j >= 0, joins(items[j], g) {
                items[j].gap = g
                j -= 1
            }
        }
        for k in items.indices.reversed() {
            guard let g = items[k].gap, k == items.count - 1 || !same(items[k + 1].gap, g) else { continue }
            var j = k + 1
            while j < items.count, joins(items[j], g) {
                items[j].gap = g
                j += 1
            }
        }
        // Each bundle's lines: the gap is both their boxes, and its middle
        // what they want; and the step between two of them.
        var step = [CGFloat](repeating: gap, count: items.count)
        var k = 0
        while k < items.count {
            guard let g = items[k].gap else { k += 1; continue }
            var end = k
            while end + 1 < items.count, same(items[end + 1].gap, g) { end += 1 }
            let n = end - k + 1
            let pitch = n > 1 ? min(gap, (g.hi - g.lo) / CGFloat(n - 1)) : gap
            for j in k...end {
                items[j].inner = g
                items[j].outer = g
                items[j].want = (g.lo + g.hi) / 2 + (CGFloat(j - k) - CGFloat(n - 1) / 2) * pitch
                if j > k { step[j] = pitch }
            }
            k = end + 1
        }
        // Each step between two lines of one bundle, nil where it is open.
        let bundled: [CGFloat?] = items.indices.map { i in i > 0 && same(items[i - 1].gap, items[i].gap) ? step[i] : nil }
        func offsets(_ part: [Item], _ bundled: ArraySlice<CGFloat?>, open: CGFloat) -> [CGFloat] {
            var sum: CGFloat = 0
            return part.indices.map { i in
                if i > 0 { sum += bundled[bundled.startIndex + i] ?? open }
                return sum
            }
        }
        // Lines in their inner boxes, else their outer boxes, `gap` apart.
        func fit(_ part: inout [Item], _ bundled: ArraySlice<CGFloat?>) -> Bool {
            for k in part.indices { part[k].lo = part[k].inner.lo; part[k].hi = part[k].inner.hi }
            if place(&part, offsets: offsets(part, bundled, open: gap)) { return true }
            for k in part.indices { part[k].lo = part[k].outer.lo; part[k].hi = part[k].outer.hi }
            return place(&part, offsets: offsets(part, bundled, open: gap))
        }
        // Lines in their outer boxes at the widest step between lines not
        // of one bundle at which the boxes hold the order, the bundles' own
        // steps kept.
        func squeeze(_ part: inout [Item], _ bundled: ArraySlice<CGFloat?>) -> Bool {
            for k in part.indices { part[k].lo = part[k].outer.lo; part[k].hi = part[k].outer.hi }
            let fixed = offsets(part, bundled, open: 0)
            var widest = CGFloat.infinity
            for i in part.indices {
                var open = 0
                for j in part.indices where j > i {
                    if bundled[bundled.startIndex + j] == nil { open += 1 }
                    guard open > 0 else { continue }
                    widest = min(widest, (part[j].hi - part[i].lo - (fixed[j] - fixed[i])) / CGFloat(open))
                }
            }
            return widest > 1 && place(&part, offsets: offsets(part, bundled, open: min(widest, gap)))
        }
        if fit(&items, bundled[...]) { return }
        // Where the band's lines cannot all keep those steps, the lines
        // that could not come within `gap` of each other in their outer
        // boxes are spaced as separate runs, so a street too narrow for its
        // own lines brings only those closer, not every line of the band.
        var runs: [Range<Int>] = []
        var first = 0
        for k in items.indices where k > 0 && items[k - 1].outer.hi + gap <= items[k].outer.lo {
            runs.append(first..<k)
            first = k
        }
        runs.append(first..<items.count)
        if runs.count > 1 {
            var spaced = items
            let held = runs.allSatisfy { run in
                var part = Array(items[run])
                let steps = bundled[run]
                guard fit(&part, steps) || squeeze(&part, steps) else { return false }
                spaced.replaceSubrange(run, with: part)
                return true
            }
            if held {
                items = spaced
                return
            }
        }
        if squeeze(&items, bundled[...]) { return }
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

    /// `line`'s way as traced, before its band spaces it: from its app, its
    /// bends, to its lane, then level to its wall.
    private static func way(_ line: Line, metrics: MapMetrics) -> [Route.Segment] {
        var segments: [Route.Segment] = []
        var p = CGPoint(x: line.edge, y: line.want)
        for (k, bend) in line.bends.enumerated() {
            let to = k == line.bends.count - 1 ? line.lane : bend.to
            let q = CGPoint(x: bend.endX, y: to)
            if bend.side != nil {
                segments.append(Router.corner(CGPoint(x: bend.startX, y: bend.from), q))
            } else {
                if abs(bend.startX - p.x) > 1 {
                    let level = CGPoint(x: bend.startX, y: p.y)
                    segments.append(Router.straight(p, level))
                    p = level
                }
                segments.append(Router.bend(p, q))
            }
            p = q
        }
        segments.append(Router.straight(p, CGPoint(x: line.wallX, y: p.y)))
        return segments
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
    /// share (`away`, within `sharedEnd` of it). Only pieces whose boxes come within `slack` of each
    /// other are tested: two that stand farther apart cannot meet, so this
    /// gives what testing every pair would, much sooner, as a street is
    /// weighed against every line inside the walls. The answer is whether
    /// any pair meets away from the ends, so the order pairs are tested in
    /// does not change it.
    private static func crosses(
        _ p: [CGPoint], _ pBox: Box, _ q: [CGPoint], _ qBox: Box, away: [Block], sharedEnd: CGFloat
    ) -> Bool {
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

    /// Where a group's name stands in its header, as drawn at `labelScale`
    /// (`MapMetrics.labelScale`): names are drawn at a fixed size on screen,
    /// so this is an estimate of the header font's width, not a measurement.
    private static func nameBlock(_ group: AppGroup, header: Block, labelScale: CGFloat) -> Block {
        let text = "\(group.namespace)  \(group.source)"
        let width = (20 + CGFloat(text.utf16.count) * 12 * 0.56) / labelScale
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
/// egress lines cross at (`lo...hi`), its gates' band (`gateTop` to
/// `gateFoot`), and its groups and apps in the world's order.
private struct Place {
    let id: String
    let frame: Block
    let lo: CGFloat
    let hi: CGFloat
    let gateTop: CGFloat
    let gateFoot: CGFloat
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

/// A line of a band already traced, as a line traced after it weighs it:
/// its app, the street it reaches its wall in, and its way, sampled, with
/// their box.
private struct Traced {
    let app: String
    let street: Span
    let points: [CGPoint]
    let box: Box
}

/// What every line's trace reads.
private struct Shared {
    let instances: [Place]
    let inner: [Inner]
    let metrics: MapMetrics
    /// The inner lines' boxes, in the same order.
    let innerBoxes: [Box]
    /// Which inner lines end at each app, by their indices.
    let innerAt: [String: [Int]]

    init(instances: [Place], inner: [Inner], metrics: MapMetrics) {
        self.instances = instances
        self.inner = inner
        self.metrics = metrics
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
    /// The gap between two frames a line runs in, centred with the lines
    /// that share it (`LinePlanner.space`).
    var gap: Span?
    var at: CGFloat = 0
}

/// One egress line, as it is planned.
private struct Line {
    let connection: Connection
    /// Its instance, as an index into the planner's places.
    let place: Int
    let app: String
    let appRect: Block
    /// Its host's id and name.
    let far: String
    let farName: String

    var id: String { connection.id }
    /// The height it wants at its app.
    var want: CGFloat = 0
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
    /// The gap between two frames it runs in, where it runs in one.
    var gap: Span?
    /// Where it crosses its wall.
    var y: CGFloat = 0
    /// Where it meets its app's edge.
    var exit: CGFloat = 0

    init(connection: Connection, place: Int, app: String, appRect: Block, far: String, farName: String) {
        self.connection = connection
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

/// A device's line into an instance, the tunnel or a keeper's: not traced,
/// but given a slot in its instance's IN band.
private struct DeviceLine {
    let connection: Connection
    /// Its instance, as an index into the planner's places.
    let place: Int
    /// Its device's id and name.
    let device: String
    let deviceName: String
    /// The operator's own tunnel: of two lines whose devices stand level,
    /// it takes the higher slot.
    let isOperatorTunnel: Bool

    var id: String { connection.id }
    /// Where it crosses its wall.
    var y: CGFloat = 0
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
