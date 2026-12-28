package db

// Lock keys are the text passed to hashtextextended(key, 0). The database hashes them.
// Do not hash in Go: the trigger and these helpers must use the same function.

// SessionLockKey serializes chat-store writes for one session.
func SessionLockKey(sessionID string) string { return sessionID }

// MediaSessionLockKey is shared by media writers and exclusive for a session wipe.
func MediaSessionLockKey(sessionID string) string { return "media-session:" + sessionID }

// MediaLockKey is one exclusive media writer per conversation.
func MediaLockKey(sessionID, conversationID string) string {
	return "media:" + sessionID + ":" + conversationID
}

// SessionQuotaLockKey guards the per-user session cap and keeps a user being removed from adding a session.
func SessionQuotaLockKey(userID string) string { return "session-quota:" + userID }

// WebhookQuotaLockKey guards the per-user webhook cap.
func WebhookQuotaLockKey(userID string) string { return "webhook-quota:" + userID }

// GlobalWebhookQuotaLockKey guards the global webhook cap.
func GlobalWebhookQuotaLockKey() string { return "global-webhook-quota" }

// AdminSetupLockKey keeps concurrent process starts from creating two administrators.
func AdminSetupLockKey() string { return "zappaz:admin-setup" }

// LastAdminLockKey is the key the last-admin trigger takes.
func LastAdminLockKey() string { return "zappaz:last-admin" }

// WhatsAppLockKey is held by the one process that runs the WhatsApp sessions, see InstanceLock.
func WhatsAppLockKey() string { return "zappaz:whatsapp" }
