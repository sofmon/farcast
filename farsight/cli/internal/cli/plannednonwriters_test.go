package cli

// plannedNonWriters are the commands with --plan and --confirm that write to
// no cluster, so writeCommands, which holds every command that does, has no
// row of them (everyPlanShape and wiredCommands read this list, and nothing
// else does). Their plans are planCommands rows as every plan is, and each
// has consent tests of its own.
var plannedNonWriters = []string{"release"}
