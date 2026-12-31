import Testing
@testable import FarSightCore

/// Which copies of farcast the wizard offers, and what it says of each: of
/// the file before it is run, and of what it can do once it has said so.
@Suite("Install: which farcast")
struct FarcastFinderTests {
    typealias R = InstallReplies

    static let homebrew = "/opt/homebrew/bin/farcast"
    static let local = "/usr/local/bin/farcast"
    static let bin = "/Users/op/bin/farcast"
    static let cellar = "/opt/homebrew/Cellar/farcast/1/bin/farcast"

    /// A Mac with an executable farcast at each of `paths`, in directories
    /// only their owner can write, and `links` between them.
    static func probe(_ paths: [String], links: [String: String] = [:]) -> FakeProbe {
        var entries: [String: FileEntry] = [:]
        for path in paths + links.keys + links.values {
            if links[path] == nil { entries[path] = Fixture.executable }
            if let directory = ChildEnvironment.directory(of: path) { entries[directory] = Fixture.directory }
        }
        return FakeProbe(entries: entries, links: links)
    }

    static func found(_ probe: FakeProbe, chosen: [String] = []) -> [FarcastCandidate] {
        FarcastFinder.candidates(home: "/Users/op", probe: probe, bundlePath: Fixture.bundlePath, chosen: chosen)
    }

    static func candidate(_ path: String, _ probe: FakeProbe) -> FarcastCandidate {
        FarcastFinder.candidate(at: path, probe: probe, bundlePath: Fixture.bundlePath)
    }

    // MARK: - The file

    @Test("a file the operator chose has Settings' verdict, whatever it is and wherever it lies")
    func chosen() {
        let path = "/Users/op/Downloads/farcast-darwin-arm64"
        var probe = Self.probe([path])
        #expect(Self.candidate(path, probe) == FarcastCandidate(path: path))
        for (entry, reason) in [
            (nil, SettingsProblem.Reason.missing), (Fixture.directory, .notAFile), (.other, .notAFile),
            (.file(executable: false, worldWritable: false), .notExecutable), (.file(executable: true, worldWritable: true), .replaceable),
        ] {
            probe.entries[path] = entry
            #expect(Self.candidate(path, probe) == FarcastCandidate(path: path, verdict: .refused(reason)), "\(reason)")
        }
        probe = Self.probe([path])
        probe.entries["/Users/op/Downloads"] = .directory(worldWritable: true)
        #expect(Self.candidate(path, probe).verdict == .refused(.inAnOpenDirectory))
        #expect(Self.candidate("\(Fixture.bundlePath)/Contents/Resources/farcast", probe).verdict == .refused(.insideTheApp))
        #expect(Self.candidate("bin/farcast", probe).verdict == .refused(.notCanonical))
        // The configuration directory is not the file's fault.
        #expect(!Self.candidate("", probe).isUsable && Self.candidate("", probe).verdict == .refused(.notSet))
    }

    @Test("two paths to one file are one copy: the first, or the one that may be picked")
    func oneFile() {
        // Homebrew's link, and one of the operator's own beside it.
        var probe = Self.probe([], links: [Self.homebrew: Self.cellar, Self.bin: Self.cellar])
        #expect(Self.found(probe) == [FarcastCandidate(path: Self.homebrew, file: Self.cellar)])
        // The file itself, chosen, is that copy too.
        #expect(Self.found(probe, chosen: [Self.cellar]) == [FarcastCandidate(path: Self.homebrew, file: Self.cellar)])
        // Reached through a directory anyone can write it may not be picked,
        // and by its other path it may.
        probe.entries["/opt/homebrew/bin"] = .directory(worldWritable: true)
        #expect(Self.candidate(Self.homebrew, probe).verdict == .refused(.inAnOpenDirectory))
        #expect(Self.found(probe) == [FarcastCandidate(path: Self.bin, file: Self.cellar)])
        // With neither to pick, the first says why.
        probe.entries["/Users/op/bin"] = .directory(worldWritable: true)
        #expect(Self.found(probe) == [FarcastCandidate(path: Self.homebrew, file: Self.cellar, verdict: .refused(.inAnOpenDirectory))])

        // Two files are two, though they have one name.
        probe = Self.probe([Self.local, Self.bin])
        #expect(Self.found(probe).map(\.path) == [Self.local, Self.bin])
    }

    @Test("what the operator chose comes after the fixed places, and stays in the list though it is gone")
    func chosenLast() {
        let probe = Self.probe([Self.bin, "/Volumes/usb/farcast"])
        let list = Self.found(probe, chosen: ["/Volumes/usb/farcast", "/Volumes/gone/farcast", Self.bin])
        #expect(list == [
            FarcastCandidate(path: Self.bin), FarcastCandidate(path: "/Volumes/usb/farcast"),
            FarcastCandidate(path: "/Volumes/gone/farcast", verdict: .refused(.missing)),
        ])
    }

    // MARK: - The words

    @Test("each verdict on a file is a sentence, and Settings' own words are the same ones")
    func fileWords() {
        #expect(FarcastWords.verdict(.usable) == "Can be used")
        for reason in SettingsProblem.Reason.allCases {
            let words = FarcastWords.verdict(.refused(reason))
            #expect(words.hasPrefix("Cannot be used: ") && words.hasSuffix(".") && !words.contains(": is "), "\(words)")
            #expect(words.contains(SettingsProblem(field: .farcast, reason: reason).message))
        }
        #expect(FarcastWords.verdict(.refused(.notExecutable)) == "Cannot be used: it is not executable by you.")
        #expect(FarcastWords.verdict(.refused(.missing)) == "Cannot be used: nothing is at this path.")
        // Settings says each of its rules apart, but for the two of farcast's
        // that a directory breaks as well.
        #expect(Set(SettingsProblem.Reason.allCases.map(\.words)).count == SettingsProblem.Reason.allCases.count)
    }

    @Test("every farcast that cannot install is told why, each its own way, and how one that can is built")
    func abilityWords() {
        let refused = InstallOffer.Ability.allCases.filter { !$0.canInstall }
        #expect(Set(refused.compactMap(FarcastWords.why)).count == refused.count && refused.count == 4)
        #expect(InstallOffer.Ability.allCases.filter(\.canInstall).allSatisfy { FarcastWords.why($0) == nil })
        // By the release tool, from a clean checkout at this app's commit, as
        // the Apple README's own lines do.
        let how = FarcastWords.howToBuild.joined(separator: " ")
        for words in ["nothing uncommitted", "the commit that this app was built from", "go run ./farsight/cli/cmd/farcast-release build", "farsight/client/apple", "Try again", "Settings"] {
            #expect(how.contains(words), "\(words)")
        }
        #expect(!how.contains("go build"))
    }

    // MARK: - In the wizard

    static let two = [FarcastCandidate(path: homebrew), FarcastCandidate(path: bin, verdict: .refused(.notExecutable))]

    static func offer(_ ability: InstallOffer.Ability) -> InstallReply {
        var offer = R.offer()
        offer.ability = ability
        return .offer(offer)
    }

    @Test("a look again brings a new list and picks nothing, and a file the operator chose joins it")
    func lookAgain() {
        var flow = InstallFlow(timeZone: "", farcast: nil, candidates: Self.two)
        #expect(flow.handle(.offer(FarcastCandidate(path: Self.local))) == nil)
        #expect(flow.candidates.map(\.path) == [Self.homebrew, Self.bin, Self.local] && flow.farcast == nil && !flow.canGoAhead)
        // Chosen or not, one that Settings refuses cannot be picked, until it
        // is mended and looked at again.
        _ = flow.handle(.offer(FarcastCandidate(path: "/tmp/farcast", verdict: .refused(.inAnOpenDirectory))))
        for path in [Self.bin, "/tmp/farcast", "/elsewhere/farcast"] { #expect(flow.handle(.pickFarcast(path)) == nil && flow.farcast == nil, "\(path)") }
        #expect(flow.handle(.lookAgain([FarcastCandidate(path: Self.homebrew), FarcastCandidate(path: Self.bin)])) == nil)
        #expect(flow.candidates.count == 2 && flow.farcast == nil)
        _ = flow.handle(.pickFarcast(Self.bin))
        #expect(flow.farcast == Self.bin && flow.canGoAhead)

        // What is picked stays picked while it is there and may be run, and
        // the failure of the copy that was there is not the next one's.
        #expect(flow.handle(.checkFarcast) == .listing)
        flow.reply(.failed(R.failure(.versionSkew)))
        _ = flow.handle(.lookAgain([FarcastCandidate(path: Self.bin)]))
        #expect(flow.farcast == Self.bin && flow.failure == nil && !flow.isFarcastConfirmed)
        for gone in [[], [FarcastCandidate(path: Self.bin, verdict: .refused(.replaceable))]] {
            var after = flow
            _ = after.handle(.lookAgain(gone))
            #expect(after.farcast == nil && !after.canGoAhead)
        }

        // Once one has answered, the list is no longer asked.
        #expect(flow.handle(.checkFarcast) == .listing)
        flow.reply(.listing(InstallListing()))
        let confirmed = flow
        for action in [InstallAction.lookAgain([]), .offer(FarcastCandidate(path: Self.local))] {
            #expect(flow.handle(action) == nil && flow == confirmed, "\(action)")
        }
    }

    @Test("a farcast that cannot install is refused before anything is asked of the form or any key is made, and still reads what is here", arguments: InstallOffer.Ability.allCases)
    func ability(_ ability: InstallOffer.Ability) {
        let held = InstallListing(instances: [R.instance("cedar", .running, Set(SystemRole.allCases), reader: .granted)], pending: [R.pending("birch", .setupShown)])
        var listed = InstallFlow(timeZone: "Test/East", farcast: R.farcast)
        _ = listed.handle(.look)
        listed.reply(.listing(held))

        // The answer comes on the first screen, or on the form already.
        for goesAhead in [false, true] {
            var flow = listed
            #expect(flow.handle(.startNew) == .offer)
            if goesAhead { _ = flow.handle(.goAhead) }
            flow.reply(Self.offer(ability))
            #expect(flow.cannotInstall == (ability.canInstall ? nil : ability))
            guard !ability.canInstall else {
                #expect(flow.screen == (goesAhead ? .basics : .before))
                continue
            }
            #expect(flow.screen == .before && !flow.canGoAhead && flow.failure == nil)
            flow.draft.cloud = .google
            flow.draft.cost = .amount(20_000)
            #expect(flow.draft.inputs(in: R.regions) != nil, "the form lacks something, which would hold it up by itself")
            let refused = flow
            #expect(flow.handle(.goAhead) == nil && flow == refused)

            // Asked once more, for another farcast put at that path.
            #expect(flow.handle(.tryAgain) == .offer)
            #expect(!flow.canGoAhead && flow.handle(.goAhead) == nil)
            flow.reply(Self.offer(.carried))
            #expect(flow.cannotInstall == nil && flow.draft.cloud == .google)
            _ = flow.handle(.goAhead)
            #expect(flow.screen == .basics)
            if case .check = flow.handle(.goAhead) {} else { Issue.record("the form is not checked") }

            // What this Mac holds is there as before. What was made is gone on
            // with, and removed, and a pending install is removed too.
            flow = refused
            #expect(flow.handle(.home) == .listing)
            flow.reply(.listing(held))
            #expect(flow.isFarcastConfirmed && flow.farcast == R.farcast && flow.cannotInstall == nil)
            for (action, run) in [
                (InstallAction.goOn("cedar"), InstallCommand.storage("cedar")), (.release("cedar"), .plan(.release(deletesData: false), name: "cedar")),
                (.remove("birch"), .plan(.abandon, name: "birch")),
            ] {
                var on = flow
                #expect(on.handle(action) == run && on.cannotInstall == nil, "\(action)")
            }
            // But this farcast cannot finish it, which it has said before.
            #expect(flow.handle(.goOn("birch")) == nil)
            #expect(flow.screen == .before && flow.cannotInstall == ability && flow.askedFor == "birch" && flow.name == nil)
        }
    }

    @Test("a pending install is gone on with only once this farcast has said that it can install, whichever step is next", arguments: [
        (PendingState.setupShown, InstallCommand.show("birch"), InstallScreen.google),
        (.coordinatesReceived, .verify(name: "birch", line: nil), .checking), (.verified, .plan(.install, name: "birch"), .cost),
    ])
    func goesOnOnceItCan(_ state: PendingState, _ run: InstallCommand, _ screen: InstallScreen) {
        var listed = InstallFlow(timeZone: "Test/East", farcast: R.farcast)
        _ = listed.handle(.look)
        listed.reply(.listing(InstallListing(pending: [R.pending("birch", state), R.pending("cedar", .setupShown)])))

        var flow = listed
        #expect(flow.handle(.goOn("birch")) == .offer)
        #expect(flow.screen == .start && flow.askedFor == "birch" && flow.name == nil && !flow.canGoAhead)
        let asking = flow
        #expect(flow.handle(.goOn("birch")) == nil && flow == asking, "a second press asks nothing more")
        // Another one meanwhile, or anything else, is what is done instead.
        var other = asking
        #expect(other.handle(.goOn("cedar")) == .offer && other.askedFor == "cedar")
        other = asking
        #expect(other.handle(.remove("birch")) == .plan(.abandon, name: "birch") && other.askedFor == nil)
        #expect(other.receive(Self.offer(.carried), to: .offer) == nil && other.screen == .abandon)

        #expect(flow.reply(Self.offer(.carried)) == run)
        #expect(flow.screen == screen && flow.name == "birch" && flow.askedFor == nil)
        #expect(flow.offer == nil && flow.draft == InstallDraft(), "the form of a new install came along")
        // It is known from here on.
        flow.answer(run)
        _ = flow.handle(.home)
        flow.reply(.listing(InstallListing(pending: [R.pending("birch", state)])))
        #expect(flow.handle(.goOn("birch")) == run)

        // It cannot: that is said before anything is shown to paste, and
        // another farcast at that path is asked once more.
        flow = asking
        #expect(flow.reply(Self.offer(.noSource)) == nil)
        #expect(flow.screen == .before && flow.cannotInstall == .noSource && flow.askedFor == "birch" && flow.offer == nil)
        #expect(!flow.canGoAhead && flow.handle(.goAhead) == nil)
        var left = flow
        #expect(left.handle(.back) == .listing && left.screen == .start && left.askedFor == nil && left.cannotInstall == nil)
        #expect(flow.handle(.tryAgain) == .offer && flow.cannotInstall == .noSource)
        // No answer leaves it as it was, for this install still.
        flow.reply(.failed(R.failure(.timeout)))
        #expect(flow.screen == .before && flow.askedFor == "birch" && flow.failure?.kind == .timeout)
        #expect(flow.handle(.tryAgain) == .offer)
        #expect(flow.reply(Self.offer(.carried)) == run && flow.screen == screen && flow.askedFor == nil)

        // It did not say: that stands on the first screen, and the list is
        // looked at again.
        flow = asking
        #expect(flow.reply(.failed(R.failure(.timeout))) == nil)
        #expect(flow.screen == .start && flow.failure?.kind == .timeout && flow.askedFor == nil && flow.handle(.tryAgain) == .listing)
    }

    @Test("what may bill is gone on with whatever this farcast can make: farcast's own plan says what it cannot")
    func finishesAtOnce() {
        for instance in [R.instance("birch", .provisioning), R.instance("birch", .error), R.instance("birch", .running, [.boundary])] {
            var flow = InstallFlow(timeZone: "", farcast: R.farcast)
            _ = flow.handle(.look)
            flow.reply(.listing(InstallListing(instances: [instance])))
            #expect(flow.handle(.goOn("birch")) == .plan(.install, name: "birch"), "\(instance.status)")
        }
    }

    /// Two copies that may both be run.
    static let both = [FarcastCandidate(path: homebrew), FarcastCandidate(path: local)]

    @Test("the late answer of one farcast is not taken for another's: one that failed its check is not confirmed by it")
    func listingOfAnother() {
        var flow = InstallFlow(timeZone: "", farcast: nil, candidates: Self.both)
        _ = flow.handle(.pickFarcast(Self.homebrew))
        #expect(flow.handle(.checkFarcast) == .listing)
        let first = flow.farcastTurn
        // The same one picked again, or a list that still has it, is no other.
        #expect(flow.handle(.pickFarcast(Self.homebrew)) == nil && flow.handle(.lookAgain(Self.both)) == nil && flow.farcastTurn == first && flow.running == .listing)
        _ = flow.handle(.pickFarcast(Self.local))
        #expect(flow.handle(.checkFarcast) == .listing)
        let second = flow.farcastTurn
        #expect(second != first)
        // The second one is the first to answer, that it is of another release.
        #expect(flow.receive(.failed(R.failure(.versionSkew)), to: .listing, turn: second) == nil)
        #expect(!flow.isFarcastConfirmed && flow.failure?.kind == .versionSkew && flow.running == nil, "its own answer was not heard")
        let refused = flow
        #expect(flow.receive(.listing(InstallListing()), to: .listing, turn: first) == nil && flow == refused)

        // Nor is a line of the first one's, while the second one is at work.
        _ = flow.handle(.checkFarcast)
        let asked = flow
        flow.progress(.began(.planCheck), of: .listing, turn: first)
        #expect(flow == asked)
        #expect(flow.receive(.listing(InstallListing()), to: .listing, turn: second) == nil && flow.isFarcastConfirmed && flow.farcast == Self.local)
    }

    @Test("what one farcast can make is not taken for what another can: no key is made with one that cannot install")
    func offerOfAnother() {
        var flow = InstallFlow(timeZone: "Test/East", farcast: Self.homebrew)
        let first = flow.farcastTurn
        _ = flow.handle(.look)
        flow.reply(.listing(InstallListing()))
        _ = flow.handle(.startNew)
        flow.reply(Self.offer(.noSource))
        // Another was put in its place, and is asked. It takes long, so they
        // pick the other copy.
        #expect(flow.handle(.tryAgain) == .offer)
        #expect(flow.handle(.lookAgain(Self.both)) == nil && flow.farcast == nil && flow.cannotInstall == nil)
        _ = flow.handle(.pickFarcast(Self.local))
        _ = flow.handle(.checkFarcast)
        flow.reply(.listing(InstallListing()))
        #expect(flow.handle(.startNew) == .offer && flow.cannotInstall == nil, "it is taken for the one before")
        #expect(flow.receive(Self.offer(.notRelease), to: .offer, turn: flow.farcastTurn) == nil)
        #expect(flow.receive(Self.offer(.carried), to: .offer, turn: first) == nil)
        #expect(flow.farcast == Self.local && flow.cannotInstall == .notRelease && !flow.canGoAhead && flow.screen == .before)
    }

    @Test("in place of one that cannot install the operator picks another, which has to answer first")
    func anotherInstead() {
        var refused = InstallFlow(timeZone: "", farcast: R.farcast)
        _ = refused.handle(.look)
        refused.reply(.listing(InstallListing()))
        _ = refused.handle(.startNew)
        refused.reply(Self.offer(.noSource))
        for (action, list) in [
            (InstallAction.lookAgain(Self.two), Self.two), (.offer(FarcastCandidate(path: Self.local)), [FarcastCandidate(path: Self.local)]),
        ] {
            var flow = refused
            #expect(flow.handle(action) == nil)
            #expect(flow.screen == .start && flow.candidates == list && flow.farcast == nil && !flow.isFarcastConfirmed)
            #expect(flow.offer == nil && flow.listing == nil, "what the other one said is still here")
            #expect(flow.handle(.startNew) == nil && flow.handle(.goAhead) == nil)
            _ = flow.handle(.pickFarcast(list[0].path))
            #expect(flow.handle(.goAhead) == .listing)
        }
        // While it is asked once more, nothing takes its place.
        #expect(refused.handle(.tryAgain) == .offer)
        refused.reply(Self.offer(.carried))
        #expect(refused.handle(.lookAgain(Self.two)) == nil && refused.screen == .before && refused.farcast == R.farcast)
    }
}
