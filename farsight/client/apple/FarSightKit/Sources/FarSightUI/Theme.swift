import SwiftUI
import FarSightCore

/// What the map draws that is not a colour. The colours are the palette's
/// (`Palette`), which the wallpaper sets.
enum Theme {
    /// The part of the spending bar that is `expected`, lighter than the
    /// confirmed part beside it.
    static let expectedShare = 0.45

    /// The outline an app's state adds to its panel, if any: one not read
    /// is dashed, so it never passes for running.
    static func stateDash(_ state: AppState) -> [CGFloat] {
        switch state {
        case .unknown: [2, 4]
        case .running, .starting, .stopped, .notDeployed: []
        }
    }
}

/// Money and shares, the way the HUD says them.
enum Format {
    /// Any Int, Int.min included: the magnitude is taken unsigned.
    static func dollars(_ cents: Int) -> String {
        let sign = cents < 0 ? "-" : ""
        let value = cents.magnitude
        let rest = value % 100
        return "\(sign)$\(value / 100).\(rest < 10 ? "0" : "")\(rest)"
    }

    /// Clamped, so a malformed share never traps on conversion.
    static func percent(_ fraction: Double) -> String {
        guard fraction.isFinite else { return "–" }
        let percent = min(max(fraction * 100, -99_999), 99_999)
        return "\(Int(percent.rounded()))%"
    }

    static func cost(of app: Application) -> String {
        if let cents = app.monthCents { return dollars(cents) }
        return Display.name(app.costNote ?? "")
    }

    /// A share, or a dash when it was not read.
    static func percent(_ fraction: Double?) -> String {
        fraction.map { percent($0) } ?? "–"
    }

    /// A day, as the confirmed figure is dated. The date a confirmed window
    /// runs to is a UTC day boundary, and the CLI prints it in UTC, so it is
    /// said in UTC here too: in the Mac's own zone, west of UTC, it would be
    /// the day before.
    static func day(_ date: Date) -> String {
        var style = Date.FormatStyle.dateTime.day().month(.abbreviated)
        style.timeZone = .gmt
        return date.formatted(style)
    }

    /// A time of day, as a read is stamped.
    static func time(_ date: Date) -> String {
        date.formatted(date: .omitted, time: .shortened)
    }

    /// Spending in a line: confirmed, with the day it runs to, and expected
    /// apart, against the kernel's limit, never one undifferentiated total
    /// (ADR 0009 decision 4). Not read, it says so, and names the recorded
    /// limit as recorded.
    static func spending(_ spending: Spending) -> String {
        guard spending.isRead else {
            let recorded = spending.recordedLimitCents.map { " · recorded limit \(dollars($0))" } ?? ""
            return "spending not read\(recorded)"
        }
        let limit = spending.limitCents.map { " of \(dollars($0))" } ?? " · no kernel limit"
        let expected = spending.expectedCents.map { "\(dollars($0)) expected" } ?? "expected not read"
        var text: String
        if spending.hasConfirmation, let confirmed = spending.confirmedCents {
            let through = spending.confirmedThrough.map { " through \(day($0))" } ?? ""
            text = "\(dollars(confirmed)) confirmed\(through) + \(expected)\(limit)"
        } else {
            text = "\(expected)\(limit) · no confirmation yet"
        }
        // The share is of the total, the sum enforcement compares; it is
        // labelled so, and never printed as a figure of its own.
        if let fraction = spending.fraction { text += " · total \(percent(fraction))" }
        if spending.floor != nil { text += " · at the floor" }
        if spending.isCheckpointStale { text += " · checkpoint stale" }
        return text
    }

    /// Spending at its briefest, for the HUD's chip: the total's share of the
    /// kernel's limit, labelled as the total — the sum enforcement compares
    /// — and never a bare percent; or why there is no share. A share at the
    /// floor, or from a stale checkpoint, says so: brief, it never passes for
    /// current.
    static func share(_ spending: Spending) -> String {
        guard spending.isRead else { return "not read" }
        var text = spending.fraction.map { "total \(percent($0))" } ?? "no kernel limit"
        if spending.floor != nil { text += " · at the floor" }
        if spending.isCheckpointStale { text += " · stale" }
        return text
    }

    /// What VoiceOver says for an instance's spending: both parts, and the
    /// total by name, as the figure enforcement compares.
    static func spendingSpoken(_ spending: Spending) -> String {
        guard spending.isRead else {
            let recorded = spending.recordedLimitCents.map { ", its recorded limit \(dollars($0))" } ?? ""
            return "spending not read\(recorded)"
        }
        var parts: [String] = []
        if spending.hasConfirmation, let confirmed = spending.confirmedCents {
            let through = spending.confirmedThrough.map { " through \(day($0))" } ?? ""
            parts.append("\(dollars(confirmed)) confirmed\(through)")
        } else {
            parts.append("no confirmation yet")
        }
        parts.append(spending.expectedCents.map { "\(dollars($0)) expected" } ?? "expected not read")
        if let fraction = spending.fraction, let limit = spending.limitCents {
            parts.append("total \(percent(fraction)) of its \(dollars(limit)) limit, the figure enforcement compares")
        } else {
            parts.append("total not compared, no kernel limit read")
        }
        parts.append("level \(spending.level.label)")
        if spending.floor != nil { parts.append("at the instance floor, every application stopped") }
        if spending.isCheckpointStale { parts.append("checkpoint stale") }
        return parts.joined(separator: ", ")
    }

    /// Which FatLine replica counted an instance's lines, and since when:
    /// the counts on the map are that one replica's share, since it
    /// started, and each is a floor (ADR 0022 decision 9, ADR 0015).
    static func countedBy(_ network: NetworkReading) -> String {
        "counted by \(network.replica.map(Display.name) ?? "one FatLine replica")"
            + (network.since.map { " since \(day($0)) \(time($0))" } ?? "")
            + (network.fatlineReplicas.map { " · 1 of \($0) FatLine replica\($0 == 1 ? "" : "s")" } ?? "")
            + " · every count is a floor"
    }

    /// When an instance was read, and what in the read failed, in brief:
    /// what its territory's chip says beside its name. Failed sections are
    /// counted, never listed one by one (`ProblemText.summary`); each one's
    /// sentence is in the panels it touches, and the CLI's own message
    /// behind the chip's disclosure.
    /// `brief` leaves out when it was read, for a chip with no room for
    /// it, and is nil when there is nothing else to say.
    static func readState(_ instance: Instance, brief: Bool = false) -> String? {
        var parts: [String] = []
        switch instance.status {
        case .running, .unknown: break
        case .provisioning, .unreachable, .deleting, .error: parts.append(instance.status.label)
        }
        if !brief { parts.append(instance.readAt.map { "read \(time($0))" } ?? "not read yet") }
        parts += ProblemText.summary(instance.problems)
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    /// What failed at its shortest, for a chip with room for nothing more
    /// than its name and a few words: the instance's status where it is
    /// one to say, else the first thing that failed without why — "read
    /// refused", "3 sections not read". Nil when nothing failed.
    static func readHeadline(_ instance: Instance) -> String? {
        switch instance.status {
        case .running, .unknown: break
        case .provisioning, .unreachable, .deleting, .error: return instance.status.label
        }
        return ProblemText.summary(instance.problems).first.map { $0.components(separatedBy: " · ")[0] }
    }
}
