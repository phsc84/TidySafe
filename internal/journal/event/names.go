package event

// All has one value of every type, for the test of the names in SQL (archtest, §15.5).
var All = []Data{
	DaemonStarted{},
	DaemonStopped{},
	ConfigLoaded{},
	ConfigRejected{},
	ModeChanged{},
	KillSwitch{},
	Halted{},
	Resumed{},
	Health{},
	AttentionChanged{},
	Seen{},
	LogSeen{},
	JournalRepaired{},
	Error{},
	RunStarted{},
	RunFinished{},
	FileDetected{},
	FileSkipped{},
	FileDeferred{},
	ExtractionDone{},
	KeysRenewed{},
	Classification{},
	Decision{},
	Mkdir{},
	ActionIntent{},
	ActionResult{},
	ReviewCreated{},
	ReviewResolved{},
	Undo{},
	Retry{},
	RuleProposed{},
	RuleCreated{},
	RulesEdited{},
	ArchiveMoved{},
	ArchiveRemoved{},
	ArchiveAdded{},
	ArchiveSyncDone{},
	IngestStarted{},
	IngestStopped{},
	IngestIntent{},
	IngestResult{},
	IngestDiscarded{},
	IngestDeferred{},
}

func (DaemonStarted) Event() string    { return "daemon_started" }
func (DaemonStopped) Event() string    { return "daemon_stopped" }
func (ConfigLoaded) Event() string     { return "config_loaded" }
func (ConfigRejected) Event() string   { return "config_rejected" }
func (ModeChanged) Event() string      { return "mode_changed" }
func (KillSwitch) Event() string       { return "kill_switch" }
func (Halted) Event() string           { return "halted" }
func (Resumed) Event() string          { return "resumed" }
func (Health) Event() string           { return "health" }
func (AttentionChanged) Event() string { return "attention_changed" }
func (Seen) Event() string             { return "seen" }
func (LogSeen) Event() string          { return "log_seen" }
func (JournalRepaired) Event() string  { return "journal_repaired" }
func (Error) Event() string            { return "error" }
func (RunStarted) Event() string       { return "run_started" }
func (RunFinished) Event() string      { return "run_finished" }
func (FileDetected) Event() string     { return "file_detected" }
func (FileSkipped) Event() string      { return "file_skipped" }
func (FileDeferred) Event() string     { return "file_deferred" }
func (ExtractionDone) Event() string   { return "extraction_done" }
func (KeysRenewed) Event() string      { return "extraction_done" }
func (Classification) Event() string   { return "classification" }
func (Decision) Event() string         { return "decision" }
func (Mkdir) Event() string            { return "mkdir" }
func (ActionIntent) Event() string     { return "action_intent" }
func (ActionResult) Event() string     { return "action_result" }
func (ReviewCreated) Event() string    { return "review_created" }
func (ReviewResolved) Event() string   { return "review_resolved" }
func (Undo) Event() string             { return "undo" }
func (Retry) Event() string            { return "retry" }
func (RuleProposed) Event() string     { return "rule_proposed" }
func (RuleCreated) Event() string      { return "rule_created" }
func (RulesEdited) Event() string      { return "rules_edited" }
func (ArchiveMoved) Event() string     { return "archive_moved" }
func (ArchiveRemoved) Event() string   { return "archive_removed" }
func (ArchiveAdded) Event() string     { return "archive_added" }
func (ArchiveSyncDone) Event() string  { return "archive_sync_done" }
func (IngestStarted) Event() string    { return "ingest_started" }
func (IngestStopped) Event() string    { return "ingest_stopped" }
func (IngestIntent) Event() string     { return "ingest_intent" }
func (IngestResult) Event() string     { return "ingest_result" }
func (IngestDiscarded) Event() string  { return "ingest_discarded" }
func (IngestDeferred) Event() string   { return "ingest_deferred" }
