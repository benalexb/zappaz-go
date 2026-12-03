package normalize

// Key is the Baileys message key. Empty strings are omitted when it is stored.
type Key struct {
	RemoteJID      string
	RemoteJIDAlt   string
	ID             string
	Participant    string
	ParticipantAlt string
	AddressingMode string
	FromMe         bool
}
