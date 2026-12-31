import Testing
@testable import FarSightCore

/// Whether an instance's storage is open, against farcast's own documents:
/// the word of an install's result, and what `farcast world` has.
@Suite("Whether the storage is open")
struct StorageStateTests {
    @Test("a world says that the storage is open only where its workload runs and every copy of it answered, none of them locked", arguments: [
        ("healthy", StorageState.open),
        ("certificate_route", .open),
        // Locked on one of two: a part of it is open.
        ("sealed_replica", .starting),
        // Its workload runs, and nothing was heard from it.
        ("tunnel_down", .unknown),
        ("release_incomplete", .unknown),
        ("nothing_read", .unknown),
        // Every copy answered open, and the cluster was not read.
        ("anchor_expired", .unknown),
        ("never_connected", .unknown),
    ])
    func world(_ vector: String, _ stands: StorageState) throws {
        let world = try VectorTests.world(vector)
        #expect(StorageState(world, of: "atlas") == stands)
        #expect(StorageState(world, of: "beacon") == .unknown, "another instance's")
    }

    @Test("a storage no copy of which is open is locked, and so is one whose count this build cannot read", arguments: [
        ("Storage is sealed on 2 of 2 replicas", StorageState.locked),
        ("Storage is sealed on 1 of 1 replica", .locked),
        ("Storage is sealed on 2 of 2 replicas, 1 under an operator hold", .locked),
        ("Storage is sealed on 1 of 2 replicas, 1 under an operator hold", .starting),
        ("The storage is locked", .locked),
    ])
    func sealed(_ title: String, _ stands: StorageState) throws {
        var world = try VectorTests.world("sealed_replica")
        let at = try #require(world.alerts.firstIndex { $0.kind == .sealed })
        world.alerts[at].title = title
        #expect(StorageState(world, of: "atlas") == stands)
        // One of another part of it is not the storage's.
        world.alerts[at].subject = .app(SystemComponent.appID(.kernel, in: "atlas"))
        #expect(StorageState(world, of: "atlas") == .open)
    }

    @Test("a storage whose copies are not all ready is starting, whatever they answered, and one that is stopped is not known to be open")
    func notReady() throws {
        var world = try VectorTests.world("healthy")
        let id = SystemComponent.appID(.storage, in: "atlas")
        let group = try #require(world.instances[0].groups.firstIndex { $0.apps.contains { $0.id == id } })
        let app = try #require(world.instances[0].groups[group].apps.firstIndex { $0.id == id })
        for (state, stands) in [(AppState.running, StorageState.open), (.starting, .starting), (.stopped, .unknown), (.notDeployed, .unknown), (.unknown, .unknown)] {
            world.instances[0].groups[group].apps[app].state = state
            #expect(StorageState(world, of: "atlas") == stands, "\(state)")
        }
    }

    @Test("an install's result has the storage up, starting or locked, and says nothing of one that is not there")
    func result() {
        for (state, stands) in [(ResultDocument.Part.State.up, StorageState.open), (.starting, .starting), (.sealed, .locked), (.missing, nil), (.unknown, nil)] as [(ResultDocument.Part.State, StorageState?)] {
            #expect(StorageState(InstallReplies.result("birch", storage: state)) == stands, "\(state)")
        }
        // Another part's word is not its.
        var result = InstallReplies.result("birch", other: ["technocore": .starting])
        #expect(StorageState(result) == .open)
        result.parts.removeAll { $0.name == "keyholder" }
        #expect(StorageState(result) == nil)
    }
}
