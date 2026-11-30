package keys

                                                                           
var witnessHistoryPrefix = regExcluded("witness_history_v1_", "Retained witness participation history and paginated query indexes")
var witnessHistoryPendingPrefix = regExcluded("witness_history_pending_", "Durable pending witness history projections")

func WitnessHistoryPendingPrefix() string { return witnessHistoryPendingPrefix }

func WitnessHistoryPrefix() string { return witnessHistoryPrefix }
