import FarSightCore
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

    /// Words written for a Mac, for the device they are read on.
    static func here(_ text: String) -> String { text.replacing("his Mac", with: "his \(device)") }

    /// A step of a run, in a list of them.
    static func phase(_ phase: InstallPhase) -> String {
        let words = switch phase {
        case .verifyTokens: "Google accepts this Mac's two certificates"
        case .verifyReadBack: "Google holds what the setup says"
        case .handOff: "The instance is recorded on this Mac"
        case .writerOpen: "Google lets this Mac's writer in"
        case .clusterCreate: "The cluster is asked for"
        case .clusterWait: "Google builds the cluster"
        case .registry: "The instance's image registry"
        case .health: "The cluster answers"
        case .mint: "The tunnel's keys, made on this Mac"
        case .push: "FarCast's images, sent to your registry"
        case .deploy: "FarCast's parts, started"
        case .loadBalancerWait: "Google gives the tunnel its address"
        case .warmUp: "The tunnel answers"
        case .clusterReadWait: "The cluster lets this Mac read it"
        case .grant: "What this Mac may read"
        case .probeWait: "This Mac reads the instance"
        case .rolloutWait: "TechnoCore runs"
        case .storageWait: "DataSphere answers"
        case .storageUnseal: "The storage is opened from this Mac"
        }
        return here(words)
    }

    /// What is being done now, in a line of its own.
    static func doing(_ phase: InstallPhase) -> String {
        switch phase {
        case .verifyTokens, .writerOpen: "Google lets this \(device) in"
        case .verifyReadBack: "Google reads the setup back"
        case .handOff: "Noting it on this \(device)"
        case .clusterCreate: "Asking for the cluster"
        case .clusterWait: "Google builds the cluster"
        case .registry: "Making a store for images"
        case .health: "The cluster answers"
        case .mint: "Making the tunnel's keys"
        case .push: "Sending FarCast's images"
        case .deploy: "Starting its parts"
        case .loadBalancerWait: "Google gives it an address"
        case .warmUp: "The tunnel answers"
        case .clusterReadWait, .grant: "Letting this \(device) look"
        case .probeWait: "Taking a first look"
        case .rolloutWait: "Starting TechnoCore"
        case .storageWait: "Starting DataSphere"
        case .storageUnseal: "Opening the storage"
        }
    }

    static func warning(_ warning: InstallWarning) -> String {
        switch warning {
        case .registryNotCreated: "Google did not make the image registry at first. FarCast makes it before it needs it."
        case .clusterAdopted: "The cluster was already there, set up as asked, and is now this instance's."
        case .storageLate: "DataSphere is there, and did not answer in time."
        case .storageNotOpened: "DataSphere answers, and its storage was not opened."
        }
    }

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
