import SwiftUI
import FarSightCore

/// The install's steps, in order; the bar at the foot names them. A removal
/// is no step of an install: it stands in the place of one.
enum InstallStep: Int, Identifiable, Comparable {
    case welcome, cloud, place, limit, name, keys, google, install
    case removal

    /// The eight on the bar.
    static let path: [InstallStep] = [.welcome, .cloud, .place, .limit, .name, .keys, .google, .install]
    /// The height every step's title stands at the top of, so that only what
    /// changes moves.
    static let tallest: CGFloat = 550

    var id: Int { rawValue }
    static func < (a: InstallStep, b: InstallStep) -> Bool { a.rawValue < b.rawValue }

    var label: String {
        switch self {
        case .welcome: "Welcome"
        case .cloud: "Cloud"
        case .place: "Place"
        case .limit: "Limit"
        case .name: "Name"
        case .keys: "Keys"
        // The bar is read before a cloud is chosen, and names none.
        case .google: "Connect"
        case .install: "Install"
        case .removal: "Remove"
        }
    }

    /// The steps a screen of the wizard may be shown on; none for a removal,
    /// which covers whichever it began on.
    static func of(_ screen: InstallScreen) -> [InstallStep] {
        switch screen {
        case .start, .before: [.welcome]
        case .basics: [.cloud, .place, .limit, .name]
        case .keys: [.keys]
        case .google, .checking: [.google]
        case .cost, .creating, .ready: [.install]
        case .abandon, .release, .removed, .explain: []
        }
    }
}

/// What the help says of the thing last pressed, or of the step.
struct InstallHelp {
    enum Drawing {
        case toolbar(LandmarkToolbar.Mark)
        case authorize
        case terminal(LandmarkTerminal)
    }

    typealias Notice = (tone: InstallNotice.Tone, text: String)

    struct Act: Identifiable {
        var title: String
        var run: () -> Void
        var id: String { title }
    }

    var symbol: String
    var title: String
    var text: [String]
    var notice: Notice? = nil
    var drawing: Drawing? = nil
    /// A page at the provider it speaks of.
    var address: ConsoleAddress? = nil
    var acts: [Act] = []
}

/// More than the help has room for, for whoever wants all of it: opened over
/// the step's panes, and closed again.
enum InstallReading: Equatable {
    /// The setup, its digest, the two certificates and what Google learns.
    case setup
    /// What to do when Cloud Shell says something else.
    case troubles
    /// The plan as farcast states it, and its digest.
    case plan
    case teardown
    /// What farcast printed as a removal ended, where the app could not read
    /// it.
    case answer
}

extension InstallPart {
    var name: String {
        switch self {
        case .cluster: "The cluster"
        case .address: "Front door"
        case .fatline: "FatLine"
        case .shrike: "Shrike"
        case .technocore: "TechnoCore"
        case .datasphere: "DataSphere"
        }
    }

    var symbol: String {
        switch self {
        case .cluster: "square.stack.3d.up"
        case .address: "door.left.hand.open"
        case .fatline: "point.3.connected.trianglepath.dotted"
        case .shrike: "eye"
        case .technocore: "cpu"
        case .datasphere: "lock.shield"
        }
    }

    /// What it is, in the fewest words.
    var brief: String {
        switch self {
        case .cluster: "Where it all runs"
        case .address: "The way in from here"
        case .fatline: "The encrypted tunnel"
        case .shrike: "Watches the tunnel"
        case .technocore: "Watches the spending"
        case .datasphere: "Encrypted storage"
        }
    }

    var text: [String] {
        switch self {
        case .cluster: [
            "Where Google runs all of it: FarCast's own parts, and later your applications.",
            // Google's fee, and the one figure here that is not farcast's
            // (ADR 0003).
            "If your billing account already runs another cluster, Google adds its fee for a second one, about $73 a month.",
        ]
        case .address: [
            "A public address at Google, so this \(InstallWords.device) can reach your FarCast.",
            "Only a certificate from this \(InstallWords.device) gets past it. Google carries only encrypted traffic.",
        ]
        case .fatline: ["What your applications send out goes through it, except the looking up of names, and it lets through only what you allowed."]
        case .shrike: [
            "Watches what goes through FatLine, and tells you what an application tried to reach.",
            "It is part of FatLine, and costs nothing more.",
        ]
        case .technocore: ["Adds up what your applications and FarCast's own parts cost, shows how near your limit that is, and stops your applications when it is reached."]
        case .datasphere: [
            "Encrypts what your applications store. Google still sees how many files there are, how large, how they are grouped and when they are used, but never their names or what is in them.",
            "The master keys are made on this \(InstallWords.device). Keep a copy: without them, what you stored is gone.",
        ]
        }
    }

    /// The application on the map that it is.
    var role: SystemRole? {
        switch self {
        case .cluster, .address: nil
        case .fatline: .boundary
        case .shrike: .monitor
        case .technocore: .kernel
        case .datasphere: .storage
        }
    }
}

/// What the one yes covers beside the parts, each in a line of its own.
enum InstallTerm: Int, CaseIterable, Identifiable {
    case billing, limit, keys, address, reading

    var id: Int { rawValue }

    var symbol: String {
        switch self {
        case .billing: "calendar"
        case .limit: "gauge.with.dots.needle.67percent"
        case .keys: "key"
        case .address: "globe"
        case .reading: "eye"
        }
    }

    var line: String {
        switch self {
        case .billing: "Google bills you until you remove it."
        case .limit: "The bill can pass your limit."
        case .keys: "The master storage keys are only on this \(InstallWords.device). Lose them, lose the data."
        case .address: "Its public address lets only this \(InstallWords.device) in."
        case .reading: "This app sees what runs and its logs. It changes nothing without your yes."
        }
    }

    var title: String {
        switch self {
        case .billing: "When it bills"
        case .limit: "What the limit covers"
        case .keys: "The storage keys"
        case .address: "The public address"
        case .reading: "What this app sees"
        }
    }

    func text(_ floor: InstallFloor?) -> [String] {
        switch self {
        case .billing: ["The cluster bills from the moment it is made. Removing FarCast deletes it, and takes one more paste in Google."]
        case .limit: [CostWords.notCounted(floor), "At the limit, your applications stop. FarCast's own parts never do."]
        case .keys: [
            "The master keys stay on this \(InstallWords.device).",
            "To open the storage, working keys made from them go to DataSphere's key holder in the cluster. It keeps them in memory only, on Google's machines. A new FarCast has no application yet, so none goes now.",
            "Keep a copy: at the end FarCast offers to save one. Without them, what you stored cannot be read again, by anyone.",
            "When Google restarts its machines, storage can lock. Your applications then wait until you unlock it from this \(InstallWords.device).",
        ]
        case .address: ["Anyone can find the address, and see that a FarCast of this name is there. Only a certificate this \(InstallWords.device) made gets in."]
        case .reading: [
            "What runs, what it costs, and what your applications write to their logs. This is how FarSight shows you your FarCast.",
            "It looks with a key that can change nothing. The other key opens only for what you say yes to.",
        ]
        }
    }
}
