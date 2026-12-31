import Foundation
import Testing
import FarSightCore

/// What the app works out from a plan itself, over the shapes that farcast's
/// plans have (farsight/cli/internal/cli/testdata/plan). Everything else in
/// one is farcast's word, shown as it came.
@Suite("Install: what a plan comes to") struct InstallDocumentsTests {
    /// A release as farcast states one: what it deletes, what it found in the
    /// storage and what it erases here.
    static func release(_ stored: StoredData?, deletes: [String] = ["delete_cluster", "delete_repository", "delete_bucket"], erases: [EraseItem], deletesData: Bool = false) -> PlanDocument {
        var facts = deletes.map { PlanFact.cloud(service: "any", action: $0, target: "atlas") }
        if let stored { facts += [.storedData(bucket: "gs", stored), .keepers(here: .none, elsewhere: [KeeperDevice(device: "phone")])] }
        facts += [.erases(erases), .teardown(.hashOnly(sha256: "ab"), origin: .setup), .notice("As it is.")]
        return PlanDocument(command: .release(deletesData: deletesData), instance: "atlas", digest: "d", project: "p", region: "r", cluster: "farcast-atlas", facts: facts)
    }

    @Test("what nobody can read again is worked out from what a release deletes, what it found and which keys it erases")
    func losses() {
        let keys: [EraseItem] = [.readerKeys, .writerKeys, .instanceRecord], withStorage = keys + [.storageKeys]
        let noBucket = ["delete_cluster", "delete_repository"]
        // release.json: the bucket is empty.
        #expect(Self.release(.empty, erases: keys).losses == [.applicationsFiles, .images])
        // release_delete_data.json, and the same where farcast could not look:
        // never nothing. release_not_counted.json keeps the data, so it stops
        // where it finds some, and loses none of it.
        #expect(Self.release(.holdsData, erases: withStorage, deletesData: true).losses == [.applicationsFiles, .images, .storage])
        for why in StoredData.Uncounted.allCases {
            #expect(Self.release(.notCounted(why), erases: withStorage, deletesData: true).losses == [.applicationsFiles, .images, .storageNotCounted])
            #expect(Self.release(.notCounted(why), erases: keys).losses == [.applicationsFiles, .images])
        }
        // release_no_bucket.json: a keyring with no bucket recorded, and the
        // keys that would open one go.
        #expect(Self.release(.noBucket, deletes: noBucket, erases: withStorage).losses == [.applicationsFiles, .images, .storageNotFound])
        #expect(Self.release(.gone, deletes: noBucket, erases: withStorage).losses == [.applicationsFiles, .images, .storageNotFound])
        #expect(Self.release(.noBucket, deletes: noBucket, erases: keys).losses == [.applicationsFiles, .images])
        // release_finish.json: the cloud's part is over.
        let finish = Self.release(nil, deletes: [], erases: keys)
        #expect(finish.losses.isEmpty && !finish.deletesAtTheProvider && finish.isConfirmable)
        #expect(Self.release(.empty, erases: keys).deletesAtTheProvider)
        // A plan that says nothing of what is stored, and deletes it.
        #expect(Self.release(nil, erases: keys).losses == [.applicationsFiles, .images, .storage])
        // An install loses nothing.
        #expect(PlanDocument(command: .install, instance: "atlas", digest: "d", project: "p", region: "r", cluster: "c", facts: [
            .cloud(service: "container", action: "create_cluster", target: "c"),
        ]).losses.isEmpty)
    }

    @Test("a teardown that is stated by its hash alone is there, and only one that is not says why")
    func teardowns() {
        let plan = Self.release(.empty, erases: [])
        #expect(plan.teardown == .hashOnly(sha256: "ab") && plan.teardown?.reason == nil && !plan.mayLeaveThePool)
        #expect(Teardown.block(text: "t", sha256: "ab").reason == nil)
        #expect(Teardown.neverShown(reason: "a").reason == "a" && Teardown.idsGone(reason: "b").reason == "b")
        #expect(Teardown.notRecorded.reason?.isEmpty == false)
        var partial = plan
        partial.facts = [.teardown(.block(text: "t", sha256: "ab"), isPartial: true)]
        #expect(partial.mayLeaveThePool && partial.teardown == .block(text: "t", sha256: "ab"))
    }

    @Test("a release that deletes the data is another command than one that does not")
    func commands() {
        #expect(Set(PlanCommand.allCases).count == PlanCommand.allCases.count && PlanCommand.allCases.count == 4)
        #expect(PlanCommand.allCases.filter(\.isRelease) == [.release(deletesData: false), .release(deletesData: true)])
        #expect(InstallCommand.confirm(.release(deletesData: true), name: "a", digest: "d") != .confirm(.release(deletesData: false), name: "a", digest: "d"))
        #expect(Set(StoredData.allCases.map { "\($0)" }).count == 6)
    }

    @Test("a release is first asked for without the deletion of its data, waits for the name typed again, and takes no plan for the other release")
    func releases() {
        func asked() -> InstallFlow {
            var flow = InstallFlow.listing([InstallReplies.instance("birch", .running)])
            #expect(flow.handle(.release("birch")) == .plan(.release(deletesData: false), name: "birch"))
            return flow
        }
        var flow = asked()
        flow.reply(.plan(InstallReplies.plan(.release(deletesData: false), "birch")))
        #expect(flow.plan != nil && !flow.canConfirm)
        flow.retypedName = "birch"
        #expect(flow.canConfirm)
        var other = asked()
        other.reply(.plan(InstallReplies.plan(.release(deletesData: true), "birch")))
        #expect(other.plan == nil && other.failure?.kind == .internal)
    }
}
