import Foundation
import Observation
import FarSightCore

/// The region map's camera and what the pointer is over. The picker holds
/// one for the map and the list, so that the list can move the map; which
/// region is selected is the form's, never the map's.
///
/// `Camera`, `RegionCamera` and `RegionPick` are the values behind it. The
/// app map's own model is of a world of apps, so this map has a small one.
@Observable
final class RegionMapModel {
    struct Flight: Equatable {
        let id: Int
        let path: CameraFlight
        let start: Date
    }

    private(set) var viewport = CGSize.zero
    /// Where the camera rests, a flight's goal while one is under way. Nil
    /// is the whole world, which it stays when the map changes size.
    private var resting: Camera?
    private(set) var flight: Flight?
    /// What a press where the pointer is would mean.
    private(set) var under = RegionPick.nothing
    /// Reduce Motion: the camera is there at once.
    var reduceMotion = false

    private enum Gesture { case pan, pinch }

    /// The gesture under way, and the camera it began at.
    @ObservationIgnored private var held: (gesture: Gesture, camera: Camera)?
    /// Whether the last scroll was the map's, so its coasting is too.
    @ObservationIgnored private var tookScroll = false
    @ObservationIgnored private var flights = 0
    @ObservationIgnored private let mask: LandMask
    @ObservationIgnored private var landBySteps: [Int: [CGPoint]] = [:]

    init(mask: LandMask = .earth) {
        self.mask = mask
    }

    // MARK: - Where the camera is

    private var bounds: RegionCamera { RegionCamera(viewport: viewport) }

    /// Where the camera rests.
    var camera: Camera { resting ?? bounds.whole }

    /// The camera a map of `viewport` draws at `date`: during a flight,
    /// wherever it has got to. A map just resized is drawn whole before this
    /// has been told its size.
    func camera(at date: Date, in viewport: CGSize) -> Camera {
        if let flight, viewport == self.viewport, flight.path.duration > 0 {
            return flight.path.camera(at: date.timeIntervalSince(flight.start) / flight.path.duration)
        }
        let bounds = RegionCamera(viewport: viewport)
        return resting.map(bounds.clamped) ?? bounds.whole
    }

    var showsWholeWorld: Bool { resting == nil }

    func viewportChanged(to size: CGSize) {
        guard size != viewport else { return }
        viewport = size
        flight = nil
        held = nil
        if let resting { place(resting) }
    }

    // MARK: - Moving it

    private func place(_ camera: Camera) {
        let camera = bounds.clamped(camera)
        // At the farthest out there is one camera, the whole world's.
        resting = camera.scale > bounds.whole.scale * 1.0001 ? camera : nil
        // The pointer is on another place now.
        under = .nothing
    }

    private func fly(to goal: Camera, style: CameraFlight.Style = .arc) {
        let now = Date()
        let path = CameraFlight(from: camera(at: now, in: viewport), to: bounds.clamped(goal), viewport: viewport, style: style)
        held = nil
        flight = nil
        place(goal)
        guard !reduceMotion, path.duration > 0 else { return }
        flights += 1
        let id = flights
        flight = Flight(id: id, path: path, start: now)
        Task { [weak self] in
            try? await Task.sleep(for: .seconds(path.duration))
            if self?.flight?.id == id { self?.flight = nil }
        }
    }

    /// Stops a flight where it is, so a gesture starts from what is drawn.
    private func land() {
        guard flight != nil else { return }
        let drawn = camera(at: Date(), in: viewport)
        flight = nil
        place(drawn)
    }

    func showWholeWorld() { fly(to: bounds.whole) }

    /// Shows every one of `regions`: those a press could not tell apart.
    func show(_ regions: [Region]) { fly(to: bounds.fitting(regions)) }

    /// Shows a region picked in the list. A map that shows it already stays
    /// where it is, so going down the list does not swing the world about.
    func reveal(_ region: Region) {
        let point = WorldProjection.point(region)
        let clear = CGRect(origin: .zero, size: viewport).insetBy(dx: RegionCamera.margin, dy: RegionCamera.margin)
        guard !showsWholeWorld, !clear.contains(camera.screen(point, in: viewport)) else { return }
        fly(to: Camera(center: point, scale: camera.scale))
    }

    // MARK: - The pointer

    /// The region a press at `point` selects. Where several stand too close
    /// to tell apart it goes in on them, and selects none.
    func press(at point: CGPoint, in regions: [Region]) -> String? {
        switch RegionPick.at(point, in: regions, camera: camera(at: Date(), in: viewport), viewport: viewport) {
        case .region(let id):
            return id
        case .closer(let ids):
            show(regions.filter { ids.contains($0.id) })
            return nil
        case .nothing:
            return nil
        }
    }

    /// The pointer at `point`, or gone.
    func hover(_ point: CGPoint?, in regions: [Region]) {
        var under = RegionPick.nothing
        if let point, flight == nil {
            under = RegionPick.at(point, in: regions, camera: camera, viewport: viewport)
        }
        if under != self.under { self.under = under }
    }

    // MARK: - Gestures

    /// A drag that has come `translation` from its start. A pinch owns the
    /// camera while it lasts, and a drag goes on from where it left it.
    func pan(_ translation: CGSize) {
        guard held?.gesture != .pinch else { return }
        if held == nil {
            land()
            held = (.pan, camera.panned(by: CGSize(width: -translation.width, height: -translation.height)))
        }
        if let held { place(bounds.panned(held.camera, by: translation)) }
    }

    func pinch(_ magnification: CGFloat, at anchor: CGPoint) {
        if held?.gesture != .pinch {
            land()
            held = (.pinch, camera)
        }
        if let held { place(bounds.zoomed(held.camera, by: magnification, keeping: anchor)) }
    }

    func panEnded() {
        if held?.gesture == .pan { held = nil }
    }

    func pinchEnded() {
        if held?.gesture == .pinch { held = nil }
    }

    /// A scroll over the map; returns whether the map took it. Only one with
    /// ⌘ held is the map's, and zooms, as ⌘ does on the app map: the map
    /// stands in a page longer than its window, and a plain scroll moves the
    /// page wherever the pointer is. What a scroll coasts on to is the
    /// page's or the map's as the scroll was, ⌘ let go or not.
    func scrolled(by delta: CGSize, at point: CGPoint, precise: Bool, command: Bool, momentum: Bool) -> Bool {
        if momentum { return tookScroll }
        tookScroll = command
        guard command else { return false }
        land()
        place(bounds.zoomed(camera, by: pow(precise ? 1.006 : 1.1, delta.height), keeping: point))
        return true
    }

    // MARK: - The land

    /// The nearest two dots of land stand, in points.
    nonisolated static let leastSpacing: CGFloat = 4

    /// How many degrees apart the dots stand at `scale`: whole ones, as the
    /// mask's cells are, and as few as keep them `leastSpacing` apart.
    nonisolated static func step(at scale: CGFloat) -> Int {
        max(Int((leastSpacing / (WorldProjection.perDegree * scale)).rounded(.up)), 1)
    }

    /// The land's dots at `scale`, in world units, and how far apart they
    /// stand on screen.
    func land(at scale: CGFloat) -> (dots: [CGPoint], spacing: CGFloat) {
        let step = Self.step(at: scale)
        let spacing = CGFloat(step) * WorldProjection.perDegree * scale
        if let dots = landBySteps[step] { return (dots, spacing) }
        // Short of the map's top and foot, where a pane's edge would cut
        // through a row of them.
        let shown = WorldProjection.shown.insetBy(dx: 0, dy: 20)
        let dots = mask.dots(step: step).filter(shown.contains)
        landBySteps[step] = dots
        return (dots, spacing)
    }
}
