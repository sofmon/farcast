import Testing
@testable import FarSightCore

/// The wizard's form (docs/design/install-wizard-design.md §4 S2): what it
/// takes, and what it still asks for.
@Suite("The install form")
struct InstallDraftTests {
    typealias R = InstallReplies

    @Test("dollars as typed, in cents", arguments: [
        ("150", 15_000), ("149.50", 14_950), ("149.5", 14_950), ("1.05", 105), ("0.01", 1), ("007", 700),
        ("$150", 15_000), (" $ 150 ", 15_000), ("150\n", 15_000), ("1000000000", World.maxCents),
    ])
    func money(_ text: String, _ cents: Int) {
        var draft = InstallDraft()
        draft.cost = .other(text)
        #expect(draft.costLimitCents == cents)
    }

    @Test("anything else is no limit, and is never read as another amount", arguments: [
        "", " ", "$", "0", "0.00", "-5", "+5", "1,000", "149,50", "1.000.000", "150.", ".50", "1.005", "1e3", "150 USD", "$$5",
        "inf", "nan", "0x10", "1 000", "\u{FF11}\u{FF15}\u{FF10}", "\u{0661}\u{0662}", "1000000000.01", "99999999999999999999",
    ])
    func noMoney(_ text: String) {
        var draft = InstallDraft()
        draft.cost = .other(text)
        #expect(draft.costLimitCents == nil)
    }

    @Test("no limit is chosen until the operator chooses one")
    func noDefault() {
        var draft = InstallDraft()
        #expect(draft.cost == .notChosen && draft.costLimitCents == nil)
        draft.cost = .amount(20_000)
        #expect(draft.costLimitCents == 20_000)
    }

    @Test("a name is what farcast takes as one, no more and no less", arguments: [
        ("amber-birch", nil), ("a", nil), ("a1", nil), ("farcast", nil), ("farcasts-own", nil), (String(repeating: "a", count: 32), nil),
        ("", .empty), ("farcast-", .reservedPrefix), ("farcast-birch", .reservedPrefix),
        (String(repeating: "a", count: 33), .shape), ("Birch", .shape), ("1birch", .shape), ("-birch", .shape), ("birch-", .shape),
        ("amber birch", .shape), (" birch", .shape), ("birch\n", .shape), ("b\u{00FC}che", .shape), ("birch.one", .shape),
    ] as [(String, InstallDraft.NameProblem?)])
    func names(_ name: String, _ problem: InstallDraft.NameProblem?) {
        var draft = InstallDraft()
        draft.name = name
        #expect(draft.nameProblem == problem)
        #expect(InstanceName.isReadable(name) == (problem == nil))
    }

    @Test("a pasted project is its ID, and the two usual mistakes are told apart", arguments: [
        ("made-up-birch", nil), ("  made-up-birch\n", nil), ("", .empty), (" \n", .empty),
        ("123456789012", .number), (" 123456789012 ", .number),
        ("Made Up Birch", .displayName), ("made up birch", .displayName), ("Made-up-birch", .displayName),
        ("birch", .shape), ("made_up_birch", .shape), ("projects/made-up-birch", .shape), ("\u{0661}\u{0662}\u{0663}\u{0664}\u{0665}\u{0666}", .shape),
        (String(repeating: "a", count: 31), .shape),
    ] as [(String, InstallDraft.ProjectProblem?)])
    func projects(_ text: String, _ problem: InstallDraft.ProjectProblem?) {
        var draft = InstallDraft()
        #expect(draft.projectProblem == nil, "a new project needs nothing said")
        draft.project = .existing(text)
        #expect(draft.projectProblem == problem)
    }

    @Test("what is missing is named in the order the form asks for it, each until it is said")
    func needs() {
        var draft = InstallDraft()
        draft.project = .existing("")
        #expect(draft.needs(in: R.regions) == [.cloud, .region, .name, .project, .cost])
        draft.cloud = .google
        #expect(draft.needs(in: R.regions) == [.region, .name, .project, .cost])
        draft.pick("south-one1")
        #expect(draft.needs(in: R.regions) == [.acknowledgement, .name, .project, .cost])
        #expect(draft.inputs(in: R.regions) == nil)
        draft.restrictedAcknowledged = true
        draft.name = "birch"
        draft.project = .existing(" made-up-birch ")
        draft.cost = .other("149.50")
        #expect(draft.needs(in: R.regions).isEmpty)
        #expect(draft.inputs(in: R.regions) == InstallInputs(cloud: .google, name: "birch", project: .existing("made-up-birch"), region: "south-one1", costLimitCents: 14_950))
        // A region the catalogue does not hold is none.
        draft.pick("north-nine9")
        #expect(draft.needs(in: R.regions) == [.region])
    }

    @Test("a form whole but for its cloud is none: with none said, or one FarCast cannot be installed on", arguments: [nil, .amazon, .microsoft] as [CloudProvider?])
    func clouds(_ cloud: CloudProvider?) {
        var draft = InstallDraft()
        draft.name = "birch"
        draft.cost = .amount(20_000)
        draft.pick("north-one1")
        draft.cloud = cloud
        #expect(draft.needs(in: R.regions) == [.cloud] && draft.inputs(in: R.regions) == nil)
        draft.cloud = .google
        #expect(draft.inputs(in: R.regions)?.cloud == .google)
        #expect(CloudProvider.allCases.filter(\.isReady) == [.google])
    }

    @Test("an acknowledgement does not follow the selection, back again included")
    func acknowledgement() {
        var draft = InstallDraft()
        draft.pick("south-one1")
        draft.restrictedAcknowledged = true
        draft.pick("south-one1")
        #expect(draft.restrictedAcknowledged)
        draft.pick("north-one1")
        draft.pick("south-one1")
        #expect(!draft.restrictedAcknowledged && draft.regionReason == .picked)
    }
}
