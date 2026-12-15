package access

// Failure contains only server-defined classifications and local identifiers.
// SessionHash is used to resolve the actor and is never written into history.
type Failure struct {
	RequestID, Action, OfficeID, TargetID, Outcome, Reason string
	SessionHash                                            [32]byte
}
