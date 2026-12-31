/// How long the operator waits for each line, and why so long. All but the
/// first three and the verification are first guesses, until a walk has
/// measured them.
///
/// What a deadline does is `RunRules`' to say: farcast is stopped at it.
public struct CLIDeadlines: Sendable, Equatable {
    /// It prints what is compiled into it.
    public var version: Duration = .seconds(5)
    /// It reads this Mac's files, as the reader's does (`CLIReader`).
    public var instances: Duration = .seconds(10)
    /// farcast gives itself 60 seconds for it, and the reader waits as long.
    public var world: Duration = .seconds(75)
    /// `install --check`, and a setup shown again: this Mac's files alone.
    public var look: Duration = .seconds(20)
    /// It makes two pairs of keys and four certificates, and writes them to
    /// this Mac's disk.
    public var setup: Duration = .seconds(60)
    /// farcast itself waits 10 minutes for Google to take the setup, and says
    /// then why it did not: this leaves it the time to.
    public var verification: Duration = .seconds(12 * 60)
    /// It reads Google and the cluster, a call at a time, each of which may
    /// take a minute, and a release's counts what the storage holds.
    public var plan: Duration = .seconds(5 * 60)
    /// An abandon asks Google nothing.
    public var abandonPlan: Duration = .seconds(20)

    public init() {}

    /// Nil for what must be let run to its end: farcast bounds a confirm
    /// itself, and records what it did; and half a copy of the keys is none.
    func deadline(of command: CLICommand) -> Duration? {
        switch command {
        case .version: version
        case .instances: instances
        case .world: world
        case .offer, .check, .show: look
        case .setup: setup
        case .verify: verification
        case .plan(.abandon): abandonPlan
        case .plan(.install), .plan(.release): plan
        case .confirm, .exportKeys: nil
        }
    }
}
