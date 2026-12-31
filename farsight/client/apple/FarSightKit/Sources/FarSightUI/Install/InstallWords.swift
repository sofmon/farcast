import FarSightCore
import Foundation
#if os(iOS)
import UIKit
#endif

/// The wizard's words for what farcast says in codes: the ones more than one
/// screen uses.
enum InstallWords {
    #if os(iOS)
    static let isTouch = true
    static var device: String { UIDevice.current.userInterfaceIdiom == .pad ? "iPad" : "iPhone" }
    #elseif os(visionOS)
    static let isTouch = true
    static let device = "Vision Pro"
    #else
    static let isTouch = false
    static let device = "Mac"
    #endif

    /// What the operator may do while an install runs. On a Mac that is a
    /// farcast of its own, which nothing of the app's stops (`RunRules`).
    static let whileInstalling = isTouch ? "Keep FarCast open." : "farcast goes on even if you quit FarCast."
    /// The same, before anything has begun: a step before the install is
    /// stopped by a quit, so it says which part goes on.
    static let beforeInstalling = isTouch ? "While it installs, keep FarCast open." : "While it installs you may even quit FarCast: farcast goes on."

    /// Words written for a Mac, for the device they are read on.
    static func here(_ text: String) -> String { text.replacing("his Mac", with: "his \(device)") }

    /// The name of what a step is about, in the middle of a sentence.
    private static func name(_ part: ProgressEvent.Part?) -> String {
        switch part {
        case .fatLine: "FatLine"
        case .shrike: "Shrike"
        case .technoCore: "TechnoCore"
        case .dataSphere: "DataSphere"
        case .reader: "this Mac's reader"
        case nil: "FarCast"
        }
    }

    /// A step of a run, in a list of them.
    static func phase(_ step: PhaseProgress) -> String {
        let words = switch step.phase {
        case .planCheck: "What you agreed to still holds"
        case .verifyTokens: "Google accepts this Mac's two certificates"
        case .verifyReadBack: "Google holds what the setup says"
        case .handOff: "The instance is recorded on this Mac"
        case .writerOpen: "Google lets this Mac's writer in"
        case .clusterCreate: "The cluster is asked for"
        case .clusterWait: "Google builds the cluster"
        case .registry: "The instance's image registry"
        case .health: "The cluster answers"
        case .mint where step.part == .dataSphere: "The encrypted storage, and its keys on this Mac"
        case .mint: "The tunnel's keys, made on this Mac"
        case .push: "The image of \(name(step.part)), sent to your registry"
        case .deploy where step.part == .reader: "What this Mac may read in the cluster"
        case .deploy: "\(CostWords.capitalised(name(step.part))), started"
        case .rolloutWait: "\(CostWords.capitalised(name(step.part))) runs"
        case .loadBalancerWait: "Google gives the tunnel its address"
        case .warmUp: "The tunnel answers"
        case .clusterReadWait: "The cluster lets this Mac read it"
        case .readOnlyCheck: "Reading is all that this Mac's reader can do"
        case .grant where step.part == .dataSphere: "DataSphere may use the storage"
        case .grant: "What this Mac may read at Google"
        case .probeWait: "This Mac reads the instance"
        case .storageWait: "DataSphere answers"
        case .storageUnseal: "The storage is opened from this Mac"
        case .clusterDelete: "Google deletes the cluster"
        case .registryDelete: "Google deletes the image registry"
        case .bucketDelete: "Google deletes the encrypted storage"
        case .localErase: "Its keys and its record go from this Mac"
        }
        return here(words)
    }

    /// What is being done now, in a line of its own.
    static func doing(_ step: PhaseProgress) -> String {
        switch step.phase {
        case .planCheck: "Looking whether all is as you read it"
        case .verifyTokens, .writerOpen: "Google lets this \(device) in"
        case .verifyReadBack: "Google reads the setup back"
        case .handOff: "Noting it on this \(device)"
        case .clusterCreate: "Asking for the cluster"
        case .clusterWait: "Google builds the cluster"
        case .registry: "Making a store for images"
        case .health: "The cluster answers"
        case .mint where step.part == .dataSphere: "Making the storage and its keys"
        case .mint: "Making the tunnel's keys"
        case .push: "Sending the image of \(name(step.part))"
        case .deploy where step.part == .reader: "Letting this \(device) look"
        case .deploy, .rolloutWait: "Starting \(name(step.part))"
        case .loadBalancerWait: "Google gives it an address"
        case .warmUp: "The tunnel answers"
        case .clusterReadWait: "Letting this \(device) look"
        case .readOnlyCheck: "Checking that it can only look"
        case .grant where step.part == .dataSphere: "Letting DataSphere use the storage"
        case .grant: "Letting this \(device) look"
        case .probeWait: "Taking a first look"
        case .storageWait: "Waiting for DataSphere"
        case .storageUnseal: "Opening the storage"
        case .clusterDelete: "Google deletes the cluster"
        case .registryDelete: "Google deletes the images"
        case .bucketDelete: "Google deletes the storage"
        case .localErase: "Clearing this \(device)"
        }
    }

    /// What farcast went on past, in words; nil for what is said elsewhere
    /// already, by the form, the plan or the list of what this device holds.
    static func warning(_ warning: ProgressWarning) -> String? {
        let words: String? = switch warning.code {
        case .registryNotCreated: "Google did not make the image registry at first. FarCast makes it before it needs it."
        case .clusterAdopted: "The cluster was already there, set up as asked, and is now this instance's."
        case .rolloutUnfinished: "\(CostWords.capitalised(warning.part.map(name) ?? "one part")) is there, and FarCast did not see it ready in time."
        case .storageNotOpened: "DataSphere answers, and its storage was not opened."
        case .notRecorded: "Not all that was made could be noted on this Mac, so its list of this FarCast may miss a part."
        case .anchorExpired: "This Mac's \(role(warning)) for \(whose(warning)) has ended. This app cannot make it a new one yet."
        case .anchorExpiring: "This Mac's \(role(warning)) for \(whose(warning)) ends soon. This app cannot make it a new one yet."
        case .tunnelExpired: "The private tunnel to \(whose(warning)) is closed, because its certificates have ended. \(renewal(warning))"
        case .tunnelExpiring: "The certificates of the private tunnel to \(whose(warning)) end soon, and then it closes. \(renewal(warning))"
        case .belowFloor, .regionNotInCatalogue, .regionRestricted, .regionNotShaped, .pendingStale, .filesLeft, .other, .unknown: nil
        }
        return words.map(here)
    }

    private static func role(_ warning: ProgressWarning) -> String {
        switch warning.role {
        case "reader": "certificate to read"
        case "writer": "certificate to change"
        default: "certificate"
        }
    }

    private static func whose(_ warning: ProgressWarning) -> String { warning.instance.map(Display.name) ?? "a FarCast" }

    /// What makes a tunnel's certificates new: no line this app runs.
    private static func renewal(_ warning: ProgressWarning) -> String {
        "In Terminal on this Mac, “farcast redeploy\(warning.instance.map { " " + Display.name($0) } ?? "")” makes them new."
    }

    /// What a removal could not take off this device, and what to do.
    static func left(_ leftover: InstallLeftover) -> String {
        let what = switch leftover {
        case .keysAndEntry: "Not all of its keys and files could be removed from this Mac."
        case .entry: "Its keys are erased, and its file could not be removed from this Mac."
        case .record: "Its keys are erased, and its record could not be removed from this Mac."
        case .other: "Not all of it could be removed from this Mac."
        }
        return here("\(what) The start still shows it: remove it there once more.")
    }

    /// The words for a silence of farcast's that has lasted two minutes; nil
    /// for a shorter one.
    static func silence(from last: Date, to now: Date) -> String? {
        let minutes = Int(now.timeIntervalSince(last)) / 60
        return minutes < 2 ? nil : "No word from farcast for \(minutes) minutes. It may still be at work, so leave it running."
    }

    /// What each of farcast's kinds of failure means for the operator, and
    /// what to do. farcast's own words, which name the thing it was about,
    /// stand beside it. A kind alone never says that a cluster is there or
    /// bills, nor that nothing was made, unless no run that ends so makes
    /// anything: most come from a plan and from the middle of an install both,
    /// and what is there is the listing's to say.
    static func meaning(_ kind: InstallFailure.Kind) -> String {
        let words = switch kind {
        case .lineRefused: "That is not the line this install waits for. Copy all of it from Cloud Shell, and paste it again."
        case .setupMismatch: "Google holds another setup than this install's. Trying again does not change it: remove this install, and start again."
        case .nameTaken: "This Mac already holds a FarCast of that name. Go on with that one, or choose another name."
        case .installPending: "An install of that name is begun on this Mac already. Go on with that one, or choose another name."
        case .installState: "It is not where this step needs it to be. The start shows how far it is."
        case .pendingUnrecorded: "What is left of this install does not say what it was. It can only be removed."
        case .planChanged: "Something that this rests on changed after you read it. Look again: FarCast shows you what it would do now, and asks you before it goes on."
        case .createUnfinished: "FarCast stopped waiting for the cluster, and Google may still finish it. Wait a little, then look again."
        case .rolloutStalled: "A part was put on the cluster and did not come up in time. It may only need longer: wait a few minutes, then look again."
        case .tunnelUnreachable: "The tunnel to it did not answer in time. Look at this Mac's connection, wait a few minutes, then look again."
        case .clusterFailed: "Google has a cluster of its name that cannot be used, and trying again does not mend it."
        // Of an install that has asked for its cluster, whose release goes by
        // the name. The removal of any other deletes no cluster, and the page
        // says so.
        case .clusterForeign: "The cluster at Google with this name belongs to another FarCast install, so FarCast leaves it alone. Removing this one would delete it. Keep this one, and start another under another name."
        case .clusterUnreachable: "Google, or the cluster, could not be reached. Look at this Mac's connection, wait a little, then look again."
        case .credentialRefused: "Google did not let this Mac in. A new setup can need a few minutes: wait a little, then try again."
        case .credentialMissing: "This Mac does not hold the key that this needs. If you made this FarCast on another Mac, do it there."
        case .credentialExpired: "This Mac's certificate has ended, so Google does not let it in any more. This app cannot make it a new one yet."
        case .forbidden: "Google knows this Mac and does not allow it this. A new setup's rights can need a few minutes: wait a little, then try again."
        case .clusterRejected: "Google, or the cluster, refused what FarCast asked of it. Look again before you go on."
        case .bucketHoldsData: "Its encrypted storage holds data, and FarCast does not delete that unasked."
        case .runInProgress: "Another run of farcast is still at work on this one, so nothing was done now. It finishes, and writes down what it did. Wait a little, then look again."
        case .notFound: "farcast did not find it on this Mac, as what this step takes it for. The start shows what there is."
        case .versionSkew: "This farcast is older or newer than what this FarCast holds. Put the newest farcast on this Mac, then try again."
        case .recordUnreadable: "What this Mac keeps of it cannot be read, or misses something that was made. What farcast says itself names which. Put that right, then look again."
        case .timeout: "It did not answer in time. Wait a little, then try again."
        case .usage: "farcast did not take what this app asked of it, and did nothing. Go back, and check what you chose."
        case .notStarted: "farcast could not be started, so nothing was done. Look whether it is still where you picked it."
        case .answerUnread: "farcast ended, and this app could not read its answer. It may have done what was asked: look before you go on."
        case .otherCommit: "This farcast and this app are not known to be of one build, so the app goes by nothing it says. Give the app the farcast that was built with it, then look again."
        case .internal: "farcast stopped for a reason this app has no words for. What it said itself is shown here."
        }
        return here(words)
    }

    /// Of an install whose removal began, where `clusterForeign` is said of it:
    /// nobody here can say whether that cluster still stands.
    static let removingAnothers = "Its removal began and did not finish. The cluster at Google with its name was another FarCast install's, and may be gone already. If it is still there, going on would delete it: leave this one as it is, and start another under another name."
    /// Over the box for the name, where a removal would delete that cluster.
    /// farcast said whose it is when it was last asked to install this one,
    /// and a removal does not look again.
    static let deletesAnothers = "The cluster at Google with this name belongs to another FarCast install, as far as farcast last said. Removing this one deletes that cluster, with everything on it. Leave here to keep it, and start another under another name."
    /// The same once a removal began, or where nobody can say whether one did.
    static let mayHaveDeletedAnothers = "The cluster at Google with this name was another FarCast install's, as far as farcast last said. This removal may have deleted it already. If it is still there, going on deletes it, with everything on it."

    /// What `lacking` names, for the operator: Shrike is part of FatLine.
    static func missing(_ lacking: [InstallLack]) -> [String] {
        lacking.compactMap { lack in
            switch lack {
            case .part(.shrike) where lacking.contains(.part(.fatline)): nil
            case .part(let part): part.name
            case .reader: "this \(device)'s right to look"
            case .other: "a part this app has no name for"
            }
        }
    }

    /// Of an install that another farcast is at work on, whatever this app was
    /// about to do with it. What the other one does no file here says.
    static let anotherAtWork = "Another run of farcast is still at work on this one. It finishes by itself, and writes down what it did. Wait a little, then look again."
    /// The meaning of `runInProgress` once a look has found nobody at work any
    /// more, or no one on this install.
    static let anotherWasAtWork = "Another run of farcast was at work, so nothing was done now. Try again."

    /// Said over a new plan alone, which takes the place of one whose yes was
    /// refused before anything was done (`InstallNote.planChanged`).
    static let planChanged = "Something changed since you read this, and nothing was done. Read it again before you confirm."

    /// The button that opens `address`.
    static func open(_ address: ConsoleAddress) -> String {
        switch address {
        case .cloudShell: GoogleWords.openCloudShell
        case .billing: "Open billing in your browser"
        case .projects: "Open your projects in your browser"
        }
    }

    // MARK: - Money

    /// Whole dollars without their cents: "$200", "$149.50".
    static func dollars(_ cents: Int) -> String {
        cents % 100 == 0 ? "$\(cents / 100)" : Format.dollars(cents)
    }
}
