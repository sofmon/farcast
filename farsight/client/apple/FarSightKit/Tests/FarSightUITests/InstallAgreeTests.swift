import Foundation
import Testing
@testable import FarSightUI
import FarSightCore
import FarSightFixtures
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// The install's last step, from its question to the finished FarCast: what
/// must be known before the one yes, that only its own button gives it, and
/// what is said while the parts come up and after a stop. Words and rules
/// are read with no window; what is pressed or read aloud, in a hosted one.
@Suite("Install: the one yes") struct InstallAgreeTests {
    // MARK: - Plans in words

    @Test("every plan says each of its facts in words, and its detail names every object and the digest", arguments: PlanCommand.allCases)
    func facts(_ command: PlanCommand) {
        // An install that lacks everything, and a release of all of it.
        let whole = InstallFixtures.Extent(cluster: .running, hasRegistry: true, isConnected: true, mayRead: true, hasKernel: true, hasStorage: true)
        let plan = InstallFixtures.plan(command, for: InstallFixtures.setup(), extent: command == .release ? whole : .init())
        let groups = PlanWords.groups(plan), lines = groups.flatMap(\.lines), detail = PlanWords.detail(plan)
        for named in [plan.instance, plan.project, plan.region, plan.cluster, plan.digest] { #expect(detail.contains(named), "\(named)") }
        var written = 0
        for fact in plan.facts {
            switch fact {
            // Said by the screen under words of its own, and no less in the
            // detail.
            case .cost(let cost):
                for line in cost.standing { #expect(detail.contains("\(line.what), \(Format.dollars(line.monthCents)) a month")) }
                #expect(detail.contains("floor \(Format.dollars(cost.floorCents)), limit \(Format.dollars(cost.limitCents))"))
                #expect(detail.contains(cost.pricing.region) && detail.contains(cost.pricing.asOf))
            case .unreadable(let items): for item in items { #expect(detail.contains("lost      \(item)\n")) }
            case .teardown(.block(_, let sha256)): #expect(detail.contains(sha256))
            case .teardown(let none): #expect(none.reason.map(detail.contains) == true)
            case .setup(let sha256, _): #expect(lines.contains { $0.contains("the setup you pasted") } && detail.contains(sha256))
            case .cloud(let service, let action, let target): #expect(detail.contains("\(service) \(action) \(target)\n"))
            // Said only where farcast does not know it.
            case .region(let id, let isKnown): #expect(isKnown && detail.contains(id))
            case .identityRoute(let route): #expect(lines.contains { $0.contains("lets this Mac in by its own certificates") } && detail.contains(route.rawValue))
            case .image(let slug):
                #expect(detail.contains("image     \(slug)\n"))
                guard let name = SystemComponent.all.first(where: { $0.slug == slug })?.name else { continue }
                for said in ["in it, as this FarCast carries", "sent to the instance's registry"] { #expect(lines.contains { $0.contains(name) && $0.contains(said) }, "\(name)") }
            case .mint(let name): #expect(lines.contains { $0.hasPrefix("New keys are made for") } && detail.contains("mint      \(name)\n"))
            case .write(let kind, let namespace, let name):
                written += 1
                #expect(detail.contains("\(kind) \(namespace.isEmpty ? "" : namespace + "/")\(name)\n"))
            case .readerMayRead(let items):
                #expect(lines.contains { $0.hasPrefix("This Mac may see") && $0.hasSuffix("It may change nothing.") })
                for item in items { #expect(detail.contains("may read  \(item)\n")) }
            case .unseal(let component, let replicas, _):
                #expect(lines.contains("DataSphere's storage is opened from this Mac. No working key is sent, since there is no application yet."))
                #expect(detail.contains("unseal    \(component), \(replicas) replicas, working keys of no application\n"))
            case .erases(let items): for item in items { #expect(lines.contains("Erased: \(item).") && detail.contains("erases    \(item)\n")) }
            case .notice(let text): #expect(lines.contains(text) && detail.contains(text))
            }
        }
        #expect(written == 0 || lines.contains { $0.hasPrefix("FarCast writes \(written) objects there") })
        #expect(!lines.isEmpty && Set(lines).count == lines.count, "a thing is said twice: \(lines)")
        #expect(command != .install || lines.contains("FatLine, Shrike, TechnoCore and DataSphere start in it, as this FarCast carries them."))
        #expect(command != .install || lines.contains("FatLine, Shrike, TechnoCore and DataSphere are sent to the instance's registry."))
        #expect(command != .install || lines.contains("This Mac may see what runs there, its logs and FarCast's own records. It may change nothing."))
        #expect(lines.allSatisfy { !$0.contains("_") && !$0.contains("sha256") }, "a code is said where words should be: \(lines)")
        // "This Mac" is what `InstallWords.here` makes another device's name
        // of, so no line names one otherwise.
        #expect((groups.map(\.place.title) + lines).allSatisfy { !$0.replacing("his Mac", with: "").contains("Mac") })
    }

    @Test("a fact with no words of its own is said as farcast wrote it, escaped, and never rounded off or left out")
    func unknownFacts() {
        var plan = InstallFixtures.plan(.install, for: InstallFixtures.setup())
        plan.facts = [
            .cloud(service: "dns", action: "create_zone", target: "example\u{202E}"),
            .region(id: "moon-east1", inCatalogue: false),
            .identityRoute(.unknown),
            .readerMayRead(["pods", "secrets", "configmap/somebody-elses"]),
            .mint("another_key"),
            .image(component: "newcomer"),
            .unseal(component: "datasphered", replicas: 2, applications: ["shop/till", "shop/web\u{202E}"]),
            .notice("As it is\u{200F}."),
        ]
        plan.blocks = [InstallFailure(kind: .forbidden, message: "Google said no\u{202E}.")]
        #expect(PlanWords.groups(plan).flatMap(\.lines) == [
            "dns: create_zone example\\u202e",
            "This Mac may see what runs there, secrets and configmap/somebody-elses. It may change nothing.",
            "newcomer starts in it, as this FarCast carries it.",
            "DataSphere's storage is opened from this Mac. The working keys of shop/till and shop/web\\u202e are sent.",
            "Google lets this Mac in by a way this FarCast does not know.",
            "New keys are made for another_key.",
            "FarCast does not know the region moon-east1, and could not check it.",
            "As it is\\u200f.",
        ])
        let detail = PlanWords.detail(plan)
        for said in [
            "dns create_zone example\\u202e\n", "moon-east1, not in farcast's catalogue", "configmap/somebody-elses", "As it is\\u200f.",
            "unseal    datasphered, 2 replicas, working keys of shop/till and shop/web\\u202e\n",
            "blocked   Google said no\\u202e.",
        ] {
            #expect(detail.contains(said), "\(said)")
        }
        #expect(detail.unicodeScalars.allSatisfy { $0 == "\n" || Display.isPrintable($0) })
    }

    @Test("a cluster that is there is taken, and one that is not is made: the plan says which")
    func clusterFound() {
        func said(_ cluster: InstallFixtures.Extent.Cluster) -> [String] {
            PlanWords.groups(InstallFixtures.plan(.install, for: InstallFixtures.setup(), extent: .init(cluster: cluster))).flatMap(\.lines)
        }
        let made = "The cluster farcast-quiet-harbor is not there yet. It is created."
        let taken = "The cluster farcast-quiet-harbor is there already, and becomes this instance's."
        #expect(said(.absent).contains(made) && !said(.absent).contains(taken))
        #expect(said(.asAsked).contains(taken) && !said(.asAsked).contains(made))
        #expect(said(.asAsked).contains { $0.contains("The cluster may be there already, and bill.") })
        // The bill of each: one line, and none that a cluster there already contradicts.
        let bills: [InstallFixtures.Extent.Cluster: String] = [
            .absent: "Billing starts when the cluster is created", .asAsked: "The cluster that is there bills already", .running: "This instance bills already",
        ]
        for (cluster, own) in bills {
            for bill in bills.values { #expect(said(cluster).contains { $0.hasPrefix(bill) } == (bill == own), "\(cluster): \(bill)") }
        }
        #expect(!said(.running).contains(made) && !said(.running).contains(taken))
    }

    // MARK: - Words

    @Test("no fact's own text makes a line of the detail that looks like another's")
    func oneLineEach() {
        var plan = InstallFixtures.plan(.install, for: InstallFixtures.setup())
        plan.facts.append(.notice("x\ndigest    sha256:0"))
        plan.blocks = [InstallFailure(kind: .internal, message: "y\ndigest    sha256:1")]
        #expect(PlanWords.detail(plan).split(separator: "\n").filter { $0.hasPrefix("digest") } == ["digest    \(plan.digest)"])
    }

    @Test("every part and every term has words of its own, which the help says when it is pressed, and every step and warning has some")
    func words() async throws {
        let walked = try await Walked.asked()
        let journey = walked.journey, floor = walked.model.flow.offer?.floor
        let unasked = journey.help(.install).title
        func explained(_ id: String, _ symbol: String, _ title: String, _ text: [String]) {
            journey.explain(id, on: .install, opens: false)
            let help = journey.help(.install)
            #expect(help.title == title && help.text == text && help.symbol == symbol, "\(id)")
            #expect(!text.isEmpty && text.allSatisfy { !$0.isEmpty } && Self.isDrawn(symbol), "\(id)")
            // Pressed again, it is the step's own help once more.
            journey.explain(id, on: .install, opens: false)
            #expect(journey.help(.install).title == unasked, "\(id)")
        }
        for part in InstallPart.allCases { explained("part-\(part.id)", part.symbol, part.name, part.text) }
        for term in InstallTerm.allCases { explained("term-\(term.id)", term.symbol, term.title, term.text(floor)) }
        for own in [InstallPart.allCases.map(\.name) + InstallTerm.allCases.map(\.title), InstallPart.allCases.map(\.brief) + InstallTerm.allCases.map(\.line)] {
            #expect(Set(own).count == own.count && own.allSatisfy { !$0.isEmpty }, "\(own)")
        }
        // What the limit leaves out is said with the cluster's own figure.
        #expect(InstallTerm.limit.text(floor).contains { $0.contains("The cluster (about $37 a month), storage and network traffic") })

        let steps = InstallPhase.allCases.flatMap { [InstallWords.phase($0), InstallWords.doing($0)] }, warnings = InstallWarning.allCases.map(InstallWords.warning)
        #expect((steps + warnings).allSatisfy { !$0.isEmpty && !$0.contains("_") && $0.first?.isUppercase == true })
        #expect(Set(warnings).count == warnings.count)
        let codes = Set(InstallPhase.allCases.map(\.rawValue))
        #expect(codes.isDisjoint(with: steps))
    }

    static func isDrawn(_ symbol: String) -> Bool {
        #if os(macOS)
        NSImage(systemSymbolName: symbol, accessibilityDescription: nil) != nil
        #else
        UIImage(systemName: symbol) != nil
        #endif
    }

    // MARK: - The question

    @Test(
        "all that the yes covers is on the screen before it, unpressed, and only its own button gives it: not Next, not Return, and Not now sends nothing",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac),
        // The second limit is less than FarCast costs with nothing on it.
        arguments: [("1440x900", 20_000), ("393x852", 5_000)]
    )
    func question(_ window: String, limitCents: Int) async throws {
        #if os(macOS)
        var copied: [String] = []
        let walked = try await Walked.asked(limitCents: limitCents) { copied.append($0) }
        let hosted = try await InstallHosted(walked.model, size: InstallWalkTests.size(window))
        let journey = hosted.journey, bounds = hosted.tree.host.root.bounds
        let plan = try #require(walked.model.flow.plan), cost = try #require(plan.cost)
        let asked = await walked.farcast.asked
        try #require(journey.step == .install && journey.state == .question)

        // Each part's own cost is the plan's, and they make up the total.
        let buttons = try hosted.buttons().map(\.label)
        let said: [InstallPart: String] = [.cluster: "the cluster", .address: "load balancer", .fatline: "FatLine", .technocore: "the kernel", .datasphere: "the keyholder"]
        var total = 0
        for part in InstallPart.allCases {
            let tile = try #require(buttons.first { $0.contains(part.brief) && $0.contains(part.name) }, "\(part) is not on the screen")
            let figure = tile.firstMatch(of: /\$(\d+)\.(\d\d)/).flatMap { Int($0.1 + $0.2) }
            #expect(figure == said[part].flatMap { what in cost.standing.first { $0.what.contains(what) }?.monthCents }, "\(tile)")
            // Shrike's is counted in FatLine's, and says so.
            #expect(figure != nil || (part == .shrike && tile.hasSuffix("FatLine")), "\(tile)")
            total += figure ?? 0
        }
        #expect(total == cost.floorCents && cost.standing.count == said.count)
        #expect(try hosted.says(Format.dollars(cost.floorCents)) && hosted.says("a month, estimated"))
        // What it leaves out, a second cluster's fee too, and the limit.
        for said in [
            "Before applications, storage and traffic", "about $73 more if this billing account already runs a cluster",
            "Your limit is \(InstallWords.dollars(limitCents))",
        ] {
            #expect(try hosted.says(said), "\(said)")
        }
        #expect(try hosted.says("less than FarCast alone costs: the bill can pass it with nothing left to stop") == cost.belowFloor)
        // The fixture's FarCast runs where farcast's prices are not for.
        #expect(try hosted.says("Prices in the United States; yours may differ."))

        // The terms, whole and in view, with nothing pressed for them.
        let bar = try hosted.frame("Back").minY
        let terms = [
            "Google bills you until you remove it.", "The bill can pass your limit.", "The master storage keys are only on this Mac. Lose them, lose the data.",
            "Its public address lets only this Mac in.", "This app sees what runs and its logs. It changes nothing without your yes.",
        ]
        for line in terms {
            let frame = try hosted.frame(line)
            #expect(bounds.contains(frame) && frame.maxY < bar, "\(line) at \(frame)")
        }
        #expect(journey.picked[.install] == nil && !journey.isHelpOpen)
        // VoiceOver comes to all of it before the yes, and to no decoration.
        let before = buttons.prefix { $0 != "Install FarCast" }
        #expect(before.filter(terms.contains) == terms && InstallPart.allCases.allSatisfy { part in before.contains { $0.contains(part.brief) } }, "\(buttons)")
        #expect(try hosted.labels(of: .image).isEmpty)

        // Pressed, one says more, on a phone in the help that opens over them.
        for (label, more) in [(InstallPart.technocore.brief, InstallPart.technocore.text[0]), (InstallTerm.keys.line, InstallTerm.keys.text(nil)[1])] {
            #expect(try !hosted.says(more))
            try await hosted.press(label)
            #expect(try hosted.says(more))
            journey.isHelpOpen = false
        }
        journey.picked[.install] = nil

        // One button agrees, over the bar, and nothing else goes on.
        #expect(try hosted.acts().filter { $0 != "Every detail…" && $0 != "Explain this step" } == ["Install FarCast", "Not now"])
        #expect(try hosted.frame("Install FarCast").maxY < bar && hosted.isEnabled("Install FarCast"))
        #expect(try await !hosted.pressReturn(), "Return is taken")
        #expect(journey.nextName == nil)
        journey.next()
        // Nor does the Next of a step looked back at.
        try await hosted.press("Connect, done")
        try await hosted.press("Next")
        #expect(journey.step == .install && journey.state == .question)

        // All of it, for whoever wants it, over the screen and in its place.
        try #require(journey.help(.install).acts.first { $0.title == "Every detail…" }).run()
        try await hosted.settle()
        #expect(try hosted.says(plan.digest) && hosted.says("Your yes is for exactly this."))
        // A scroller's own parts are buttons with no name.
        #expect(try hosted.buttons().map(\.label).filter { !$0.isEmpty } == ["Close", "Copy the plan"])
        try await hosted.press("Copy the plan")
        #expect(copied == [PlanWords.detail(plan)])
        try await hosted.press("Close")
        #expect(await walked.farcast.asked == asked, "something was sent before the yes")

        // The no: nothing is sent, and the install is there to go on with.
        try await hosted.press("Not now")
        #expect(await walked.farcast.asked == asked + [.listing])
        #expect(journey.step == .welcome && journey.entry?.name == plan.instance && journey.entry?.resume == .plan)
        #expect(walked.model.flow.listing?.instances.isEmpty == true)
        journey.next()
        try await hosted.settle()
        #expect(journey.step == .install && journey.state == .question && walked.model.flow.plan == plan)
        #expect(try hosted.isEnabled("Install FarCast"))
        #endif
    }

    @Test("a plan that is blocked says why, has no button that agrees, and is only looked at again", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func blocked() async throws {
        #if os(macOS)
        let walked = try await Walked.asked(.readerRefused)
        let reason = try #require(walked.model.flow.plan?.blocks.first?.message)
        let hosted = try await InstallHosted(walked.model), journey = hosted.journey
        #expect(try hosted.says(reason) && hosted.says("Not yet") && hosted.says("Nothing was made, and nothing bills."))
        #expect(try !hosted.says("Install \(journey.name)?"), "it asks what cannot be answered")
        #expect(try hosted.acts() == ["Try again", "Not now"])
        let asked = await walked.farcast.asked
        journey.agree()
        _ = try await hosted.pressReturn()
        #expect(await !walked.farcast.asked.contains { $0.agrees } && walked.model.flow.screen == .cost)
        try await hosted.press("Try again")
        #expect(await walked.farcast.asked == asked + [.plan(.install, name: "quiet-harbor")])
        #expect(try hosted.isEnabled("Install FarCast") && !hosted.says(reason) && !hosted.says("Not yet"))
        #endif
    }

    @Test(
        "a plan that changed is asked again and says so, and each press agrees to the plan it was pressed for, once",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func changed() async throws {
        #if os(macOS)
        let walked = try await Walked.asked(.planChanges)
        #expect(walked.journey.spoken != InstallWords.planChanged)
        // The help stands behind its button here, and what changed does not.
        let hosted = try await InstallHosted(walked.model, size: InstallWalkTests.size("680x860")), journey = hosted.journey
        let first = try #require(walked.model.flow.plan)
        #expect(try !hosted.says(InstallWords.planChanged))
        // Whatever was being explained makes room for it.
        journey.picked[.install] = "part-\(InstallPart.technocore.id)"
        try await hosted.press("Install FarCast")
        let second = try #require(walked.model.flow.plan)
        #expect(second.digest != first.digest && journey.state == .question && !journey.isHelpOpen)
        // The same button stands there again: VoiceOver is told why.
        #expect(journey.spoken == InstallWords.planChanged)
        #expect(try hosted.says(InstallWords.planChanged) && hosted.says("Install \(journey.name)?") && hosted.isEnabled("Install FarCast"))
        #expect(await walked.farcast.asked.filter(\.agrees) == [.confirm(.install, name: first.instance, digest: first.digest)])
        try await hosted.press("Install FarCast")
        #expect(journey.state == .ready)
        #expect(await walked.farcast.asked.filter(\.agrees).last == .confirm(.install, name: first.instance, digest: second.digest))
        #expect(await walked.farcast.asked.filter(\.agrees).count == 2)
        #endif
    }

    // MARK: - Under way, and stopped

    @Test(
        "while it installs VoiceOver reads how far each part is and nothing asks again, and a stop keeps what is up and takes no yes before a new plan",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func underWay() async throws {
        #if os(macOS)
        let walked = try await Walked.asked()
        let (model, farcast) = (walked.model, walked.farcast)
        let hosted = try await InstallHosted(model), journey = hosted.journey
        let plan = try #require(model.flow.plan)
        await farcast.hold([.began(.handOff), .ended(.health), .ended(.loadBalancerWait), .began(.warmUp)])
        try hosted.tap("Install FarCast")
        // A second press before the first has done anything.
        journey.agree()
        try await Walked.wait { model.flow.phases.contains { $0.phase == .warmUp && $0.state == .going } }
        #expect(try hosted.states() == [.cluster: "Up", .address: "Up", .fatline: "Coming up", .shrike: "To come", .technocore: "To come", .datasphere: "To come"])
        #expect(try hosted.says("Installing quiet-harbor") && hosted.says("2 of 6 parts are up") && hosted.says(InstallWords.doing(.warmUp)))
        #expect(try hosted.acts().isEmpty, "something is asked while it installs")
        journey.agree()
        #expect(await farcast.asked.filter(\.agrees) == [.confirm(.install, name: plan.instance, digest: plan.digest)])

        let failure = InstallFailure(kind: .timeout, message: "The tunnel did not answer after 10 minutes.")
        await farcast.end(.failed(failure))
        try await hosted.settle()
        #expect(journey.state == .stopped(failure))
        #expect(try hosted.says("It stopped") && hosted.says("What is up stays up, and bills.") && hosted.says(failure.message))
        let states = try hosted.states()
        #expect(states.filter { $0.value == "Up" }.keys.sorted { $0.id < $1.id } == [.cluster, .address] && Set(states.values) == ["Up", "Not up"])
        #expect(try hosted.acts() == ["Look again", "Remove it…"])
        journey.agree()
        journey.next()
        _ = try await hosted.pressReturn()
        #expect(await farcast.asked.filter(\.agrees).count == 1, "the plan that stopped was agreed to again")

        // Looking again asks farcast, and until it has said what is there
        // the yes takes no press.
        await farcast.hold()
        try hosted.tap("Look again")
        try await Walked.wait { await farcast.isHeld }
        #expect(try journey.state == .asking && !hosted.isEnabled("Finish installing") && !hosted.isEnabled("Not now"))
        #expect(try hosted.says("Asking Google what is there already…"))
        journey.agree()
        await farcast.end()
        try await hosted.settle()
        #expect(await farcast.asked.last == .plan(.install, name: plan.instance))
        #expect(try hosted.says("Finish quiet-harbor?") && hosted.says("What is up bills already. One yes installs the rest."))
        #expect(try hosted.isEnabled("Finish installing") && hosted.states()[.address] == "Up" && !hosted.says("Install FarCast"))
        #endif
    }

    @Test("a stop says what may bill, and is gone on with only by a new plan", arguments: [InstallCourse.createUnfinished, .clusterUnreachable])
    func stopped(_ course: InstallCourse) async throws {
        let walked = try await Walked.asked(course)
        let (model, journey) = (walked.model, walked.journey)
        let first = try #require(model.flow.plan)
        journey.agree()
        try await walked.settle()
        guard case .stopped(let failure) = journey.state else { throw Walked.Lost(at: "\(journey.state)") }
        #expect(failure.message.contains("bills"))
        // Nothing is up, and what may be there is not called up.
        #expect(journey.title(.install) == "It stopped" && journey.about(.install) == "Its cluster may be there already, and bill.")
        #expect(journey.help(.install).text.contains("Removing it ends the billing."))
        model.send(.tryAgain)
        try await walked.settle()
        let second = try #require(model.flow.plan)
        #expect(journey.state == .question && journey.isGoingOn && second.digest != first.digest)
        // Nobody is told that nothing was made.
        #expect(journey.title(.install) == "Finish quiet-harbor?" && journey.about(.install) == "Its cluster may be there already, and bill.")
        // The no leaves it to be finished, or removed.
        journey.notNow()
        try await walked.settle()
        #expect(journey.entry?.name == first.instance && journey.entry?.exit == .release)
        #expect(journey.help(.welcome).acts.map(\.title) == ["Remove it…"])
        #expect(await walked.farcast.asked.filter(\.agrees).count == 1)
    }

    @Test("a cluster that failed is only removed, whether it was looked at again or not", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func failedCluster() async throws {
        #if os(macOS)
        let walked = try await Walked.asked(.createFails)
        let hosted = try await InstallHosted(walked.model), journey = hosted.journey
        try await hosted.press("Install FarCast")
        let failure = try #require(walked.model.flow.failure)
        #expect(failure.kind == .clusterFailed && journey.state == .stopped(failure))
        #expect(try hosted.says(failure.message) && hosted.says("This cluster cannot be saved") && hosted.says("Remove it, which ends its billing"))
        #expect(try hosted.acts() == ["Remove it…"])
        // As it is found on another day.
        walked.model.send(.tryAgain)
        try await hosted.settle()
        #expect(walked.model.flow.screen == .cost)
        #expect(try hosted.says("Its cluster may be there, and bill.") && hosted.says("This cluster cannot be saved") && !hosted.says("Nothing was made"))
        #expect(try hosted.acts() == ["Remove it…", "Not now"])
        try await hosted.press("Remove it…")
        #expect(walked.model.flow.screen == .release && journey.isRemoving && walked.model.flow.plan?.command == .release)
        #expect(await walked.farcast.asked.filter(\.agrees).count == 1, "nothing is removed before it is asked")
        #endif
    }

    // MARK: - Gone on with

    @Test("an install gone on with says what may be there and bill, and its plan's costs leave out what is up", arguments: [
        ("patient-otter", [InstallPart](), "Its cluster may be there already, and bill."),
        ("half-moon", [.cluster, .address, .fatline, .shrike], "What is up bills already. One yes installs the rest."),
    ])
    func goneOn(_ name: String, up: [InstallPart], says: String) async throws {
        let walked = Walked(.unfinishedInstalls)
        let (model, journey) = (walked.model, walked.journey)
        model.send(.look)
        try await walked.settle()
        model.send(.goOn(name))
        try await walked.settle()
        let plan = try #require(model.flow.plan), cost = try #require(plan.cost)
        try #require(journey.step == .install && journey.state == .question)
        #expect(journey.title(.install) == "Finish \(name)?" && journey.about(.install) == says)
        #expect(model.flow.up == Set(up))
        // The rest of it, by farcast's own lines.
        let rest = InstallFixtures.floor.lines.filter { line in !up.contains { $0.floorLine == line.name } }
        #expect(cost.standing.map(\.monthCents).sorted() == rest.map(\.monthCents).sorted())
        let detail = PlanWords.detail(plan)
        #expect(detail.contains("the cluster itself (modelled, not measured), $37.00 a month") == !up.contains(.cluster) && detail.contains("the keyholder, $7.38 a month"))
        // One whose create did not finish may bill, and one that runs does.
        #expect(detail.contains("The cluster may be there already, and bill.") == !up.contains(.cluster))
        #expect(detail.contains("This instance bills already") == up.contains(.cluster))
        // With no offer to take the cluster's figure from, what the limit
        // leaves out is said all the same.
        #expect(journey.offer == nil)
        journey.explain("term-\(InstallTerm.limit.id)", on: .install, opens: false)
        #expect(journey.help(.install).text.contains(CostWords.notCounted(nil)))
        #expect(CostWords.notCounted(nil).contains("The cluster, storage and network traffic are not counted against it"))

        journey.agree()
        try await walked.settle()
        #expect(journey.state == .ready && journey.title(.install) == "\(name) is ready")
        #expect(await walked.farcast.asked.filter(\.agrees) == [.confirm(.install, name: name, digest: plan.digest)])
        journey.enter()
        #expect(journey.world?.world.instances.first?.spending.limitCents == cost.limitCents, "the map does not know its limit")
    }

    @Test("gone on with later, the parts with a cost are those this yes adds", .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac))
    func added() async throws {
        #if os(macOS)
        let walked = Walked(.unfinishedInstalls)
        walked.model.send(.look)
        try await walked.settle()
        walked.model.send(.goOn("half-moon"))
        try await walked.settle()
        let hosted = try await InstallHosted(walked.model)
        let up: Set<InstallPart> = [.cluster, .address, .fatline, .shrike]
        #expect(try hosted.states() == Dictionary(uniqueKeysWithValues: InstallPart.allCases.map { ($0, up.contains($0) ? "Up" : "") }))
        let costs = try hosted.buttons().map(\.label).filter { $0.contains("$") }
        #expect(costs == ["Watches the spending, TechnoCore · $3.70 a month", "Encrypted storage, DataSphere · $7.38 a month"])
        #expect(try hosted.acts() == ["Every detail…", "Finish installing", "Not now"])
        #endif
    }

    // MARK: - Done

    @Test(
        "the finished FarCast says that all is up and what it met on the way, offers a copy of the storage keys, and opens on FarSight's map",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac)
    )
    func ready() async throws {
        #if os(macOS)
        let walked = try await Walked.asked(.createUnfinished)
        let model = walked.model
        walked.journey.agree()
        try await walked.settle()
        model.send(.tryAgain)
        try await walked.settle()
        #expect(model.flow.warnings.isEmpty)
        walked.journey.agree()
        try await walked.settle()
        #expect(model.flow.warnings == [.clusterAdopted])
        let hosted = try await InstallHosted(model), journey = hosted.journey
        #expect(try hosted.says("quiet-harbor is ready") && hosted.says("All of it is up."))
        #expect(try hosted.states().values.filter { $0 == "Up" }.count == InstallPart.allCases.count)
        #expect(try hosted.says(InstallWords.warning(.clusterAdopted)), "what the run went on past is not said")

        #expect(try hosted.says("Keep a copy of the storage keys") && hosted.says("Without them, what you store cannot be read again."))
        #expect(try Set(hosted.acts()) == ["Save a copy…", "Open your FarCast"])
        let asked = await walked.farcast.asked
        try await hosted.press("Save a copy…")
        #expect(try hosted.says("This prototype saves nothing.") && journey.state == .ready)

        // Here there is nothing left to agree to, and Return goes in.
        #expect(try await hosted.pressReturn(), "nothing takes Return")
        let world = try #require(journey.world?.world), farcast = try #require(world.instances.first)
        #expect(world.instances.count == 1 && farcast.id == "quiet-harbor" && farcast.status == .running)
        #expect(farcast.spending.limitCents == 20_000)
        let apps = farcast.groups.flatMap(\.apps)
        #expect(Set(apps.compactMap(\.system)) == Set(SystemRole.allCases) && apps.allSatisfy { $0.state == .running })
        #expect(try hosted.says("quiet-harbor") && !hosted.says("Open your FarCast"))
        #expect(await walked.farcast.asked == asked, "the end sends nothing")
        #endif
    }

    @Test(
        "a finished FarCast whose storage was not opened says so and what opens it, and its map shows it locked",
        .enabled(if: LegendFilterTests.onTheMac, InstallWalkTests.mac), arguments: [InstallWarning.storageLate, .storageNotOpened]
    )
    func locked(_ warning: InstallWarning) async throws {
        #if os(macOS)
        let walked = try await Walked.asked(warning == .storageLate ? .storageLate : .smooth)
        if warning == .storageNotOpened { await walked.farcast.hold([.ended(.storageWait), .began(.storageUnseal), .warning(warning)]) }
        walked.journey.agree()
        if warning == .storageNotOpened {
            try await Walked.wait { await walked.farcast.isHeld }
            await walked.farcast.end(.done)
        }
        try await walked.settle()
        let hosted = try await InstallHosted(walked.model), journey = hosted.journey
        #expect(try journey.state == .ready && hosted.says("quiet-harbor is ready") && hosted.says("All of it is made. Its storage is still locked."))
        #expect(try !hosted.says("All of it is up."))
        #expect(journey.help(.welcome).text == ["All of it is made, and bills until you remove it."])
        #expect(try hosted.says(InstallWords.warning(warning)) && hosted.says("farcast storage unseal quiet-harbor"))
        #expect(journey.help(.install).notice?.tone == .warning)
        let states = try hosted.states()
        #expect(states[.datasphere] == "Locked" && states.values.filter { $0 == "Up" }.count == InstallPart.allCases.count - 1)
        #expect(try Set(hosted.acts()) == ["Save a copy…", "Open your FarCast"])

        journey.enter()
        let world = try #require(journey.world?.world), farcast = try #require(world.instances.first)
        #expect(SystemGlance(instanceID: farcast.id, world: world, index: WorldIndex(world)).components.first { $0.role == .storage }?.word == "storage sealed")
        #expect(farcast.groups.flatMap(\.apps).filter { $0.state != .running }.map(\.system) == [.storage])
        #endif
    }
}

// MARK: - Support

private extension InstallCommand {
    /// Whether it is a yes, to whatever plan.
    var agrees: Bool { if case .confirm = self { true } else { false } }
}

/// farcast over the fixtures, which keeps what it was asked for, and holds
/// one run where a test wants to look at it.
private actor Farcast: InstallRunner {
    private(set) var asked: [InstallCommand] = []
    private let fixtures: InstallFixtureRunner
    private var events: [InstallEvent]?
    private var waiting: CheckedContinuation<InstallReply?, Never>?

    var isHeld: Bool { waiting != nil }

    init(_ course: InstallCourse) { fixtures = InstallFixtureRunner(course: course, pace: 0) }

    /// The next run says `events` and then waits for `end`.
    func hold(_ events: [InstallEvent] = []) { self.events = events }

    /// Lets the held run go: with `reply`, or as the fixtures answer it.
    func end(_ reply: InstallReply? = nil) {
        waiting?.resume(returning: reply)
        waiting = nil
    }

    func run(_ command: InstallCommand, progress: @escaping @Sendable (InstallEvent) -> Void) async -> InstallReply {
        asked.append(command)
        if let events {
            self.events = nil
            events.forEach(progress)
            if let reply = await withCheckedContinuation({ waiting = $0 }) { return reply }
        }
        return await fixtures.run(command, progress: progress)
    }
}

/// The wizard with no window, walked by its own buttons' acts.
private struct Walked {
    struct Lost: Error { var at: String }

    let farcast: Farcast
    let model: InstallModel
    let journey: InstallJourney

    init(_ course: InstallCourse = .smooth, copy: @escaping (String) -> Void = { _ in }) {
        farcast = Farcast(course)
        model = InstallModel(flow: InstallFixtures.flow(farcastConfirmed: true, timeZone: "Europe/Amsterdam"), runner: farcast, open: { _ in }, copy: copy)
        journey = InstallJourney(model: model)
        journey.reduceMotion = true
    }

    /// A new install as far as its question, or what stands in its place.
    static func asked(_ course: InstallCourse = .smooth, limitCents: Int = 20_000, copy: @escaping (String) -> Void = { _ in }) async throws -> Walked {
        let walked = Walked(course, copy: copy), (model, journey) = (walked.model, walked.journey)
        model.send(.look)
        try await walked.settle()
        for step in [InstallStep.welcome, .cloud, .place, .limit, .name, .keys, .google] {
            guard journey.step == step else { throw Lost(at: "\(journey.step), not \(step)") }
            if step == .cloud { model.edit { $0.draft.cloud = .google } }
            if step == .limit { model.edit { $0.draft.cost = .amount(limitCents) } }
            if step == .google { model.edit { flow in flow.pasted = flow.setup.map { InstallFixtures.cloudShellLines($0)[0].text } ?? "" } }
            journey.next()
            try await walked.settle()
        }
        try #require(journey.step == .install && model.flow.screen == .cost)
        return walked
    }

    static func wait(until done: () async -> Bool) async throws {
        for _ in 0..<4_000 {
            if await done() { return }
            try await Task.sleep(for: .milliseconds(5))
        }
        throw Lost(at: "a run that never came to it")
    }

    /// As `InstallHosted.settle`: until the run has answered and the steps
    /// have followed, which may start another in a turn of their own.
    func settle() async throws {
        var still = 0
        try await Self.wait {
            still = model.flow.running == nil ? still + 1 : 0
            return still > 4
        }
    }
}

#if os(macOS)
private extension InstallHosted {
    private func read<T>(_ body: ([AnyObject]) throws -> T) throws -> T {
        var read: T?
        try HitTestTests.asAssistiveClient {
            tree.host.settle()
            read = try body(tree.elements.filter { HitTestTests.Tree.role($0) == NSAccessibility.Role.button.rawValue })
        }
        return try #require(read)
    }

    /// The screen's buttons in the order they are read, and what each says
    /// of its state.
    func buttons() throws -> [(label: String, value: String)] {
        try read { $0.map { (HitTestTests.Tree.label($0), $0.value(forKey: "accessibilityValue") as? String ?? "") } }
    }

    /// Those that do something: no part or term, which are only explained,
    /// and nothing of the bar's but a way forward.
    func acts() throws -> [String] {
        let bar = ["Back"] + InstallStep.path.map { "\($0.label), " }
        return try buttons().map(\.label).filter { label in
            !bar.contains { label.hasPrefix($0) } && !InstallPart.allCases.contains { label.contains($0.brief) } && !InstallTerm.allCases.contains { $0.line == label }
        }
    }

    /// How far each part is, as VoiceOver reads it on the part's own tile.
    func states() throws -> [InstallPart: String] {
        let buttons = try buttons()
        return Dictionary(uniqueKeysWithValues: InstallPart.allCases.compactMap { part in buttons.first { $0.label.contains(part.brief) }.map { (part, $0.value) } })
    }

    /// Presses, and does not wait for the run that starts: one that is held
    /// does not end.
    func tap(_ label: String) throws {
        try read { buttons in
            let button: AnyObject = try #require(buttons.first { HitTestTests.Tree.label($0) == label }, "no button \(label)")
            _ = button.accessibilityPerformPress?()
        }
    }

    /// Return, as the window hands it to its default button: whether one
    /// took it.
    func pressReturn() async throws -> Bool {
        tree.host.settle()
        let event = try #require(NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
            windowNumber: tree.host.window.windowNumber, context: nil, characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: 36
        ))
        let isTaken = tree.host.window.performKeyEquivalent(with: event)
        try await settle()
        return isTaken
    }
}
#endif
