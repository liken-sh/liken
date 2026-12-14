package machine

// ModuleLoad identifies the load whose proof is outstanding or whose
// last attempt stopped short of applying the document. On success,
// boot/manifest acknowledges the durable copy and init clears this
// record. A pod replacement can therefore resume from the same facts.
type ModuleLoad struct {
	BootID        string
	RequestedHash string
	ObservedHash  string
	Outcome       ModuleLoadOutcome
}

type ModuleLoadOutcome string

const (
	ModuleLoadPending     ModuleLoadOutcome = "Pending"
	ModuleLoadSuperseded  ModuleLoadOutcome = "Superseded"
	ModuleLoadRefused     ModuleLoadOutcome = "Refused"
	ModuleLoadIncomplete  ModuleLoadOutcome = "Incomplete"
	ModuleLoadWriteFailed ModuleLoadOutcome = "WriteFailed"
)

func (r *ModuleLoad) Matches(boot BootStatus, hash string) bool {
	return r != nil && r.BootID != "" && r.BootID == BootID(boot) && hash != "" && r.RequestedHash == hash
}

// Pending includes failed writes. Init retains the applied bytes and
// retries the writes even when all the drivers are already resident.
func (r *ModuleLoad) Pending(boot BootStatus, hash string) bool {
	return r.Matches(boot, hash) && (r.Outcome == ModuleLoadPending || r.Outcome == ModuleLoadWriteFailed)
}

func (t FactsTree) WriteModuleLoad(load ModuleLoad) error {
	return t.report(t.writeRecordFact("boot/moduleLoad", [][2]string{
		{"bootID", load.BootID},
		{"requestedHash", load.RequestedHash},
		{"observedHash", load.ObservedHash},
		{"outcome", string(load.Outcome)},
	}))
}

func (t FactsTree) ClearModuleLoad() error {
	return t.report(t.writeRecordFact("boot/moduleLoad", nil))
}

func (t FactsTree) ReadModuleLoad() (*ModuleLoad, error) {
	r, err := t.readRecordFact("boot/moduleLoad")
	if err != nil || r == nil {
		return nil, err
	}
	return &ModuleLoad{
		BootID:        r["bootID"],
		RequestedHash: r["requestedHash"],
		ObservedHash:  r["observedHash"],
		Outcome:       ModuleLoadOutcome(r["outcome"]),
	}, nil
}
