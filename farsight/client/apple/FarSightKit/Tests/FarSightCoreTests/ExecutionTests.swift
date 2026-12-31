import Foundation
import Synchronization
import Testing
@testable import FarSightCore

/// The executor's seam: which run may be stopped for what, output kept up to
/// a limit and cut into lines, a stdin that is never shown, and the commit a
/// build states.
@Suite("Running farcast")
struct ExecutionTests {
    @Test("a capped buffer keeps up to its limit, and says when more came")
    func cappedBuffer() {
        var buffer = CappedBuffer(limit: 4)
        let under = buffer.append(Data([1, 2]))
        #expect(under && buffer.data == Data([1, 2]) && !buffer.overflowed)
        let at = buffer.append(Data([3, 4]))
        #expect(at && buffer.data == Data([1, 2, 3, 4]) && !buffer.overflowed)
        let past = buffer.append(Data([5]))
        #expect(!past && buffer.data == Data([1, 2, 3, 4]) && buffer.overflowed)
        let after = buffer.append(Data())
        #expect(!after, "once over, it stays over")

        var over = CappedBuffer(limit: 4)
        let whole = over.append(Data([1, 2, 3, 4, 5, 6]))
        #expect(!whole && over.data == Data([1, 2, 3, 4]) && over.overflowed)

        var sliced = CappedBuffer(limit: 3)
        let chunk = Data([9, 8, 7, 6, 5]).dropFirst(1)  // a slice whose indices do not start at 0
        let cut = sliced.append(chunk)
        #expect(!cut && sliced.data == Data([8, 7, 6]))

        var none = CappedBuffer(limit: 0)
        let nothing = none.append(Data())
        let something = none.append(Data([1]))
        #expect(nothing && !something && none.data.isEmpty)
    }

    /// The table as the operator and the design settled it, a row to a kind,
    /// in the order of `StopCause`: a timeout, too much on stdout, the task
    /// cancelled, the app quitting.
    static let stops: [(RunKind, [StopAction])] = [
        (.read, [.terminateThenKill, .terminateThenKill, .terminateThenKill, .terminateThenKill]),
        (.step, [.terminateThenKill, .letRun, .letRun, .terminateThenKill]),
        (.copy, [.letRun, .letRun, .letRun, .terminate]),
        (.confirm, [.letRun, .letRun, .letRun, .letRun]),
    ]

    @Test("what stops which run: the whole table, every kind and every cause")
    func whatStopsWhichRun() {
        #expect(Self.stops.map(\.0) == RunKind.allCases)
        #expect(StopCause.allCases == [.timeout, .outputTooLarge, .cancelled, .quit])
        for (kind, row) in Self.stops {
            #expect(StopCause.allCases.map { RunRules.action(for: $0, of: kind) } == row, "\(kind)")
        }
    }

    @Test("a write is every kind but a read, nothing stops a confirm, and a copy is at most asked")
    func writes() {
        #expect(RunKind.allCases.filter(\.isWrite) == [.step, .copy, .confirm])
        for cause in StopCause.allCases {
            #expect(RunRules.action(for: cause, of: .confirm) == .letRun, "\(cause)")
            // A copy half written is worse than one that outlives the app.
            #expect(RunRules.action(for: cause, of: .copy) == (cause == .quit ? .terminate : .letRun), "\(cause)")
        }
    }

    /// `text` fed in pieces of `size` bytes, wherever they fall.
    static func split(_ text: String, by size: Int, limit: Int = 100) -> (lines: [String], rest: String?) {
        var splitter = LineSplitter(limit: limit)
        let bytes = Data(text.utf8)
        var lines: [String] = []
        for start in stride(from: 0, to: bytes.count, by: size) {
            lines += splitter.append(bytes[start..<min(start + size, bytes.count)])
        }
        return (lines, splitter.end())
    }

    @Test("lines are cut at newlines, whatever the chunks: inside a line, a character, or several lines in one", arguments: 1...12)
    func linesAcrossChunks(size: Int) {
        let text = "one\n\ntwo é and 日本 and 🛰\nthree\nno newline"
        let (lines, rest) = Self.split(text, by: size)
        #expect(lines == ["one", "", "two é and 日本 and 🛰", "three"])
        #expect(rest == "no newline")
    }

    @Test("a line is handed on when its newline comes, and no sooner; the last one at the end")
    func linesAsTheyCome() {
        var splitter = LineSplitter(limit: 100)
        #expect(splitter.append(Data("be".utf8)).isEmpty)
        #expect(splitter.append(Data("gin\nwa".utf8)) == ["begin"])
        #expect(splitter.append(Data()).isEmpty)
        #expect(splitter.append(Data("it\nend\n".utf8)) == ["wait", "end"])
        let none = splitter.end()
        #expect(none == nil, "everything ended in a newline")
        #expect(splitter.append(Data("rest".utf8)).isEmpty)
        let rest = splitter.end()
        let again = splitter.end()
        #expect(rest == "rest" && again == nil)
    }

    @Test("a line past the limit is cut there, and the next one is whole", arguments: [1, 3, 4, 5, 100])
    func lineOverTheLimit(size: Int) {
        let (lines, rest) = Self.split("abcdefgh\nabcd\nij\nklmnop", by: size, limit: 4)
        #expect(lines == ["abcd", "abcd", "ij"])
        #expect(rest == "klmn")
        // Cut inside a character, it ends in the mark for a broken one.
        #expect(Self.split("abc日\nx\n", by: size, limit: 4).lines == ["abc\u{FFFD}", "x"])
    }

    @Test("bytes that are no UTF-8 are marked, not refused, and a slice's indices do not matter")
    func brokenBytes() {
        var splitter = LineSplitter(limit: 100)
        let lines = splitter.append(Data([0xFF, 0x61, 0x0A, 0x62, 0x0A, 0x63]).dropFirst(1))
        #expect(lines == ["a", "b"])
        let broken = splitter.append(Data([0xC3, 0x0A]))
        #expect(broken == ["c\u{FFFD}"])
        var none = LineSplitter(limit: 0)
        let empty = none.append(Data("a\nb".utf8))
        let end = none.end()
        #expect(empty == [""] && end == nil)
    }

    @Test("stdin takes 4 KiB and no more, and nothing is cut")
    func standardInput() throws {
        #expect(StandardInput.maxBytes == 4096)
        #expect(try #require(StandardInput("the line\n")).bytes == Data("the line\n".utf8))
        #expect(StandardInput("")?.bytes == Data())
        #expect(StandardInput(String(repeating: "x", count: 4096))?.bytes.count == 4096)
        #expect(StandardInput(String(repeating: "x", count: 4097)) == nil)
        // Counted in bytes, not in characters.
        #expect(StandardInput(String(repeating: "é", count: 2048)) != nil)
        #expect(StandardInput(String(repeating: "é", count: 2049)) == nil)
        #expect(StandardInput("a") != StandardInput("b"))
    }

    /// Everything Swift can say of `value`: what it prints, what a debugger
    /// or a failed test shows, and a dump.
    static func said(of value: some Any) -> String {
        var dumped = ""
        dump(value, to: &dumped)
        return "\(value)\n" + String(reflecting: value) + "\n" + dumped
    }

    @Test("a stdin is never shown, whoever prints it")
    func standardInputIsNotShown() throws {
        let secret = "correct horse battery staple"
        let input = try #require(StandardInput(secret))
        for said in [Self.said(of: input), Self.said(of: Optional(input)), Self.said(of: [input]), Self.said(of: ["stdin": input])] {
            #expect(said.contains("not shown"))
            #expect(!said.contains("horse") && !said.contains("99, 111, 114"))
            #expect(!said.contains("\(secret.utf8.count)"), "not even how long it is")
        }
    }

    static func invocation(kind: RunKind = .confirm, input: StandardInput? = nil, timeout: Duration? = nil) -> Invocation {
        Invocation(
            executable: "/bin/farcast", arguments: ["install"], environment: ["HOME": "/Users/op"], kind: kind, input: input,
            timeout: timeout, outputLimit: 10, errorLimit: 10
        )
    }

    @Test("an invocation says what it runs, and neither its arguments nor what it is given on stdin")
    func invocationDoesNotShowItsInput() {
        let said = Self.said(of: Self.invocation(input: StandardInput("fc1.setup.123456789012")))
        #expect(said.contains("/bin/farcast") && said.contains("not shown"))
        #expect(!said.contains("fc1.") && !said.contains("123456789012") && !said.contains("install") && !said.contains("/Users/op"))
        #expect(Self.invocation(input: StandardInput("a")) != Self.invocation(input: StandardInput("b")))
        #expect(Self.invocation().timeout == nil, "a confirm may have no limit of the app's")
    }

    /// How a run of `kind` whose child then exited 0 comes back, after
    /// `causes` came up in that order.
    static func watched(_ kind: RunKind, _ causes: StopCause...) -> (action: StopAction, result: ExecutionResult) {
        var watch = RunWatch(kind: kind)
        for cause in causes {
            let action = watch.note(cause)
            #expect(action == RunRules.action(for: cause, of: kind))
        }
        return (watch.action, watch.result(.exited(0), stdout: Data("{}".utf8), hasEnded: true))
    }

    @Test("a run nothing came up in is as its child ended, with what it printed")
    func nothingCameUp() {
        for kind in RunKind.allCases {
            let (action, result) = Self.watched(kind)
            #expect(action == .letRun)
            #expect(result == ExecutionResult(outcome: .exited(0), stdout: Data("{}".utf8)), "\(kind)")
        }
        let failed = RunWatch(kind: .confirm).result(.signalled(9), stdout: Data("x".utf8), hasEnded: true)
        #expect(failed == ExecutionResult(outcome: .signalled(9), stdout: Data("x".utf8)))
    }

    @Test("a run that was stopped says for what, too much output before its timeout before a cancelled task")
    func stoppedFor() {
        #expect(Self.watched(.read, .cancelled).result == ExecutionResult(outcome: .cancelled))
        #expect(Self.watched(.read, .cancelled, .timeout).result == ExecutionResult(outcome: .timedOut))
        let all = Self.watched(.read, .cancelled, .timeout, .outputTooLarge)
        #expect(all.result == ExecutionResult(outcome: .outputTooLarge) && all.result.isOutputTooLarge)
        #expect(all.action == .terminateThenKill)
        #expect(Self.watched(.step, .timeout).result == ExecutionResult(outcome: .timedOut))
        #expect(Self.watched(.step, .cancelled, .timeout) == (.terminateThenKill, ExecutionResult(outcome: .timedOut)))
    }

    @Test("a run that is let run says how it ended, and that it printed too much, with nothing of what it printed")
    func letRun() {
        for kind in [RunKind.step, .copy, .confirm] {
            let (action, tooMuch) = Self.watched(kind, .outputTooLarge)
            #expect(action == .letRun, "\(kind)")
            #expect(tooMuch.outcome == .exited(0) && tooMuch.isOutputTooLarge && tooMuch.stdout.isEmpty, "\(kind)")
            #expect(Self.watched(kind, .cancelled).result == ExecutionResult(outcome: .exited(0), stdout: Data("{}".utf8)), "\(kind)")
        }
        // The copy is given no timeout; one would not stop it either.
        for kind in [RunKind.copy, .confirm] {
            #expect(Self.watched(kind, .timeout) == (.letRun, ExecutionResult(outcome: .exited(0), stdout: Data("{}".utf8))), "\(kind)")
        }
        #expect(!ExecutionResult(outcome: .exited(0)).isOutputTooLarge)
    }

    @Test("an output given up before its end is said to be cut, beside how the child ended, and what came of it is kept")
    func cutOutput() {
        let half = Data("{\"teardown\":\"first half".utf8)
        for kind in RunKind.allCases {
            let cut = RunWatch(kind: kind).result(.exited(0), stdout: half, hasEnded: false)
            #expect(cut.isOutputCut && !cut.isOutputTooLarge && cut.outcome == .exited(0) && cut.stdout == half, "\(kind)")
            let whole = RunWatch(kind: kind).result(.exited(0), stdout: half, hasEnded: true)
            #expect(!whole.isOutputCut && whole.stdout == half, "\(kind)")
            #expect(cut != whole, "nothing else tells the two apart")
        }
        // An output that was dropped is not also a cut one.
        var tooMuch = RunWatch(kind: .confirm)
        _ = tooMuch.note(.outputTooLarge)
        let dropped = tooMuch.result(.exited(0), stdout: half, hasEnded: false)
        #expect(dropped.isOutputTooLarge && !dropped.isOutputCut && dropped.stdout.isEmpty)
        var stopped = RunWatch(kind: .read)
        _ = stopped.note(.timeout)
        #expect(stopped.result(.signalled(15), stdout: half, hasEnded: false) == ExecutionResult(outcome: .timedOut))
        #expect(!ExecutionResult(outcome: .exited(0)).isOutputCut)
    }

    @Test("a quit asks each live child that quitting stops, waits for those alone, and may kill fewer")
    func quitting() {
        var live = LiveRuns()
        let kinds: [(Int32, RunKind)] = [(11, .read), (12, .step), (13, .copy), (14, .confirm), (15, .step)]
        for (pid, kind) in kinds {
            let begun = live.begin()
            let owed = live.started(pid, kind)
            #expect(begun && owed == nil && live.isLive(pid), "\(kind)")
        }
        live.ended(15)
        #expect(!live.isLive(15) && !live.isQuitting)
        let asked = live.quit()
        #expect(asked == [11, 12, 13], "no confirm, and none that has ended")
        #expect(live.isQuitting && live.isAwaited && live.killable == [11, 12])
        live.ended(11)
        live.ended(12)
        #expect(live.isAwaited && live.killable.isEmpty, "the copy has its half second, and is not killed")
        live.ended(13)
        #expect(!live.isAwaited && live.isLive(14), "a confirm is not waited for")
    }

    @Test("a child that was being started when the app quit is waited for, and gets what a quit does to its kind", arguments: RunKind.allCases)
    func quittingBesideAStart(kind: RunKind) {
        var live = LiveRuns()
        let begun = live.begin()
        let asked = live.quit()
        #expect(begun && asked.isEmpty && live.isAwaited, "it has no pid to signal yet, so the quit waits")
        let owed = live.started(21, kind)
        #expect(owed == .quit)
        var watch = RunWatch(kind: kind)
        #expect(owed.map { watch.note($0) } == RunRules.action(for: .quit, of: kind))
        #expect(live.isAwaited == (kind != .confirm))
        #expect(live.killable == (kind == .read || kind == .step ? [21] : []))
        live.ended(21)
        #expect(!live.isAwaited)
        // One that could not be started, or was gone at once, holds nothing up.
        var none = LiveRuns()
        let began = none.begin()
        none.startedNothing()
        let nobody = none.quit()
        #expect(began && nobody.isEmpty && !none.isAwaited)
    }

    @Test("once the app quits nothing starts any more")
    func nothingStartsAfterAQuit() {
        var live = LiveRuns()
        #expect(live.quit().isEmpty)
        let begun = live.begin()
        #expect(!begun && !live.isAwaited, "and what may not start is not waited for")
        // It stays open after all.
        live.stay()
        let again = live.begin(), owed = live.started(31, .confirm)
        #expect(again && owed == nil && live.isLive(31))
    }

    @Test("a cause that lets a run go on takes back nothing that stops it")
    func stoppedStaysStopped() {
        #expect(Self.watched(.step, .timeout, .cancelled) == (.terminateThenKill, ExecutionResult(outcome: .timedOut)))
        #expect(Self.watched(.step, .timeout, .outputTooLarge).action == .terminateThenKill)
        #expect(Self.watched(.copy, .quit, .timeout).action == .terminate)
        // And no kind is stopped in two ways, which is what the executor
        // relies on: it asks a child once.
        for kind in RunKind.allCases {
            let ways = Set(StopCause.allCases.map { RunRules.action(for: $0, of: kind) }).subtracting([.letRun])
            #expect(ways.count == (kind == .confirm ? 0 : 1), "\(kind)")
        }
    }

    @Test("of stderr every line is handed on, and the text alone is kept: the beats never push it out")
    func errorLines() throws {
        let beat = #"{"schema":1,"kind":"event","command":"install","phase":"cluster.wait","state":"wait","at":"2026-12-24T21:00:00Z"}"#
        var lines = ErrorLines(limit: 64)
        for _ in 0..<1000 {
            let said = lines.append(Data((beat + "\n").utf8))
            #expect(said == [beat])
        }
        #expect(lines.kept.isEmpty)
        // Cut anywhere, the text of a panic is whole, its empty line too.
        #expect(lines.append(Data("panic: bo".utf8)).isEmpty)
        #expect(lines.append(Data("om\n\ngoroutine 1".utf8)) == ["panic: boom", ""])
        #expect(String(decoding: lines.kept, as: UTF8.self) == "panic: boom\n\n")
        let last = lines.end()
        let none = lines.end()
        #expect(last == "goroutine 1" && none == nil)
        #expect(String(decoding: lines.kept, as: UTF8.self) == "panic: boom\n\ngoroutine 1")
        #expect(CLIGate.text(lines.kept) == "panic: boom\n\ngoroutine 1")

        // Past the limit the text is cut, and the lines still come.
        var short = ErrorLines(limit: 4)
        #expect(short.append(Data("abcdef\nghi\n".utf8)) == ["abcdef", "ghi"])
        #expect(short.kept == Data("abcd".utf8))
        // A progress line that ends the run is handed on, and not kept.
        var event = ErrorLines(limit: 64)
        #expect(event.append(Data(beat.utf8)).isEmpty)
        let ending = event.end()
        #expect(ending == beat && event.kept.isEmpty)
    }

    @Test("every line of Go's events comes through the executor's seam, in order, and then the result")
    func linesInOrder() async throws {
        let lines = String(decoding: try Vectors.data("events/install.txt"), as: UTF8.self).split(separator: "\n").map(String.init)
        #expect(lines.count > 10)
        let ended = ExecutionResult(outcome: .exited(0), stdout: Data("{}".utf8))
        let input = StandardInput("the line")
        let executor = ScriptedExecutor([["install"]: .said(lines.map { .init($0) }, then: ended)])
        let heard = Mutex<[String]>([])
        let result = await executor.run(Self.invocation(input: input)) { line in heard.withLock { $0.append(line) } }
        #expect(heard.withLock { $0 } == lines)
        #expect(result == ended)
        #expect(await executor.run(Self.invocation()) == ended, "and with nobody listening")
        #expect(executor.inputs == ["the line", nil])
    }

    @Test("a build's commit is seven hex digits, lower-cased; anything else is none", arguments: [
        ("0E54EB1", "0e54eb1"),
        ("4f2a9c1e8b7d6a5f4e3c2b1a0f9e8d7c6b5a4938", "4f2a9c1"),
        ("0e54eb1", "0e54eb1"),
        ("", nil), ("none", nil), ("dev", nil), ("$(FARCAST_COMMIT)", nil), ("abc12", nil), ("abc123", nil),
        ("0e54eb1-dirty", nil), (" 0e54eb1", nil), ("0e54eg1", nil),
    ] as [(String, String?)])
    func buildCommit(raw: String, parsed: String?) {
        #expect(BuildCommit.parse(raw) == parsed)
    }

    @Test("no commit at all is none, and the Info.plist key is the one the build writes")
    func noCommit() {
        #expect(BuildCommit.parse(nil) == nil)
        #expect(BuildCommit.infoKey == "FarCastCommit")
    }
}
