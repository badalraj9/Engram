package cli

// verbs is the command table (BUILD-PLAN STEP 3). Adding an entry is
// the only way a command becomes reachable; Run refuses everything
// else by name. C2 ships the reads; write verbs stay deferred until
// after setup, and `--why` lands with STEP 4.
var verbs = map[string]verbFunc{
	"status":  runStatus,
	"recall":  runRecall,
	"history": runHistory,
	"doctor":  runDoctor,
	"version": runVersion,
	"mcp":     runMCP,
	"setup":   runSetup,
}
