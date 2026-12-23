import FarSightCore

enum CostWords {
    /// What the limit leaves out, with the cluster's figure where farcast
    /// gave it: the part of the floor it cannot measure.
    static func notCounted(_ floor: InstallFloor?) -> String {
        let cluster = floor?.lines.first { !$0.metered }.map { " (about \(InstallWords.dollars($0.monthCents)) a month)" }
        return "The limit covers what FarCast can measure. The cluster\(cluster ?? ""), storage and network traffic are not counted against it, "
            + "because FarCast cannot measure them, so the bill can pass the limit."
    }

    /// True on either side of what TechnoCore meters: what is left over the
    /// limit is nothing it may stop.
    static let belowFloor = "Your limit is less than the instance costs with no application on it. "
        + "The bill can pass it with nothing left for FarCast to stop."

    /// A figure of farcast's model, which no bill has confirmed.
    static func about(_ cents: Int) -> String {
        "about \(Format.dollars(cents)) a month"
    }

    static func capitalised(_ text: String) -> String {
        text.prefix(1).uppercased() + text.dropFirst()
    }
}
