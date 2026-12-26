# Renewing an instance's own certificates: a proposal

Status: **proposed 2026-12-24, agreed by the operator 2026-12-25. Steps 1 and 2 are built (2026-12-25, offline, not walked). Steps 3 and 4 are not.** [ADR 0026](../adr/0026-publishing-an-application.md) needs all of it before farcast.one opens (*What must be true first*, 3), and steps 1 and 2 before the first walk with a test website. Read from the code at `b83db85`. The two failures in *What happens on day 91* were tried in a small throwaway program on one Mac, not on a cluster. Marked [inf] where it is a conclusion and not a reading.

## In short

An instance has certificates of its own, for its private side. They last 90 days, and until step 1 no command renewed the two that carry the operator's tunnel. An instance that stays needs a way.

The proposal: **`farcast redeploy` makes those two new every time, and every command warns 21 days before an end.** That is about 300 lines and no new part in the cluster. For an instance with storage there is also a fixed order of commands to write down and to try once.

The operator decided three things on 2026-12-25. They are at the end.

## Which certificates there are

| Certificate | Who shows it to whom | Renewed today by |
|---|---|---|
| FatLine's | FatLine to the operator's Mac | each `redeploy`, since step 1 |
| the operator's | the operator's Mac to FatLine | each `redeploy`, since step 1 |
| the keyholder's | storage's keyholder to applications and to the operator | each `storage deploy` |
| an application's | the application to the keyholder | each `run`, if the instance has storage |
| a keeper device's | a device that unlocks storage by itself, to FatLine | enrolling that device again |

All of them last 90 days. They come from the instance's own authority, whose key is only on the operator's Mac. **So nothing in the cloud can renew them, by design:** a part in the cluster that could sign them could also let itself in as the operator. The certificates of published websites are another matter. Their renewer is in ADR 0026, decision 8.

## What happens on day 91

If nothing was renewed:

- **A published static website goes on.** Visitors do not use any of these certificates.
- **`run`, `redeploy`, `ps`, `logs`, `costs`, `release` and the future `publish` go on.** They use Google's API and not the tunnel.
- **Everything through the tunnel fails:** `connect`, `usage`, part of `world`, and unlocking storage.
- **With storage it gets worse with time.** When Google moves the keyholder to another machine, it comes back locked, and neither the operator nor a keeper device can unlock it any more [inf]. The data is not lost: `farcast storage cp` reads the bucket directly with the operator's own keys [inf].
- **Before step 1 the only cure was to release the instance and install a new one.** Now it is `farcast redeploy`.

## The proposal

### 1. The tunnel's two certificates: `redeploy` makes them new

- `farcast redeploy` already updates FatLine and Shrike, and it does not use the tunnel. So it also works after day 90.
- After the operator's yes it makes a new certificate for FatLine and one for the operator from the authority on the Mac, applies them, waits until the new Pods serve, and only then saves the files. If it stops halfway, the old ones still work until their own end, and running it again repairs the rest.
- It does this **every time,** not only when an end is near. Then the plan does not depend on the date, and each security update renews them as a side effect. `storage deploy` already works this way.
- **What changes for the operator:** a `redeploy` with nothing new restarts nothing today. After this it restarts FatLine once, and open connections through it are cut once [inf].
- It never makes a new authority, and it refuses when the authority itself ends before the new certificates would.

### 2. Every command warns 21 days before

- A line on the terminal names the certificate, its end and the command that renews it. It reads the public certificates on this Mac, opens no key and sends nothing.
- After the end, `connect`, `usage`, `storage unseal` and `world` name the same command instead of the raw TLS error they show today.
- **FarCast cannot reach the operator between commands.** Somebody who runs none for three months gets no warning. A calendar entry every 60 days is the honest advice, and the documents will say so.

### 3. With storage: a fixed order

farcast.one has storage, for its discussion board. The order:

1. `farcast redeploy`
2. `farcast storage deploy`
3. `farcast storage unseal`, twice, because the keyholder has two copies and they restart one after the other [inf]
4. `farcast run` for each application that uses storage, **with `--ref` and the commit that runs now.** Without it `run` builds the newest commit and puts it online
5. enrol every keeper device again

To make this safe:

- farcast records when the keyholder's and each application's certificate ends, after the change has really landed, and warns with the right command;
- `storage deploy` refuses while the tunnel's certificates have ended, and names `redeploy`. Otherwise it would lock storage with nobody able to unlock it;
- a new certificate must restart the application that uses it, also when its image did not change. Today nothing ensures that.

Then the order is walked once, in ADR 0026's second walk, while somebody uses the board.

## What this does not solve

- **The operator's access at Google ends after 390 days** on the default route. Its renewal, `farcast device renew`, is planned (ADR 0024, M3b.16) and not built. Without it `run`, `redeploy` and `publish` stop working from that Mac. It must exist before about day 345 of an instance that stays, when the warnings begin.
- **The instance's own authority ends after two years,** and there is no way to change it. Today that means a new installation. Since step 1 it is also felt 90 days earlier: `redeploy` then refuses, and with it a security update of FatLine (B242 in [the backlog](../backlog.md)).
- **The authority's key is on one Mac.** If that Mac is lost, nobody can renew anything.

## Size and order

| Step | What | About |
|---|---|---|
| 1 | renew both certificates in `redeploy`, replace only those files | 210 lines, 420 of tests |
| 2 | warnings and clear errors | 90 lines, 150 of tests |
| 3 | record the other ends, refuse the dangerous order, restart on a new certificate | 160 lines, 280 of tests |
| 4 | the written order, and the walk | documents |

Steps 1 and 2 are best built before the first walk of ADR 0026. That walk runs `redeploy` anyway, so it would test them at no extra cost. Steps 3 and 4 must be done before farcast.one opens.

## What the operator decided on 2026-12-25

1. **May every `redeploy` renew both certificates, and so restart FatLine once, also when nothing else is new?** Yes. The other way, only when an end is near, restarts less often, but then the first renewal happens on a day nobody chose.
2. **Shall steps 1 and 2 be ready before the first walk?** Yes. It costs nothing extra, and a fault shows on a test instance and not on farcast.one.
3. **May renewing an application's storage certificate mean building the same commit again?** Yes, for the first site. It is slower and uses a build, but it needs no new code path. The other way is about 250 more lines, and it lets `redeploy` send an application's Secret, which ADR 0026 decision 1 rules out today.
