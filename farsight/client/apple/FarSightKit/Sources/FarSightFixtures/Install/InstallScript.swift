import Foundation
import FarSightCore

/// One step of farcast's, and how long the prototype takes over it. What it
/// says of a wait is farcast's own; how long it really waits is only for
/// watching.
struct ScriptedStep {
    var phase: ProgressPhase
    var part: ProgressEvent.Part?
    var seconds: Double
    /// How many tries do not pass, and how long until each next one, as
    /// farcast says it.
    var tries = 0
    var retryIn: Int?
    /// When farcast gives up, in seconds from the step's beginning.
    var bound: TimeInterval?

    init(_ phase: ProgressPhase, _ part: ProgressEvent.Part? = nil, _ seconds: Double, tries: Int = 0, retryIn: Int? = nil, bound: TimeInterval? = nil) {
        self.phase = phase
        self.part = part
        self.seconds = seconds
        self.tries = tries
        self.retryIn = retryIn
        self.bound = bound
    }
}

/// farcast's steps in farcast's order, which a test holds against the lines
/// that farcast itself writes. They stand here in Swift because this target
/// ships no such file.
extension InstallFixtures {
    static let planCheck = ScriptedStep(.planCheck, nil, 0.8)
    static let handOff = ScriptedStep(.handOff, nil, 0.8)
    static let writerOpen = ScriptedStep(.writerOpen, nil, 1)
    static let clusterCreate = ScriptedStep(.clusterCreate, nil, 1.5)
    static let clusterWait = ScriptedStep(.clusterWait, nil, 9, tries: 3, retryIn: 15, bound: 1800)
    static let registry = ScriptedStep(.registry, nil, 1)
    static let health = ScriptedStep(.health, nil, 1.2)
    /// The tunnel of an instance gone on with that has one already.
    static let tunnelAnswers = ScriptedStep(.warmUp, nil, 1)

    static let fatline: [ScriptedStep] = [
        .init(.mint, .fatLine, 0.5), .init(.registry, .fatLine, 0.4), .init(.push, .fatLine, 1.2), .init(.push, .shrike, 0.8),
        .init(.deploy, .fatLine, 0.8), .init(.rolloutWait, .fatLine, 1.5), .init(.loadBalancerWait, .fatLine, 3), .init(.warmUp, .fatLine, 1.5),
    ]
    static let reader: [ScriptedStep] = [
        .init(.deploy, .reader, 0.6), .init(.clusterReadWait, .reader, 2), .init(.readOnlyCheck, .reader, 0.6), .init(.grant, .reader, 1),
        .init(.probeWait, .reader, 1.5),
    ]
    static let kernel: [ScriptedStep] = [
        .init(.registry, .technoCore, 0.4), .init(.push, .technoCore, 1), .init(.deploy, .technoCore, 0.8), .init(.rolloutWait, .technoCore, 2),
    ]
    static let storage: [ScriptedStep] = [
        .init(.mint, .dataSphere, 0.5), .init(.grant, .dataSphere, 0.6), .init(.registry, .dataSphere, 0.4), .init(.push, .dataSphere, 1),
        .init(.deploy, .dataSphere, 0.8),
    ]
    static let readersStorage: [ScriptedStep] = [.init(.grant, .reader, 0.8), .init(.probeWait, .reader, 1)]
    static let storageWait = ScriptedStep(.storageWait, .dataSphere, 2)
    static let storageUnseal = ScriptedStep(.storageUnseal, .dataSphere, 1.2)

    /// A release's of an install that never asked for a cluster: farcast
    /// ends its hand-off, and clears this Mac.
    static let releasingHandOff: [ScriptedStep] = [handOff, .init(.localErase, nil, 0.4)]

    /// A release's, of an instance with a bucket or with none.
    static func releasing(hasBucket: Bool) -> [ScriptedStep] {
        [.init(.clusterDelete, nil, 3, tries: 1, bound: 900), .init(.registryDelete, nil, 0.6)]
            + (hasBucket ? [.init(.bucketDelete, nil, 0.6)] : []) + [.init(.localErase, nil, 0.4)]
    }
}

/// What a run says as farcast does, and the pauses between.
struct ScriptedVoice {
    let command: String
    let pace: Double
    let say: @Sendable (InstallProgress) -> Void

    func pause(_ seconds: Double) async {
        guard pace > 0 else { return }
        try? await Task.sleep(for: .seconds(seconds * pace))
    }

    func begin(_ step: ScriptedStep) { say(event(step, .began)) }
    func end(_ step: ScriptedStep) { say(event(step, .ended)) }

    /// The whole of a step, unless `stops`: one that farcast does not get
    /// past has no end.
    func play(_ step: ScriptedStep, stops: Bool = false) async {
        begin(step)
        let until = step.bound.map { Date.now.addingTimeInterval($0) }
        for attempt in 0..<step.tries {
            // A wait that only shows a sign of life counts no tries.
            say(event(step, .waiting(attempt: step.retryIn == nil ? nil : attempt + 1, retryIn: step.retryIn, until: until)))
            await pause(step.seconds / Double(step.tries))
        }
        if step.tries == 0 { await pause(step.seconds) }
        if !stops { end(step) }
    }

    func play(_ steps: [ScriptedStep]) async {
        for step in steps { await play(step) }
    }

    func warn(_ code: ProgressWarning.Code, _ part: ProgressEvent.Part? = nil) {
        say(.warning(ProgressWarning(command: command, code: code, at: .now, part: part)))
    }

    private func event(_ step: ScriptedStep, _ state: ProgressEvent.State) -> InstallProgress {
        .event(ProgressEvent(command: command, phase: step.phase, state: state, at: .now, part: step.part))
    }
}
