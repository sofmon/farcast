import Foundation
import Testing
@testable import FarSightCore

/// What becomes of a confirm's answer that the app could not read. A release's
/// result holds the only text that takes the setup out, so what came of it
/// stays with the wizard until the operator has it.
@Suite("An answer that could not be read")
struct UnreadAnswerTests {
    typealias R = InstallReplies

    static func unread(_ text: String?, _ kind: InstallFailure.Kind = .answerUnread) -> InstallReply {
        .failed(InstallFailure(kind: kind, message: "farcast's words", answer: text.flatMap { UnreadAnswer(Data($0.utf8)) }))
    }

    @Test("it is nil where nothing was printed, and shows itself to nobody who prints it")
    func answer() throws {
        for nothing in ["", "\n", " \t\n"] { #expect(UnreadAnswer(Data(nothing.utf8)) == nil) }
        let answer = try #require(UnreadAnswer(Data("{ the block".utf8)))
        #expect(answer.text == "{ the block")
        var flow = InstallFlow.releasing()
        flow.reply(Self.unread("{ the block"))
        for value in [answer, InstallFailure(kind: .answerUnread, message: "m", answer: answer), flow] as [Any] {
            var dumped = ""
            dump(value, to: &dumped)
            for text in ["\(value)", String(reflecting: value), dumped] { #expect(!text.contains("the block")) }
        }
    }

    @Test("a release that is done keeps what farcast printed of it, until the wizard leaves")
    func kept() {
        var flow = InstallFlow.releasing()
        #expect(flow.reply(Self.unread("half")) == .listing)
        #expect(flow.unreadAnswer?.text == "half" && flow.isLooking)
        flow.reply(.listing(InstallListing()))
        #expect(flow.screen == .removed(.release(deletesData: false)) && flow.unreadAnswer?.text == "half")
        #expect(flow.lastTeardown == .hashOnly(sha256: "teardown-birch"), "it is not taken for a text to paste")
        #expect(flow.handle(.home) == .listing && flow.unreadAnswer == nil)
    }

    @Test("it outlives another try, one that brings nothing among them, and goes with a whole answer")
    func anotherTry() {
        func again(_ flow: inout InstallFlow, _ reply: InstallReply) {
            flow.reply(.listing(InstallListing(instances: [R.instance("birch", .deleting)])))
            flow.reply(.plan(R.plan(.release(deletesData: false), "birch", digest: "digest-2")))
            #expect(flow.unreadAnswer?.text == "half")
            flow.retypedName = "birch"
            #expect(flow.handle(.confirm) != nil && flow.unreadAnswer?.text == "half" && flow.failure == nil)
            flow.reply(reply)
        }
        for (reply, left) in [(Self.unread(nil, .internal), "half"), (Self.unread("more"), "more"), (.released(R.released("birch")), nil)] {
            var flow = InstallFlow.releasing()
            flow.reply(Self.unread("half"))
            again(&flow, reply)
            #expect(flow.unreadAnswer?.text == left, "\(String(describing: left))")
        }
    }

    @Test("the page of a release has it from the moment it came, whatever the look finds or does not, until farcast lists a FarCast that no release has touched")
    func offered() {
        var came = InstallFlow.releasing()
        #expect(came.reply(Self.unread("half")) == .listing)
        #expect(came.offeredAnswer?.text == "half" && came.onlyCopy == OnlyCopy("half", isUnread: true), "it waits for no look")
        // What farcast lists as untouched the release did nothing to, and the
        // next one prints the text.
        for (instance, offered) in [(R.instance("birch", .running), nil), (R.instance("birch", .deleting), "half")] as [(InstanceListing, String?)] {
            var seen = came
            #expect(seen.reply(.listing(InstallListing(instances: [instance]))) == .plan(.release(deletesData: false), name: "birch"))
            #expect(seen.screen == .release && seen.offeredAnswer?.text == offered && seen.onlyCopy == offered.map { OnlyCopy($0, isUnread: true) }, "\(instance.status)")
        }
        // Nobody could look, so it may be done, and this may be the only text.
        var blind = came
        #expect(blind.reply(.failed(R.failure(.timeout))) == nil)
        #expect(blind.screen == .release && blind.standing == nil && blind.offeredAnswer?.text == "half" && blind.onlyCopy == OnlyCopy("half", isUnread: true))
        // Nor do another try and another yes take it away: that yes may be
        // refused at once, and only then does a look find it gone.
        #expect(blind.handle(.tryAgain) == .plan(.release(deletesData: false), name: "birch") && blind.offeredAnswer?.text == "half")
        blind.reply(.plan(R.plan(.release(deletesData: false), "birch", digest: "digest-2")))
        blind.retypedName = "birch"
        #expect(blind.offeredAnswer?.text == "half" && blind.handle(.confirm) != nil && blind.onlyCopy == OnlyCopy(nil, isComing: true))
        blind.reply(.failed(R.failure(.planChanged)))
        #expect(blind.offeredAnswer?.text == "half" && blind.onlyCopy == OnlyCopy("half", isUnread: true))
        blind.reply(.listing(InstallListing()))
        #expect(blind.screen == .removed(.release(deletesData: false)) && blind.offeredAnswer?.text == "half" && blind.onlyCopy == OnlyCopy("half", isUnread: true))
    }

    @Test("an abandon keeps it too, but not where farcast says that an instance has the setup now")
    func abandon() {
        for (kind, left) in [(InstallFailure.Kind.answerUnread, "half"), (.internal, "half"), (.installState, nil), (.nameTaken, nil)] as [(InstallFailure.Kind, String?)] {
            var flow = InstallFlow.abandon()
            _ = flow.handle(.confirm)
            flow.reply(Self.unread("half", kind))
            #expect(flow.unreadAnswer?.text == left, "\(kind)")
            // It is the listing's to say as well, whatever the run said.
            flow.reply(.listing(InstallListing(instances: [R.instance("birch", .running)])))
            #expect(flow.unreadAnswer == nil && flow.lastTeardown == nil, "\(kind)")
        }
        var done = InstallFlow.abandon()
        _ = done.handle(.confirm)
        done.reply(Self.unread("half"))
        done.reply(.listing(InstallListing()))
        #expect(done.screen == .removed(.abandon) && done.unreadAnswer?.text == "half" && done.lastTeardown == R.block("birch"))
        // It is there still: once it is removed after all, that word counts.
        var again = InstallFlow.abandon()
        _ = again.handle(.confirm)
        again.reply(Self.unread("half"))
        again.reply(.listing(InstallListing(pending: [R.pending("birch", .setupShown)])))
        #expect(again.handle(.tryAgain) == .plan(.abandon, name: "birch"))
        again.reply(.plan(R.plan(.abandon, "birch", digest: "digest-2")))
        #expect(again.unreadAnswer?.text == "half" && again.handle(.confirm) != nil)
        again.reply(.abandoned(AbandonDocument(name: "birch", teardown: R.block("birch"))))
        #expect(again.screen == .removed(.abandon) && again.unreadAnswer == nil)
    }

    @Test("an install's is with its failure alone: farcast says how it stands again")
    func install() {
        var flow = InstallFlow.creating()
        flow.reply(Self.unread("half"))
        #expect(flow.failure?.answer?.text == "half" && flow.unreadAnswer == nil)
    }

    @Test("from farcast to the wizard: a release whose answer was cut is found done, and what came of it is there to be copied")
    func throughTheOperator() async throws {
        let farcast = try CLIOperatorTests.Farcast(instances: "instances/certificate.json")
        var flow = InstallFlow(timeZone: "Europe/Amsterdam", farcast: Fixture.settings.farcast)
        func run(_ command: InstallCommand?) async {
            var next = command
            while let command = next { next = flow.receive(await farcast.run(command), to: command) }
        }
        await run(flow.handle(.look))
        await run(flow.handle(.release("atlas")))
        #expect(flow.screen == .release && flow.isPlanOpen)
        flow.retypedName = "atlas"
        let asked = flow.handle(.confirm), confirm = try #require(asked)
        let whole = try Vectors.data("install/release_result.json"), half = whole.prefix(whole.count / 2)
        try farcast.answer(confirm, .result(ExecutionResult(outcome: .exited(0), stdout: half, isOutputCut: true)))
        // By the time it is looked at, farcast has forgotten the instance.
        let answer = await farcast.run(confirm)
        try farcast.lists("instances/empty.json")
        await run(flow.receive(answer, to: confirm))
        #expect(flow.screen == .removed(.release(deletesData: false)) && flow.failure?.kind == .answerUnread)
        #expect(flow.unreadAnswer?.text == String(decoding: half, as: UTF8.self))
    }
}
